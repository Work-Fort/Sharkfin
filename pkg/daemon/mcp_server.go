// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

var slugRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

type contextKey int

const (
	usernameKey contextKey = iota
	callerKey
)

// toolPermissions maps tool names to the permission required to invoke them.
// Tools not in this map (e.g. capabilities, set_state) pass through
// without permission checks.
var toolPermissions = map[string]string{
	"user_list":              "user_list",
	"channel_list":           "channel_list",
	"channel_create":         "create_channel",
	"channel_rename":         "rename_channel",
	"channel_set_visibility": permChangeChannelVisibility,
	"channel_set_team":       permSetChannelTeam,
	"channel_set_default":    permSetDefaultChannel,
	"channel_move":           permMoveChannel,
	"channel_archive":        "archive_channel",
	"channel_unarchive":      "archive_channel",
	"settings_get":           "manage_roles",
	"settings_set":           "manage_roles",
	"channel_invite":         "invite_channel",
	"channel_join":           "join_channel",
	"watch_set":              "join_channel",
	"watch_list":             "channel_list",
	"send_message":           "send_message",
	"unread_messages":        "unread_messages",
	"unread_counts":          "unread_counts",
	"mark_read":              "mark_read",
	"read_cursors":           "history",
	"history":                "history",
	"search_messages":        "history",
	"dm_list":                "dm_list",
	"dm_open":                "dm_open",
	"set_role":               "manage_roles",
	"create_role":            "manage_roles",
	"delete_role":            "manage_roles",
	"grant_permission":       "manage_roles",
	"revoke_permission":      "manage_roles",
	"list_roles":             "manage_roles",
	"reaction_add":           "send_message",
	"reaction_remove":        "send_message",
	"reaction_list":          "history",
	"ask":                    "send_message",
	"a2ui_respond":           "send_message",
	"a2ui_checklist_toggle":  "send_message",
	"update_card":            "send_message",
	"card_errors":            "history",
	"respond_card_function":  "send_message",

	"list_message_references": "history",

	// live_design_end needs none: owners may always end their own.
	"live_design_start":  "send_message",
	"live_design_update": "send_message",
	"live_design_list":   "history",
}

// SharkfinMCP wraps an mcp-go MCPServer with Sharkfin's business logic.
type SharkfinMCP struct {
	mcpServer *server.MCPServer
	store     domain.Store
	hub       *Hub
	presence  *PresenceHandler
	policy    *policy.Reloader
	teams     *teams.Directory
	bootstrap *auth.BootstrapSuperAdmins
	media     *MediaService
}

// SetMedia enables attachment URL issuance on MCP payloads.
func (s *SharkfinMCP) SetMedia(m *MediaService) { s.media = m }

// SetPolicy configures an optional hot-reloaded policy for channel ACLs.
func (s *SharkfinMCP) SetPolicy(pol *policy.Reloader) {
	s.policy = pol
}

// SetTeams enables Hive teams.
func (s *SharkfinMCP) SetTeams(dir *teams.Directory) {
	s.teams = dir
}

// SetBootstrapSuperAdmins configures the bootstrap super_admin allowlist.
func (s *SharkfinMCP) SetBootstrapSuperAdmins(boot *auth.BootstrapSuperAdmins) {
	s.bootstrap = boot
}

// NewSharkfinMCP creates the MCP server and registers all tools.
func NewSharkfinMCP(store domain.Store, hub *Hub, presence *PresenceHandler, version string) *SharkfinMCP {
	s := &SharkfinMCP{
		store:    store,
		hub:      hub,
		presence: presence,
	}

	s.mcpServer = server.NewMCPServer("sharkfin", version,
		server.WithToolHandlerMiddleware(s.authMiddleware),
	)

	s.mcpServer.AddTools(
		server.ServerTool{Tool: newUserListTool(), Handler: s.handleUserList},
		server.ServerTool{Tool: newChannelListTool(), Handler: s.handleChannelList},
		server.ServerTool{Tool: newChannelCreateTool(), Handler: s.handleChannelCreate},
		server.ServerTool{Tool: newChannelRenameTool(), Handler: s.handleChannelRename},
		server.ServerTool{Tool: newChannelSetVisibilityTool(), Handler: s.handleChannelSetVisibility},
		server.ServerTool{Tool: newChannelSetTeamTool(), Handler: s.handleChannelSetTeam},
		server.ServerTool{Tool: newChannelSetDefaultTool(), Handler: s.handleChannelSetDefault},
		server.ServerTool{Tool: newChannelMoveTool(), Handler: s.handleChannelMove},
		server.ServerTool{Tool: newChannelArchiveTool(), Handler: s.handleChannelArchive(true)},
		server.ServerTool{Tool: newChannelUnarchiveTool(), Handler: s.handleChannelArchive(false)},
		server.ServerTool{Tool: newSettingsGetTool(), Handler: s.handleSettingsGet},
		server.ServerTool{Tool: newSettingsSetTool(), Handler: s.handleSettingsSet},
		server.ServerTool{Tool: newChannelInviteTool(), Handler: s.handleChannelInvite},
		server.ServerTool{Tool: newChannelJoinTool(), Handler: s.handleChannelJoin},
		server.ServerTool{Tool: newWatchSetTool(), Handler: s.handleWatchSet},
		server.ServerTool{Tool: newWatchListTool(), Handler: s.handleWatchList},
		server.ServerTool{Tool: newSendMessageTool(), Handler: s.handleSendMessage},
		server.ServerTool{Tool: newUnreadMessagesTool(), Handler: s.handleUnreadMessages},
		server.ServerTool{Tool: newUnreadCountsTool(), Handler: s.handleUnreadCounts},
		server.ServerTool{Tool: newMarkReadTool(), Handler: s.handleMarkRead},
		server.ServerTool{Tool: newReadCursorsTool(), Handler: s.handleReadCursors},
		server.ServerTool{Tool: newHistoryTool(), Handler: s.handleHistory},
		server.ServerTool{Tool: newSearchMessagesTool(), Handler: s.handleSearchMessages},
		server.ServerTool{Tool: newDMListTool(), Handler: s.handleDMList},
		server.ServerTool{Tool: newDMOpenTool(), Handler: s.handleDMOpen},
		server.ServerTool{Tool: newCapabilitiesTool(), Handler: s.handleCapabilities},
		server.ServerTool{Tool: newSetRoleTool(), Handler: s.handleSetRole},
		server.ServerTool{Tool: newCreateRoleTool(), Handler: s.handleCreateRole},
		server.ServerTool{Tool: newDeleteRoleTool(), Handler: s.handleDeleteRole},
		server.ServerTool{Tool: newGrantPermissionTool(), Handler: s.handleGrantPermission},
		server.ServerTool{Tool: newRevokePermissionTool(), Handler: s.handleRevokePermission},
		server.ServerTool{Tool: newListRolesTool(), Handler: s.handleListRoles},
		server.ServerTool{Tool: newSetStateTool(), Handler: s.handleSetState},
		server.ServerTool{Tool: newWaitForMessagesTool(), Handler: s.handleWaitForMessages},
		server.ServerTool{Tool: newMentionGroupCreateTool(), Handler: s.handleMentionGroupCreate},
		server.ServerTool{Tool: newMentionGroupDeleteTool(), Handler: s.handleMentionGroupDelete},
		server.ServerTool{Tool: newMentionGroupGetTool(), Handler: s.handleMentionGroupGet},
		server.ServerTool{Tool: newMentionGroupListTool(), Handler: s.handleMentionGroupList},
		server.ServerTool{Tool: newMentionGroupAddMemberTool(), Handler: s.handleMentionGroupAddMember},
		server.ServerTool{Tool: newMentionGroupRemoveMemberTool(), Handler: s.handleMentionGroupRemoveMember},
		server.ServerTool{Tool: newHandleClaimTool(), Handler: s.handleHandleClaim},
		server.ServerTool{Tool: newHandleReleaseTool(), Handler: s.handleHandleRelease},
		server.ServerTool{Tool: newHandleListTool(), Handler: s.handleHandleList},
		server.ServerTool{Tool: newRegisterWebhookTool(), Handler: s.handleRegisterWebhook},
		server.ServerTool{Tool: newUpdateWebhookTool(), Handler: s.handleUpdateWebhook},
		server.ServerTool{Tool: newUnregisterWebhookTool(), Handler: s.handleUnregisterWebhook},
		server.ServerTool{Tool: newListWebhooksTool(), Handler: s.handleListWebhooks},
		server.ServerTool{Tool: newReactionAddTool(), Handler: s.handleReactionAdd},
		server.ServerTool{Tool: newAskTool(), Handler: s.handleAsk},
		server.ServerTool{Tool: newUpdateCardTool(), Handler: s.handleUpdateCard},
		server.ServerTool{Tool: newCardErrorsTool(), Handler: s.handleCardErrors},
		server.ServerTool{Tool: newRespondCardFunctionTool(), Handler: s.handleRespondCardFunction},
		server.ServerTool{Tool: newListMessageReferencesTool(), Handler: s.handleListMessageReferences},
		server.ServerTool{Tool: newLiveDesignStartTool(), Handler: s.handleLiveDesignStart},
		server.ServerTool{Tool: newLiveDesignUpdateTool(), Handler: s.handleLiveDesignUpdate},
		server.ServerTool{Tool: newLiveDesignEndTool(), Handler: s.handleLiveDesignEnd},
		server.ServerTool{Tool: newLiveDesignListTool(), Handler: s.handleLiveDesignList},
		server.ServerTool{Tool: newA2UICapabilitiesTool(), Handler: s.handleA2UICapabilities},
		server.ServerTool{Tool: newAnswerTool(), Handler: s.handleAnswer},
		server.ServerTool{Tool: newChecklistToggleTool(), Handler: s.handleChecklistToggle},
		server.ServerTool{Tool: newReactionRemoveTool(), Handler: s.handleReactionRemove},
		server.ServerTool{Tool: newReactionListTool(), Handler: s.handleReactionList},
	)

	return s
}

// Server returns the underlying mcp-go MCPServer.
func (s *SharkfinMCP) Server() *server.MCPServer {
	return s.mcpServer
}

// authMiddleware authenticates and auto-provisions identities from request context.
func (s *SharkfinMCP) authMiddleware(next server.ToolHandlerFunc) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		caller, localIdent, err := provisionCaller(ctx, s.store, s.policy, s.bootstrap)
		if err != nil {
			if errors.Is(err, errForbidden) {
				return mcp.NewToolResultError("forbidden by policy"), nil
			}
			if errors.Is(err, errUnauthorized) {
				return mcp.NewToolResultError("unauthorized: no valid token"), nil
			}
			if errors.Is(err, domain.ErrIdentityConflict) {
				return mcp.NewToolResultError(domain.ErrIdentityConflict.Error()), nil
			}
			if errors.Is(err, domain.ErrNameCheckUnavailable) {
				return mcp.NewToolResultError(domain.ErrNameCheckUnavailable.Error()), nil
			}
			log.Warn("identity provisioning failed", "err", err)
			return mcp.NewToolResultError("identity provisioning failed"), nil
		}

		username := localIdent.Username

		if perm, ok := toolPermissions[req.Params.Name]; ok {
			hasPerm, err := authorizer{s.store, s.policy}.Has(username, perm)
			if req.Params.Name == "settings_set" && err == nil && !hasPerm {
				hasPerm, err = authorizer{s.store, s.policy}.Has(username, policy.CapSettingsAdmin)
			}
			if err != nil || !hasPerm {
				return mcp.NewToolResultError(fmt.Sprintf("permission denied: %s", perm)), nil
			}
		}

		t0 := time.Now()
		ctx = context.WithValue(ctx, usernameKey, username)
		ctx = context.WithValue(ctx, callerKey, caller)
		result, err := next(ctx, req)
		if elapsed := time.Since(t0); elapsed > 50*time.Millisecond {
			log.Warn("mcp: slow tool", "tool", req.Params.Name, "user", username, "elapsed", elapsed)
		}
		return result, err
	}
}

func usernameFromCtx(ctx context.Context) string {
	return ctx.Value(usernameKey).(string)
}

func callerFromCtx(ctx context.Context) auth.Identity {
	if id, ok := ctx.Value(callerKey).(auth.Identity); ok {
		return id
	}
	return auth.Identity{}
}

// directoryView returns what the caller may see of the other identities.
func (s *SharkfinMCP) directoryView(ctx context.Context) (*directoryView, error) {
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	return newDirectoryView(s.store, s.policy, callerFromCtx(ctx), identity.ID)
}

// --- Tool handlers ---

func (s *SharkfinMCP) handleUserList(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	identities, err := s.store.ListIdentities()
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}

	view, err := s.directoryView(ctx)
	if err != nil {
		return nil, err
	}

	profiles, err := loadProfiles(s.store, s.policy, usernameFromCtx(ctx), time.Now())
	if err != nil {
		return nil, err
	}
	data, _ := json.Marshal(buildUserList(s.hub, s.presence, profiles, view.identities(identities)))
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleChannelList(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	channels, err := s.store.ListAllChannelsWithMembership(identity.ID)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}

	type channelInfo struct {
		UUID        string                  `json:"uuid"`
		Name        string                  `json:"name"`
		DisplayName string                  `json:"display_name,omitempty"`
		ParentUUID  string                  `json:"parent_uuid,omitempty"`
		ParentName  string                  `json:"parent_name,omitempty"`
		Public      bool                    `json:"public"`
		Aliases     []string                `json:"aliases,omitempty"`
		Team        *sharkfinv1.ChannelTeam `json:"team,omitempty"`
		Default     bool                    `json:"default,omitempty"`
	}
	caller := callerFromCtx(ctx)
	view := newTeamView(s.teams, s.policy, caller)
	list := []channelInfo{}
	for _, ch := range readableChannels(s.store, s.policy, caller, identity.ID, channels) {
		if ch.IsArchived() {
			continue
		}
		list = append(list, channelInfo{
			UUID:        ch.UUID,
			Name:        ch.Name,
			DisplayName: ch.DisplayName,
			ParentUUID:  ch.ParentUUID,
			ParentName:  ch.ParentName,
			Public:      ch.Public,
			Aliases:     ch.Aliases,
			Team:        view.team(ch.TeamID),
			Default:     ch.DefaultLevel != "",
		})
	}

	data, _ := json.Marshal(list)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleChannelCreate(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	name := req.GetString("name", "")
	parent := req.GetString("parent", "")
	members := req.GetStringSlice("members", nil)
	rawArgs := req.GetArguments()
	publicSet := rawArgs["public"] != nil
	public := req.GetBool("public", false)

	creator, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	res, err := executeChannelCreate(s.store, s.hub, s.policy, s.teams, callerFromCtx(ctx), creator, name, public, publicSet, parent, members, req.GetString("team", ""), req.GetString("display_name", ""))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	return mcp.NewToolResultText(fmt.Sprintf("created channel %s (id: %d)", res.Name, res.Id)), nil
}

func (s *SharkfinMCP) handleChannelRename(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	channelRef := req.GetString("channel", "")
	newName := req.GetString("name", "")

	var displayName *string
	if v, err := req.RequireString("display_name"); err == nil {
		displayName = &v
	}

	res, err := executeChannelNaming(s.store, s.hub, s.policy, callerFromCtx(ctx), usernameFromCtx(ctx), channelRef, newName, displayName)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleChannelSetVisibility(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var public *bool
	if v, err := req.RequireBool("public"); err == nil {
		public = &v
	}
	res, err := executeChannelVisibility(s.store, s.hub, s.policy, callerFromCtx(ctx), usernameFromCtx(ctx), req.GetString("channel", ""), public)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleChannelSetTeam(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var team *string
	if v, err := req.RequireString("team"); err == nil {
		team = &v
	}
	res, err := executeChannelTeam(s.store, s.hub, s.policy, s.teams, callerFromCtx(ctx), usernameFromCtx(ctx), req.GetString("channel", ""), team)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleChannelSetDefault(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var isDefault *bool
	if v, err := req.RequireBool("default"); err == nil {
		isDefault = &v
	}
	res, err := executeChannelDefault(s.store, s.hub, s.policy, callerFromCtx(ctx), usernameFromCtx(ctx), req.GetString("channel", ""), isDefault)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleChannelMove(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var parent *string
	if v, err := req.RequireString("parent"); err == nil {
		parent = &v
	}
	res, err := executeChannelMove(s.store, s.hub, s.policy, callerFromCtx(ctx), usernameFromCtx(ctx), req.GetString("channel", ""), parent)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleChannelArchive(archived bool) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := executeChannelArchive(s.store, s.hub, s.policy, callerFromCtx(ctx), usernameFromCtx(ctx), req.GetString("channel", ""), archived)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		data, _ := marshalClient(res)
		return mcp.NewToolResultText(string(data)), nil
	}
}

func (s *SharkfinMCP) handleSettingsGet(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	settings, err := ServerSettings(s.store)
	if err != nil {
		return nil, fmt.Errorf("list settings: %w", err)
	}
	data, _ := json.Marshal(settings)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleSettingsSet(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	key := strings.TrimSpace(req.GetString("key", ""))
	if key == "" {
		return mcp.NewToolResultError("key is required"), nil
	}
	raw, err := req.RequireString("value")
	if err != nil {
		return mcp.NewToolResultError("value is required"), nil
	}
	value, err := executeSetSetting(s.store, s.hub, s.policy, usernameFromCtx(ctx), key, raw)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("%s = %q", key, value)), nil
}

func (s *SharkfinMCP) handleChannelInvite(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	channel := req.GetString("channel", "")
	username := req.GetString("username", "")

	caller, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	ch, err := s.store.GetChannelByRef(channel)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("channel not found: %s", channel)), nil
	}
	if !checkPolicyChannel(s.policy, callerFromCtx(ctx), ch.UUID, ch.Name, "manage") {
		return mcp.NewToolResultError("permission denied by policy: manage " + ch.Name), nil
	}
	if ch.Type == "dm" {
		return mcp.NewToolResultError(errInviteDM.Error()), nil
	}

	isMember, err := s.store.IsChannelMember(ch.ID, caller.ID)
	if err != nil {
		return nil, fmt.Errorf("check membership: %w", err)
	}
	if !isMember {
		return mcp.NewToolResultError("you are not a participant of this channel"), nil
	}

	view, err := newDirectoryView(s.store, s.policy, callerFromCtx(ctx), caller.ID)
	if err != nil {
		return nil, err
	}
	invitee := view.find(s.store, username)
	if invitee == nil {
		return mcp.NewToolResultError(fmt.Sprintf("user not found: %s", username)), nil
	}

	if err := s.store.AddChannelMember(ch.ID, invitee.ID); err != nil {
		return nil, fmt.Errorf("add member: %w", err)
	}
	if s.hub != nil {
		s.hub.BroadcastChannelUpdatedToIdentity(invitee.ID, ch, s.store)
	}

	return mcp.NewToolResultText(fmt.Sprintf("invited %s to %s", username, channel)), nil
}

func (s *SharkfinMCP) handleChannelJoin(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	channel := req.GetString("channel", "")

	caller, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	ch, err := s.store.GetChannelByRef(channel)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("channel not found: %s", channel)), nil
	}
	if !checkPolicyChannelAccess(s.policy, callerFromCtx(ctx), ch.UUID, ch.Name, ch.Access(), "read") {
		return mcp.NewToolResultError("permission denied by policy: read " + ch.Name), nil
	}

	isMember, err := s.store.IsChannelMember(ch.ID, caller.ID)
	if err != nil {
		return nil, fmt.Errorf("check membership: %w", err)
	}
	if isMember {
		return mcp.NewToolResultError("already a member"), nil
	}
	if err := selfJoinError(s.store, s.policy, callerFromCtx(ctx), ch, caller.ID); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	if err := s.store.AddChannelMember(ch.ID, caller.ID); err != nil {
		return nil, fmt.Errorf("add member: %w", err)
	}
	if s.hub != nil {
		s.hub.BroadcastChannelUpdatedToIdentity(caller.ID, ch, s.store)
	}

	return mcp.NewToolResultText(fmt.Sprintf("joined %s", channel)), nil
}

func (s *SharkfinMCP) handleSendMessage(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	channel := req.GetString("channel", "")
	message := req.GetString("message", "")
	threadID := optionalInt64(req, "thread_id")
	attachmentIDs := req.GetStringSlice("attachment_ids", nil)
	if message == "" && len(attachmentIDs) == 0 {
		return mcp.NewToolResultError("message is required"), nil
	}
	if err := validateAttachmentIDs(attachmentIDs); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(attachmentIDs) > 0 && s.media == nil {
		return mcp.NewToolResultError("media uploads are disabled"), nil
	}

	sender, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	ch, err := s.store.GetChannelByRef(channel)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("channel not found: %s", channel)), nil
	}
	if !checkPolicyChannelAccess(s.policy, callerFromCtx(ctx), ch.UUID, ch.Name, ch.Access(), "write") {
		return mcp.NewToolResultError("permission denied by policy: write " + ch.Name), nil
	}
	if status, err := requireWriteMembership(s.store, s.policy, callerFromCtx(ctx), ch, sender.ID); err != nil {
		if status >= http.StatusInternalServerError {
			return nil, err
		}
		return mcp.NewToolResultError(err.Error()), nil
	}
	if ch.IsArchived() {
		return mcp.NewToolResultError(domain.ErrChannelArchived.Error()), nil
	}

	view, err := newDirectoryView(s.store, s.policy, callerFromCtx(ctx), sender.ID)
	if err != nil {
		return nil, err
	}
	metadata := optionalString(req, "metadata")
	if req.GetBool("watch_reactions", false) {
		if metadata, err = domain.WithWatchReactions(metadata); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}
	metadata, err = domain.StampSenderMetadata(metadata, sender.Metadata)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if a2ui := strings.TrimSpace(req.GetString("a2ui", "")); a2ui != "" {
		quoted, _ := json.Marshal(a2ui)
		if metadata, err = applyAgentCard(s.store, metadata, json.RawMessage(quoted), message, attachmentIDs); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}
	if metadata, err = applyCardFor(s.store, view, metadata, req.GetStringSlice("for", nil)); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if metadata, err = domain.ApplyReplyToForSender(s.store, metadata, req.GetStringSlice("reply_to", nil), sender, ch, func(e error) { log.Error("reply_to handle lookup", "err", e) }); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if metadata, err = s.handles().limitReplyTo(view, metadata); err != nil {
		return nil, fmt.Errorf("limit reply_to: %w", err)
	}
	metadata = stampCardReaders(metadata, sender)
	mentionIdentityIDs, mentionUsernames := resolveMentionsFor(s.store, view, ch.ID, sender.ID, message)

	sent, err := s.store.SendMessageOnce(domain.NewMessage{
		ChannelID: ch.ID, IdentityID: sender.ID, Body: message, ThreadID: threadID,
		MentionIdentityIDs: mentionIdentityIDs, Metadata: metadata, AttachmentIDs: attachmentIDs,
		Card: newCardFor(s.store, metadata, sender),
	})
	msgID, msgSeq := sent.ID, sent.Seq
	if err != nil {
		if errors.Is(err, domain.ErrAttachmentUnavailable) {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return nil, fmt.Errorf("send message: %w", err)
	}
	attachments := orderedAttachments(s.store, attachmentIDs)

	// Broadcast to WebSocket clients.
	msg := domain.Message{
		ID:          msgID,
		Seq:         msgSeq,
		ChannelID:   ch.ID,
		IdentityID:  sender.ID,
		Body:        message,
		CreatedAt:   time.Now(),
		From:        usernameFromCtx(ctx),
		FromType:    sender.Type,
		FromSubject: callerFromCtx(ctx).ID,
		FromGranted: callerFromCtx(ctx).Granted,
		Metadata:    metadata,
		Attachments: attachments,
	}
	s.hub.recordMessage(transportMCP)
	s.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, msg, mentionUsernames, threadID, s.store, mentionIdentityIDs)
	mentionNames := mentionCandidates(message)
	s.handles().WarnUnattended(ch, view, usernameFromCtx(ctx), mentionNames)

	unreadable := s.handles().unreadableMentions(view, sender, ch, mentionNames)
	return mcp.NewToolResultText(fmt.Sprintf("message sent (id: %d, seq: %d, ref: #%s#%d)", msgID, msgSeq, ch.Name, msgSeq) + unreadableMentionsText(ch, unreadable)), nil
}

func (s *SharkfinMCP) handles() *handleService {
	svc := &handleService{store: s.store, hub: s.hub, policy: s.policy, teams: s.teams}
	if s.presence != nil {
		svc.presence = s.presence
	}
	return svc
}

func (s *SharkfinMCP) handleUnreadMessages(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	channelName := req.GetString("channel", "")
	mentionsOnly := req.GetBool("mentions_only", false)
	threadID := optionalInt64(req, "thread_id")

	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	caller := callerFromCtx(ctx)
	var channelID *int64
	if channelName != "" {
		ch, err := s.store.GetChannelByRef(channelName)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("channel not found: %s", channelName)), nil
		}
		if !checkPolicyChannelAccess(s.policy, caller, ch.UUID, ch.Name, ch.Access(), "read") {
			return mcp.NewToolResultError("permission denied by policy: read " + ch.Name), nil
		}
		ok, err := memberOrOpen(s.store, s.policy, caller, ch, identity.ID)
		if err != nil {
			return nil, fmt.Errorf("check membership: %w", err)
		}
		if !ok {
			return mcp.NewToolResultError(errJoinNotParticipant.Error()), nil
		}
		channelID = &ch.ID
	}

	messages, err := s.store.GetUnreadMessages(identity.ID, channelID, mentionsOnly, threadID)
	if err != nil {
		return nil, fmt.Errorf("get unreads: %w", err)
	}

	type channelRef struct {
		name   string
		uuid   string
		access domain.ChannelAccess
	}
	channelNames := make(map[int64]channelRef)
	list := []*sharkfinv1.ChannelMessage{}
	viewer := authorizer{s.store, s.policy}.viewer(usernameFromCtx(ctx))
	for _, m := range messages {
		cr, ok := channelNames[m.ChannelID]
		if !ok {
			if ch, err := s.store.GetChannelByID(m.ChannelID); err == nil {
				cr = channelRef{name: ch.Name, uuid: ch.UUID, access: ch.Access()}
			}
			channelNames[m.ChannelID] = cr
		}
		if cr.name != "" && !checkPolicyChannelAccess(s.policy, caller, cr.uuid, cr.name, cr.access, "read") {
			continue
		}
		msg := newChannelMessage(ctx, s.media, cr.name, m, viewer)
		msg.MentionsExplicit = false // not a part of the tool's result
		list = append(list, withoutLinkPreviews(msg))
	}

	data, _ := json.Marshal(clientList(list))
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleUnreadCounts(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	counts, err := s.store.GetUnreadCounts(identity.ID)
	if err != nil {
		return nil, fmt.Errorf("get counts: %w", err)
	}

	type countInfo struct {
		Channel      string `json:"channel"`
		Type         string `json:"type"`
		UnreadCount  int    `json:"unread_count"`
		MentionCount int    `json:"mention_count"`
	}
	list := []countInfo{}
	for _, c := range counts {
		list = append(list, countInfo{
			Channel:      c.Channel,
			Type:         c.Type,
			UnreadCount:  c.UnreadCount,
			MentionCount: c.MentionCount,
		})
	}

	data, _ := json.Marshal(list)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleMarkRead(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	channel := req.GetString("channel", "")
	messageID := optionalInt64(req, "message_id")

	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	ch, err := s.store.GetChannelByRef(channel)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("channel not found: %s", channel)), nil
	}
	if !checkPolicyChannelAccess(s.policy, callerFromCtx(ctx), ch.UUID, ch.Name, ch.Access(), "read") {
		return mcp.NewToolResultError("permission denied by policy: read " + ch.Name), nil
	}

	if ok, err := memberOrOpen(s.store, s.policy, callerFromCtx(ctx), ch, identity.ID); err != nil {
		return nil, fmt.Errorf("check membership: %w", err)
	} else if !ok {
		return mcp.NewToolResultError("you are not a participant of this channel"), nil
	}

	if err := markReadAndBroadcast(s.store, s.hub, ch, identity.ID, identity.Username, identity.Type, messageID); err != nil {
		return nil, fmt.Errorf("mark read: %w", err)
	}

	return mcp.NewToolResultText(fmt.Sprintf("marked %s as read", channel)), nil
}

func (s *SharkfinMCP) handleReadCursors(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	channel := req.GetString("channel", "")

	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	ch, err := s.store.GetChannelByRef(channel)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("channel not found: %s", channel)), nil
	}
	if !checkPolicyChannelAccess(s.policy, callerFromCtx(ctx), ch.UUID, ch.Name, ch.Access(), "read") {
		return mcp.NewToolResultError("permission denied by policy: read " + ch.Name), nil
	}

	ok, err := memberOrOpen(s.store, s.policy, callerFromCtx(ctx), ch, identity.ID)
	if err != nil {
		return nil, fmt.Errorf("check membership: %w", err)
	}
	if !ok {
		return mcp.NewToolResultError("you are not a participant of this channel"), nil
	}

	resp, err := buildChannelReadCursors(s.store, ch)
	if err != nil {
		return nil, err
	}
	data, _ := marshalClient(resp)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleHistory(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	channel := req.GetString("channel", "")
	before := optionalInt64(req, "before")
	after := optionalInt64(req, "after")
	beforeSeq := optionalInt64(req, "before_seq")
	afterSeq := optionalInt64(req, "after_seq")
	limit := req.GetInt("limit", 50)
	threadID := optionalInt64(req, "thread_id")
	bySeq := beforeSeq != nil || afterSeq != nil
	if bySeq && (before != nil || after != nil) {
		return mcp.NewToolResultError("before_seq/after_seq cannot be combined with before/after"), nil
	}

	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	ch, err := s.store.GetChannelByRef(channel)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("channel not found: %s", channel)), nil
	}
	if !checkPolicyChannelAccess(s.policy, callerFromCtx(ctx), ch.UUID, ch.Name, ch.Access(), "read") {
		return mcp.NewToolResultError("permission denied by policy: read " + ch.Name), nil
	}

	ok, err := memberOrOpen(s.store, s.policy, callerFromCtx(ctx), ch, identity.ID)
	if err != nil {
		return nil, fmt.Errorf("check membership: %w", err)
	}
	if !ok {
		return mcp.NewToolResultError("you are not a participant of this channel"), nil
	}

	if limit <= 0 {
		limit = 50
	}

	var messages []domain.Message
	if bySeq {
		messages, err = s.store.GetMessagesBySeq(ch.ID, beforeSeq, afterSeq, limit, threadID)
	} else {
		messages, err = s.store.GetMessages(ch.ID, before, after, limit, threadID)
	}
	if err != nil {
		return nil, fmt.Errorf("get messages: %w", err)
	}

	list := []*sharkfinv1.ChannelMessage{}
	viewer := authorizer{s.store, s.policy}.viewer(usernameFromCtx(ctx))
	for _, m := range messages {
		msg := newChannelMessage(ctx, s.media, channel, m, viewer)
		msg.MentionsExplicit = false // not a part of the tool's result
		list = append(list, withoutLinkPreviews(msg))
	}

	data, _ := json.Marshal(clientList(list))
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleDMList(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	dms, err := s.store.ListDMsForUser(identity.ID)
	if err != nil {
		return nil, fmt.Errorf("list dms: %w", err)
	}

	type dmInfo struct {
		Channel        string `json:"channel"`
		Participant    string `json:"participant"`
		NotifyLevel    string `json:"notify_level"`
		NotifyCritical bool   `json:"notify_critical,omitempty"`
	}
	list := []dmInfo{}
	for _, dm := range dms {
		list = append(list, dmInfo{Channel: dm.ChannelName, Participant: dm.OtherUsername, NotifyLevel: dm.NotifyLevel, NotifyCritical: dm.NotifyCritical})
	}

	data, _ := json.Marshal(list)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleDMOpen(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	targetUsername := req.GetString("username", "")
	callerUsername := usernameFromCtx(ctx)

	if targetUsername == callerUsername {
		return mcp.NewToolResultError("cannot open DM with yourself"), nil
	}

	caller, err := s.store.GetIdentityByUsername(callerUsername)
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	other, err := resolveDMTarget(s.store, s.policy, callerFromCtx(ctx), caller.ID, targetUsername)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	dmName, created, err := s.store.OpenDM(caller.ID, other.ID, targetUsername)
	if err != nil {
		return nil, fmt.Errorf("open dm: %w", err)
	}

	result := map[string]interface{}{
		"channel":     dmName,
		"participant": targetUsername,
		"created":     created,
	}
	data, _ := json.Marshal(result)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleCapabilities(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	username := usernameFromCtx(ctx)
	perms, err := authorizer{s.store, s.policy}.Permissions(username)
	if err != nil {
		return nil, fmt.Errorf("get permissions: %w", err)
	}
	data, _ := json.Marshal(withoutAgentControl(perms))
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleSetRole(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := (authorizer{s.store, s.policy}).rolesWritable(); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	username := req.GetString("username", "")
	role := req.GetString("role", "")

	actor, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get actor identity: %w", err)
	}
	if _, err := validateRoleAssignment(s.store, s.bootstrap, s.policy, actor.Role, username, role); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	oldRole := storedRole(s.store, username)
	if err := s.store.SetUserRole(username, role); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	s.broadcastCapabilities(role)
	reconnectDemoted(s.hub, username, oldRole, role)
	return mcp.NewToolResultText(fmt.Sprintf("set %s role to %s", username, role)), nil
}

func (s *SharkfinMCP) handleCreateRole(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := (authorizer{s.store, s.policy}).rolesWritable(); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if _, err := requireAdmin(authorizer{s.store, s.policy}, usernameFromCtx(ctx), policy.CapRoleManage, "create roles"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	name := req.GetString("name", "")
	if err := s.store.CreateRole(name); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	// Custom emojis are for everyone unless someone takes them away.
	if err := s.store.GrantPermission(name, "emoji:use"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("created role %s", name)), nil
}

func (s *SharkfinMCP) handleDeleteRole(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := (authorizer{s.store, s.policy}).rolesWritable(); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if _, err := requireAdmin(authorizer{s.store, s.policy}, usernameFromCtx(ctx), policy.CapRoleManage, "delete roles"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	name := req.GetString("name", "")
	if name == domain.RoleSuperAdmin || name == domain.RoleAdmin {
		return mcp.NewToolResultError(fmt.Sprintf("cannot delete built-in %s role", name)), nil
	}
	if err := s.store.DeleteRole(name); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("deleted role %s", name)), nil
}

func (s *SharkfinMCP) handleGrantPermission(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := (authorizer{s.store, s.policy}).rolesWritable(); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if _, err := requireAdmin(authorizer{s.store, s.policy}, usernameFromCtx(ctx), policy.CapRoleManage, "grant permissions"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	role := req.GetString("role", "")
	permission := req.GetString("permission", "")
	if role == domain.RoleSuperAdmin {
		if ok, err := (authorizer{s.store, s.policy}).ManagesSuperAdmins(usernameFromCtx(ctx)); err != nil {
			return nil, fmt.Errorf("check permission: %w", err)
		} else if !ok {
			return mcp.NewToolResultError("forbidden: only super_admin can change the super_admin role"), nil
		}
	}

	if err := s.store.GrantPermission(role, permission); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	s.broadcastCapabilities(role)
	return mcp.NewToolResultText(fmt.Sprintf("granted %s to %s", permission, role)), nil
}

func (s *SharkfinMCP) handleRevokePermission(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := (authorizer{s.store, s.policy}).rolesWritable(); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if _, err := requireAdmin(authorizer{s.store, s.policy}, usernameFromCtx(ctx), policy.CapRoleManage, "revoke permissions"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	role := req.GetString("role", "")
	permission := req.GetString("permission", "")
	if role == domain.RoleSuperAdmin || role == domain.RoleAdmin {
		return mcp.NewToolResultError(fmt.Sprintf("cannot revoke permissions from %s role", role)), nil
	}

	if err := s.store.RevokePermission(role, permission); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	s.broadcastCapabilities(role)
	return mcp.NewToolResultText(fmt.Sprintf("revoked %s from %s", permission, role)), nil
}

func (s *SharkfinMCP) handleListRoles(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	roles, err := s.store.ListRoles()
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}

	list := []clientJSON{}
	for _, r := range roles {
		perms, err := s.store.GetRolePermissions(r.Name)
		if err != nil {
			return nil, fmt.Errorf("get role permissions: %w", err)
		}
		list = append(list, chatRoleJSON(r, perms))
	}

	data, _ := json.Marshal(list)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleSetState(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	state, workItem, err := ValidatePresenceState(req.GetString("state", ""), req.GetString("work_item", ""))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	username := usernameFromCtx(ctx)
	s.hub.SetPresenceState(username, state, workItem)
	s.hub.BroadcastPresence(username, true, state, workItem)
	if workItem != "" {
		return mcp.NewToolResultText(fmt.Sprintf("state set to %s (work item %s)", state, workItem)), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("state set to %s", state)), nil
}

func (s *SharkfinMCP) handleWaitForMessages(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	// The bridge intercepts this call and handles it client-side.
	// This handler exists only so the tool appears in tools/list.
	return mcp.NewToolResultError("wait_for_messages is only available via mcp-bridge"), nil
}

// broadcastCapabilities sends a capabilities event to all WS clients with the given role.
func (s *SharkfinMCP) broadcastCapabilities(role string) {
	broadcastRoleCapabilities(s.store, s.hub, role)
}

// optionalInt64 extracts an optional integer argument, returning nil if absent.
func optionalInt64(req mcp.CallToolRequest, key string) *int64 {
	args := req.GetArguments()
	if args == nil {
		return nil
	}
	val, ok := args[key]
	if !ok {
		return nil
	}
	switch v := val.(type) {
	case float64:
		i := int64(v)
		return &i
	case int:
		i := int64(v)
		return &i
	}
	return nil
}

// optionalString extracts an optional string argument, returning nil if absent or empty.
// Empty string treated as absent; metadata must be valid JSON if provided.
func optionalString(req mcp.CallToolRequest, key string) *string {
	v := req.GetString(key, "")
	if v == "" {
		return nil
	}
	return &v
}

// --- Mention group handlers ---

func (s *SharkfinMCP) handleMentionGroupCreate(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	view, err := s.directoryView(ctx)
	if err != nil {
		return nil, err
	}
	if callerFromCtx(ctx).External || view.limited() {
		return mcp.NewToolResultError(errGroupCreateDenied.Error()), nil
	}
	slug := req.GetString("slug", "")
	if !slugRe.MatchString(slug) {
		return mcp.NewToolResultError("invalid slug: must match [a-zA-Z0-9_-]+"), nil
	}
	if strings.EqualFold(slug, "all") {
		return mcp.NewToolResultError("reserved mention name: all"), nil
	}
	// Reject if slug collides with an existing username.
	if _, err := s.store.GetIdentityByUsername(slug); err == nil {
		return mcp.NewToolResultError(fmt.Sprintf("slug conflicts with existing username: %s", slug)), nil
	}
	sender, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	id, err := s.store.CreateMentionGroup(slug, sender.ID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("created mention group @%s (id: %d)", slug, id)), nil
}

func (s *SharkfinMCP) handleMentionGroupDelete(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	slug := req.GetString("slug", "")
	view, err := s.directoryView(ctx)
	if err != nil {
		return nil, err
	}
	g, err := s.handles().findGroup(view, slug)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if g.CreatedBy != usernameFromCtx(ctx) {
		return mcp.NewToolResultError("only the group creator can delete it"), nil
	}
	if err := s.store.DeleteMentionGroup(g.ID); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("deleted mention group @%s", slug)), nil
}

func (s *SharkfinMCP) handleMentionGroupGet(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	slug := req.GetString("slug", "")
	g, err := s.store.GetMentionGroup(slug)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	view, err := s.directoryView(ctx)
	if err != nil {
		return nil, err
	}
	seen, ok := s.handles().visible(view, *g)
	if !ok {
		return mcp.NewToolResultError("mention group not found: " + slug), nil
	}
	data, _ := marshalClient(protoMentionGroup(seen))
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleMentionGroupList(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	groups, err := s.store.ListMentionGroups()
	if err != nil {
		return nil, fmt.Errorf("list mention groups: %w", err)
	}
	view, err := s.directoryView(ctx)
	if err != nil {
		return nil, err
	}
	data, _ := json.Marshal(clientList(protoMentionGroups(view.groups(groups))))
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleMentionGroupAddMember(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	slug := req.GetString("slug", "")
	username := req.GetString("username", "")
	view, err := s.directoryView(ctx)
	if err != nil {
		return nil, err
	}
	g, err := s.handles().findGroup(view, slug)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if g.Mode == domain.MentionGroupModeExclusive {
		return mcp.NewToolResultError("exclusive handle: use handle_claim instead of adding members"), nil
	}
	if g.CreatedBy != usernameFromCtx(ctx) {
		return mcp.NewToolResultError("only the group creator can manage members"), nil
	}
	identity := view.find(s.store, username)
	if identity == nil {
		return mcp.NewToolResultError(fmt.Sprintf("user not found: %s", username)), nil
	}
	if err := s.store.AddMentionGroupMember(g.ID, identity.ID); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("added %s to @%s", username, slug)), nil
}

func (s *SharkfinMCP) handleMentionGroupRemoveMember(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	slug := req.GetString("slug", "")
	username := req.GetString("username", "")
	view, err := s.directoryView(ctx)
	if err != nil {
		return nil, err
	}
	g, err := s.handles().findGroup(view, slug)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if g.CreatedBy != usernameFromCtx(ctx) {
		return mcp.NewToolResultError("only the group creator can manage members"), nil
	}
	identity := view.find(s.store, username)
	if identity == nil {
		return mcp.NewToolResultError(fmt.Sprintf("user not found: %s", username)), nil
	}
	if err := s.store.RemoveMentionGroupMember(g.ID, identity.ID); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("removed %s from @%s", username, slug)), nil
}

// --- Webhook handlers ---

func (s *SharkfinMCP) handleRegisterWebhook(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if !mayUseWebhooks(s.policy, callerFromCtx(ctx)) {
		return mcp.NewToolResultError(webhookForbiddenError), nil
	}
	url := req.GetString("url", "")
	if url == "" {
		return mcp.NewToolResultError("url is required"), nil
	}
	format := "" // the store's default
	if v := req.GetArguments()["format"]; v != nil {
		var ok bool
		if format, ok = parseWebhookFormat(v); !ok {
			return mcp.NewToolResultError(webhookFormatError), nil
		}
	}

	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	if _, err := s.store.RegisterWebhook(identity.ID, url, format); err != nil {
		return nil, fmt.Errorf("register webhook: %w", err)
	}

	return mcp.NewToolResultText("webhook registered"), nil
}

func (s *SharkfinMCP) handleUpdateWebhook(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if !mayUseWebhooks(s.policy, callerFromCtx(ctx)) {
		return mcp.NewToolResultError(webhookForbiddenError), nil
	}
	webhookID := req.GetString("webhook_id", "")
	if webhookID == "" {
		return mcp.NewToolResultError("webhook_id is required"), nil
	}
	format, ok := parseWebhookFormat(req.GetArguments()["format"])
	if !ok {
		return mcp.NewToolResultError(webhookFormatError), nil
	}

	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	hook, err := s.store.SetWebhookFormat(identity.ID, webhookID, format)
	if errors.Is(err, domain.ErrWebhookNotFound) {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if err != nil {
		return nil, fmt.Errorf("update webhook: %w", err)
	}
	data, _ := marshalClient(webhookView(*hook))
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleUnregisterWebhook(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	webhookID := req.GetString("webhook_id", "")
	if webhookID == "" {
		return mcp.NewToolResultError("webhook_id is required"), nil
	}

	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	if err := s.store.UnregisterWebhook(identity.ID, webhookID); err != nil {
		return nil, fmt.Errorf("unregister webhook: %w", err)
	}

	return mcp.NewToolResultText("webhook unregistered"), nil
}

func (s *SharkfinMCP) handleListWebhooks(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}

	hooks, err := s.store.GetActiveWebhooksForIdentity(identity.ID)
	if err != nil {
		return nil, fmt.Errorf("list webhooks: %w", err)
	}

	type hookInfo struct {
		ID     string `json:"id"`
		URL    string `json:"url"`
		Format string `json:"format"`
	}
	list := make([]hookInfo, 0, len(hooks))
	for _, h := range hooks {
		list = append(list, hookInfo{ID: h.ID, URL: h.URL, Format: h.Format})
	}
	data, _ := json.Marshal(list)
	return mcp.NewToolResultText(string(data)), nil
}

// --- Reaction handlers ---

func (s *SharkfinMCP) handleReactionMutate(ctx context.Context, req mcp.CallToolRequest, mode string) (*mcp.CallToolResult, error) {
	msgID, errRes := s.reactionMessageID(req)
	if errRes != nil {
		return errRes, nil
	}
	emoji := req.GetString("emoji", "")

	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	var bus domain.EventBus
	if s.hub != nil {
		bus = s.hub.bus
	}
	res, status, err := executeReactionMutation(s.store, s.hub, bus, s.policy, callerFromCtx(ctx), identity, msgID, emoji, mode)
	if err != nil {
		if status >= 500 {
			return nil, err
		}
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}

// reactionMessageID resolves a reaction tool's target from message_id or
// channel + seq.
func (s *SharkfinMCP) reactionMessageID(req mcp.CallToolRequest) (int64, *mcp.CallToolResult) {
	var msgID, seq int64
	if p := optionalInt64(req, "message_id"); p != nil {
		msgID = *p
	}
	if p := optionalInt64(req, "seq"); p != nil {
		seq = *p
	}
	id, _, err := resolveMessageRef(s.store, msgID, req.GetString("channel", ""), seq)
	if err != nil {
		if msgID == 0 && seq == 0 && req.GetString("channel", "") == "" {
			return 0, mcp.NewToolResultError("message_id (or channel + seq) is required")
		}
		return 0, mcp.NewToolResultError(err.Error())
	}
	return id, nil
}

func (s *SharkfinMCP) handleReactionAdd(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return s.handleReactionMutate(ctx, req, "add")
}

func (s *SharkfinMCP) handleReactionRemove(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return s.handleReactionMutate(ctx, req, "remove")
}

func (s *SharkfinMCP) handleReactionList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	msgID, errRes := s.reactionMessageID(req)
	if errRes != nil {
		return errRes, nil
	}
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	res, status, err := executeReactionList(s.store, s.policy, callerFromCtx(ctx), identity, msgID)
	if err != nil {
		if status >= 500 {
			return nil, err
		}
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}

// --- Role handle handlers ---

func (s *SharkfinMCP) handleHandleClaim(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ident, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	res, err := s.handles().Claim(callerFromCtx(ctx), ident, req.GetString("handle", ""))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res.proto())
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleHandleRelease(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ident, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	res, err := s.handles().Release(callerFromCtx(ctx), ident, req.GetString("handle", ""))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res.proto())
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleHandleList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	view, err := s.directoryView(ctx)
	if err != nil {
		return nil, err
	}
	views, err := s.handles().List(view, !req.GetBool("all", false))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := json.Marshal(clientList(views))
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) prompts() *promptService {
	svc := &promptService{store: s.store, hub: s.hub, policy: s.policy, mediaEnabled: s.media != nil}
	if s.hub != nil {
		svc.bus = s.hub.bus
	}
	return svc
}

func (s *SharkfinMCP) handleAsk(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	ask, errText := mcpAskRequest(req.GetArguments())
	if errText != "" {
		return mcp.NewToolResultError(errText), nil
	}
	res, status, err := s.prompts().Ask(callerFromCtx(ctx), identity, ask)
	if err != nil {
		if status >= 500 {
			return nil, err
		}
		return mcp.NewToolResultError(err.Error()), nil
	}
	if res.GetPrompt().GetKind() == domain.PromptKindChecklist {
		return mcp.NewToolResultText(fmt.Sprintf("checklist sent (id: %d, seq: %d, ref: #%s#%d); every tick arrives as a message mentioning you", res.Id, res.Seq, res.Channel, res.Seq)), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("question sent (id: %d, seq: %d, ref: #%s#%d); the answer arrives as a message mentioning you", res.Id, res.Seq, res.Channel, res.Seq)), nil
}

func (s *SharkfinMCP) handleAnswer(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	msgID, errRes := s.reactionMessageID(req)
	if errRes != nil {
		return errRes, nil
	}
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	res, status, err := s.prompts().Answer(callerFromCtx(ctx), identity, answerRequest{
		MessageID: msgID,
		Choices:   req.GetStringSlice("choices", nil),
		OtherText: optionalString(req, "other_text"),
		Note:      req.GetString("note", ""),

		SenderMetadata: mcpSenderMetadata(req),
	})
	if err != nil {
		if status >= 500 {
			return nil, err
		}
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}

// mcpSenderMetadata reads a tool's sender_metadata argument, a JSON object
// string; nil when it is absent or blank.
func mcpSenderMetadata(req mcp.CallToolRequest) json.RawMessage {
	if sm := strings.TrimSpace(req.GetString(domain.SenderMetadataKey, "")); sm != "" {
		return json.RawMessage(sm)
	}
	return nil
}

// mcpAskRequest reads the ask tool's arguments. errText is set for bad
// image or option_media specs.
func mcpAskRequest(args map[string]any) (askRequest, string) {
	req := mcp.CallToolRequest{}
	req.Params.Arguments = args
	ask := askRequest{
		Channel:       req.GetString("channel", ""),
		Question:      req.GetString("question", ""),
		Multi:         req.GetBool("multi", false),
		Checklist:     req.GetBool("checklist", false),
		Other:         req.GetBool("other", false),
		For:           req.GetStringSlice("for", nil),
		AttachmentIDs: req.GetStringSlice("attachment_ids", nil),
		Media:         strings.TrimSpace(req.GetString("media", "")),
		OtherLabel:    req.GetString("other_label", ""),
		ReplyTo:       req.GetStringSlice("reply_to", nil),

		SenderMetadata: mcpSenderMetadata(req),
	}
	for _, spec := range req.GetStringSlice("options", nil) {
		ask.Options = append(ask.Options, domain.ParseOptionSpec(spec))
	}
	for i := range ask.Options {
		if ask.Options[i].ID == "" {
			ask.Options[i].ID = string(rune('A' + i))
		}
	}
	link := func(arg, what string, set func(o *domain.PromptOption, att string)) string {
		for _, spec := range req.GetStringSlice(arg, nil) {
			id, att, ok := strings.Cut(spec, "=")
			if !ok {
				return arg + " must be ID=attachment_id"
			}
			found := false
			for i := range ask.Options {
				if strings.EqualFold(ask.Options[i].ID, strings.TrimSpace(id)) {
					set(&ask.Options[i], strings.TrimSpace(att))
					found = true
				}
			}
			if !found {
				return fmt.Sprintf("%s for unknown option %q", what, id)
			}
		}
		return ""
	}
	if e := link("images", "image", func(o *domain.PromptOption, att string) { o.Image = att }); e != "" {
		return ask, e
	}
	if e := link("option_media", "media", func(o *domain.PromptOption, att string) { o.Media = att }); e != "" {
		return ask, e
	}
	return ask, ""
}

func (s *SharkfinMCP) handleChecklistToggle(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	msgID, errRes := s.reactionMessageID(req)
	if errRes != nil {
		return errRes, nil
	}
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	checked := req.GetBool("checked", true)
	res, status, err := s.prompts().ToggleChecklist(callerFromCtx(ctx), identity, checklistToggleRequest{
		MessageID: msgID,
		ItemID:    req.GetString("item_id", ""),
		Checked:   &checked,

		SenderMetadata: mcpSenderMetadata(req),
	})
	if err != nil {
		if status >= 500 {
			return nil, err
		}
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}

func (s *SharkfinMCP) handleUpdateCard(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	msgID, errRes := s.reactionMessageID(req)
	if errRes != nil {
		return errRes, nil
	}
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	raw := strings.TrimSpace(req.GetString("a2ui", ""))
	quoted, _ := json.Marshal(raw)
	ur := cardUpdateRequest{MessageID: msgID, A2UI: json.RawMessage(quoted)}
	if p := optionalInt64(req, "expected_revision"); p != nil {
		ur.ExpectedRevision = int(*p)
	}
	res, err := s.prompts().UpdateCard(callerFromCtx(ctx), identity, ur)
	if err != nil {
		var ce *cardActionError
		if errors.As(err, &ce) {
			if ce.Status >= 500 {
				return nil, err
			}
			if ce.Body != nil {
				b, _ := marshalClient(ce.Body)
				return mcp.NewToolResultError(string(b)), nil
			}
		}
		if isCardError(err) {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}
