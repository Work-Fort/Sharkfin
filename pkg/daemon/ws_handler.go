// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"github.com/gorilla/websocket"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true // same-origin or non-browser client
		}
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return u.Host == r.Host
	},
}

// WSHandler handles WebSocket connections for non-MCP clients.
type WSHandler struct {
	store       domain.Store
	hub         *Hub
	presence    *PresenceHandler
	pongTimeout time.Duration
	version     string
	policy      *policy.Reloader
	teams       *teams.Directory
	bootstrap   *auth.BootstrapSuperAdmins
	media       *MediaService
	// agentControl is set when Flow is configured to hold and release agents.
	agentControl bool
}

// SetMedia enables attachment URL issuance on WS payloads.
func (h *WSHandler) SetMedia(m *MediaService) { h.media = m }

// NewWSHandler creates a new WebSocket handler.
func NewWSHandler(store domain.Store, hub *Hub, presence *PresenceHandler, pongTimeout time.Duration, version string) *WSHandler {
	return &WSHandler{store: store, hub: hub, presence: presence, pongTimeout: pongTimeout, version: version}
}

// SetPolicy configures an optional hot-reloaded policy for channel ACLs.
func (h *WSHandler) SetPolicy(pol *policy.Reloader) {
	h.policy = pol
}

// SetTeams enables Hive teams.
func (h *WSHandler) SetTeams(dir *teams.Directory) {
	h.teams = dir
}

// SetBootstrapSuperAdmins configures the bootstrap super_admin allowlist.
func (h *WSHandler) SetBootstrapSuperAdmins(boot *auth.BootstrapSuperAdmins) {
	h.bootstrap = boot
}

func (h *WSHandler) effectivePongTimeout() time.Duration {
	return resolveDurationSetting(h.store, domain.SettingPresenceTimeout, h.pongTimeout, 5*time.Second)
}

func (h *WSHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	caller, localIdentity, err := provisionCaller(r.Context(), h.store, h.policy, h.bootstrap)
	if err != nil {
		if errors.Is(err, errForbidden) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if errors.Is(err, errUnauthorized) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if errors.Is(err, domain.ErrIdentityConflict) {
			http.Error(w, domain.ErrIdentityConflict.Error(), http.StatusConflict)
			return
		}
		http.Error(w, "identity provisioning failed", http.StatusInternalServerError)
		return
	}

	notificationsOnly := r.URL.Query().Get("notifications_only") == "true"

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	username := localIdentity.Username
	identityID := localIdentity.ID
	senderType := localIdentity.Type
	pongTimeout := h.effectivePongTimeout()
	pingInterval := pongTimeout / 2

	client := &WSClient{username: username, identityID: identityID, authIdentity: caller, identityType: senderType, person: isPerson(r.Context(), caller, localIdentity), send: make(chan []byte, 256), hub: h.hub}
	h.hub.Register(client)
	log.Info("ws: connect", "user", username, "notifications_only", notificationsOnly, "clients", h.hub.ClientCount())

	defer func() {
		if lastConn := h.hub.Unregister(client); lastConn && !h.hub.Connected(username) && !presenceIsOnline(h.presence, username) {
			st := h.hub.GetPresenceState(username)
			h.hub.BroadcastPresence(username, false, st.State, st.WorkItem)
		}
		log.Info("ws: disconnect", "user", username, "clients", h.hub.ClientCount())
	}()

	// Set up keepalive
	conn.SetReadDeadline(time.Now().Add(pongTimeout))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(pongTimeout))
		return nil
	})

	// Write pump goroutine — sends outbound messages and pings
	sendCh := client.send
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case msg, ok := <-sendCh:
				if !ok {
					return
				}
				conn.SetWriteDeadline(time.Now().Add(pingInterval))
				if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
					return
				}
			case <-ticker.C:
				conn.SetWriteDeadline(time.Now().Add(pingInterval))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	}()

	// Read pump — reads client requests
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}

		var req wsRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			sendError(sendCh, "", "invalid JSON")
			continue
		}

		t0 := time.Now()
		switch req.Type {
		case "ping":
			sendPong(sendCh, req.Ref)
		case "version":
			sendReply(sendCh, req.Ref, true, map[string]string{"version": h.version})

		// Allowed in notifications_only mode (no permission check needed)
		case "capabilities":
			perms, err := h.store.GetUserPermissions(username)
			if err != nil {
				sendError(sendCh, req.Ref, err.Error())
				break
			}
			if !h.agentControl || !client.person {
				perms = withoutAgentControl(perms)
			}
			sendReply(sendCh, req.Ref, true, clientCapabilities{&sharkfinv1.ClientCapabilities{Permissions: perms, Teams: ownTeams(h.teams, caller)}})
		case "set_state":
			var d struct {
				State    string `json:"state"`
				WorkItem string `json:"work_item"`
			}
			json.Unmarshal(req.D, &d)
			state, workItem, err := ValidatePresenceState(d.State, d.WorkItem)
			if err != nil {
				sendError(sendCh, req.Ref, err.Error())
				break
			}
			h.hub.SetPresenceState(username, state, workItem)
			h.hub.BroadcastPresence(username, true, state, workItem)
			sendReply(sendCh, req.Ref, true, nil)

		// All remaining actions are blocked in notifications_only mode
		case "user_list":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "user_list") {
				h.handleWSUserList(sendCh, req.Ref, caller, identityID)
			}
		case "channel_list":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "channel_list") {
				h.handleWSChannelList(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "channel_create":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "create_channel") {
				h.handleWSChannelCreate(sendCh, req.Ref, req.D, caller, username, identityID)
			}
		case "channel_rename":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "rename_channel") {
				h.handleWSChannelRename(sendCh, req.Ref, req.D, caller, username)
			}
		case "channel_set_visibility":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, permChangeChannelVisibility) {
				h.handleWSChannelSetVisibility(sendCh, req.Ref, req.D, caller, username)
			}
		case "channel_set_team":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, permSetChannelTeam) {
				h.handleWSChannelSetTeam(sendCh, req.Ref, req.D, caller, username)
			}
		case "channel_set_default":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, permSetDefaultChannel) {
				h.handleWSChannelSetDefault(sendCh, req.Ref, req.D, caller, username)
			}
		case "channel_move":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, permMoveChannel) {
				h.handleWSChannelMove(sendCh, req.Ref, req.D, caller, username)
			}
		case "channel_archive":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "archive_channel") {
				h.handleWSChannelArchive(sendCh, req.Ref, req.D, caller, username, true)
			}
		case "channel_unarchive":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "archive_channel") {
				h.handleWSChannelArchive(sendCh, req.Ref, req.D, caller, username, false)
			}
		case "channel_invite":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "invite_channel") {
				h.handleWSChannelInvite(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "channel_join":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "join_channel") {
				h.handleWSChannelJoin(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "channel_notify":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "channel_list") {
				h.handleWSChannelNotify(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "channel_star":
			// The permission depends on the channel type, so the handler checks it.
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSChannelStar(sendCh, req.Ref, req.D, caller, username, identityID)
			}
		case "send_message":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "send_message") {
				h.handleWSSendMessage(sendCh, req.Ref, req.D, caller, username, senderType, identityID)
			}
		case "attachment_urls":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "history") {
				h.handleWSAttachmentURLs(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "history":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "history") {
				h.handleWSHistory(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "feed":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "history") {
				h.handleWSFeed(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "unread_messages":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "unread_messages") {
				h.handleWSUnreadMessages(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "unread_counts":
			if h.checkPermission(sendCh, req.Ref, username, "unread_counts") {
				h.handleWSUnreadCounts(sendCh, req.Ref, identityID)
			}
		case "dm_list":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "dm_list") {
				h.handleWSDMList(sendCh, req.Ref, identityID)
			}
		case "dm_open":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "dm_open") {
				h.handleWSDMOpen(sendCh, req.Ref, req.D, caller, username, identityID)
			}
		case "mark_read":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "mark_read") {
				h.handleWSMarkRead(sendCh, req.Ref, req.D, caller, username, senderType, identityID)
			}
		case "read_cursors":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "history") {
				h.handleWSReadCursors(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "set_setting":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "manage_roles") {
				h.handleWSSetSetting(sendCh, req.Ref, req.D, caller, username)
			}
		case "get_settings":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "manage_roles") {
				h.handleWSGetSettings(sendCh, req.Ref)
			}
		case "mention_group_create":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSMentionGroupCreate(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "mention_group_delete":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSMentionGroupDelete(sendCh, req.Ref, req.D, caller, username, identityID)
			}
		case "mention_group_get":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSMentionGroupGet(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "mention_group_list":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSMentionGroupList(sendCh, req.Ref, caller, identityID)
			}
		case "mention_group_add_member":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSMentionGroupAddMember(sendCh, req.Ref, req.D, caller, username, identityID)
			}
		case "mention_group_remove_member":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSMentionGroupRemoveMember(sendCh, req.Ref, req.D, caller, username, identityID)
			}
		case "handle_claim", "handle_release":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSHandleMutate(sendCh, req.Ref, req.D, caller, username, req.Type)
			}
		case "handle_list":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSHandleList(sendCh, req.Ref, req.D, caller, identityID)
			}
		case "ask":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSAsk(sendCh, req.Ref, req.D, caller, username)
			}
		case "a2ui_respond":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSAnswer(sendCh, req.Ref, req.D, caller, username)
			}
		case "a2ui_checklist_toggle":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSChecklistToggle(sendCh, req.Ref, req.D, caller, username)
			}
		case "a2ui_card_action":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSCardAction(sendCh, req.Ref, req.D, caller, username)
			}
		case "a2ui_card_error":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSCardError(sendCh, req.Ref, req.D, caller, username)
			}
		case "a2ui_card_update":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else {
				h.handleWSCardUpdate(sendCh, req.Ref, req.D, caller, username)
			}
		case "reaction_add":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "send_message") {
				h.handleWSReactionMutate(sendCh, req.Ref, req.D, caller, username, "add")
			}
		case "reaction_remove":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "send_message") {
				h.handleWSReactionMutate(sendCh, req.Ref, req.D, caller, username, "remove")
			}
		case "reaction_toggle":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "send_message") {
				h.handleWSReactionMutate(sendCh, req.Ref, req.D, caller, username, "toggle")
			}
		case "reaction_list":
			if notificationsOnly {
				sendError(sendCh, req.Ref, "notification-only connection")
			} else if h.checkPermission(sendCh, req.Ref, username, "history") {
				h.handleWSReactionList(sendCh, req.Ref, req.D, caller, username)
			}
		default:
			sendError(sendCh, req.Ref, fmt.Sprintf("unknown type: %s", req.Type))
		}
		if elapsed := time.Since(t0); elapsed > 50*time.Millisecond {
			log.Warn("ws: slow handler", "type", req.Type, "user", username, "elapsed", elapsed)
		}
	}
}

// checkPermission verifies the user has the given permission, sending an error if not.
func (h *WSHandler) checkPermission(sendCh chan<- []byte, ref, username, permission string) bool {
	ok, err := h.store.HasPermission(username, permission)
	if err != nil || !ok {
		sendError(sendCh, ref, fmt.Sprintf("permission denied: %s", permission))
		return false
	}
	return true
}

// --- Request handlers ---

func (h *WSHandler) handleWSUserList(sendCh chan<- []byte, ref string, caller auth.Identity, identityID string) {
	view, err := newDirectoryView(h.store, h.policy, caller, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	identities, err := h.store.ListIdentities()
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	users := buildUserList(h.hub, h.presence, view.identities(identities))
	h.markAutocompleteHidden(users, identities)
	sendReply(sendCh, ref, true, map[string]interface{}{"users": users})
}

// markAutocompleteHidden flags the users that the policy's autocomplete section
// keeps out of @-mention suggestions. Mention resolution is not affected.
func (h *WSHandler) markAutocompleteHidden(users []userListEntry, identities []domain.Identity) {
	pol := h.policy.Current()
	if pol == nil || pol.Autocomplete == nil {
		return
	}
	hidden := make(map[string]bool)
	for _, i := range identities {
		if pol.IsAutocompleteHidden(i.AuthID, i.Username, i.Type) {
			hidden[i.Username] = true
		}
	}
	if pol.HideHandleHolders() {
		handles, err := h.handles().List(nil, true)
		if err != nil {
			log.Warn("ws: list handles for autocomplete", "err", err)
		}
		for _, v := range handles {
			if v.Holder != "" {
				hidden[v.Holder] = true
			}
		}
	}
	for i := range users {
		users[i].AutocompleteHidden = hidden[users[i].Username]
	}
}

func (h *WSHandler) handleWSChannelList(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	var d struct {
		IncludeArchived bool `json:"include_archived"`
	}
	if len(rawD) > 0 {
		_ = json.Unmarshal(rawD, &d)
	}
	t0 := time.Now()
	channels, err := h.store.ListAllChannelsWithMembership(identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	dbElapsed := time.Since(t0)
	type channelInfo struct {
		UUID           string                  `json:"uuid"`
		Name           string                  `json:"name"`
		DisplayName    string                  `json:"display_name,omitempty"`
		ParentID       *int64                  `json:"parent_id,omitempty"`
		ParentUUID     string                  `json:"parent_uuid,omitempty"`
		ParentName     string                  `json:"parent_name,omitempty"`
		Public         bool                    `json:"public"`
		Member         bool                    `json:"member"`
		NotifyLevel    string                  `json:"notify_level,omitempty"`
		NotifyCritical bool                    `json:"notify_critical,omitempty"`
		Archived       bool                    `json:"archived,omitempty"`
		ArchivedAt     string                  `json:"archived_at,omitempty"`
		ArchivedBy     string                  `json:"archived_by,omitempty"`
		Starred        bool                    `json:"starred,omitempty"`
		Aliases        []string                `json:"aliases,omitempty"`
		Team           *sharkfinv1.ChannelTeam `json:"team,omitempty"`
		Default        bool                    `json:"default,omitempty"`
	}
	view := newTeamView(h.teams, h.policy, caller)
	list := []channelInfo{}
	for _, ch := range channels {
		if ch.IsArchived() && !d.IncludeArchived {
			continue
		}
		// Non-members cannot read or join a private channel over WS, so
		// listing it would only leak its name.
		if !ch.Public && !ch.Member {
			continue
		}
		if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
			continue
		}
		nl := ""
		if ch.Member {
			nl = ch.NotifyLevel
		}
		item := channelInfo{
			UUID:           ch.UUID,
			Name:           ch.Name,
			DisplayName:    ch.DisplayName,
			ParentID:       ch.ParentID,
			ParentUUID:     ch.ParentUUID,
			ParentName:     ch.ParentName,
			Public:         ch.Public,
			Member:         ch.Member,
			NotifyLevel:    nl,
			NotifyCritical: ch.NotifyCritical,
			Archived:       ch.IsArchived(),
			ArchivedBy:     ch.ArchivedBy,
			Starred:        ch.Starred,
			Aliases:        ch.Aliases,
			Team:           view.team(ch.TeamID),
			Default:        ch.DefaultLevel != "",
		}
		if ch.ArchivedAt != nil {
			item.ArchivedAt = ch.ArchivedAt.UTC().Format(time.RFC3339)
		}
		list = append(list, item)
	}
	sendReply(sendCh, ref, true, map[string]interface{}{"channels": list})
	log.Debug("ws: channel_list", "identity_id", identityID, "count", len(list), "db", dbElapsed, "total", time.Since(t0))
}

func (h *WSHandler) handleWSChannelCreate(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string, identityID string) {
	var d struct {
		Name    string   `json:"name"`
		Public  *bool    `json:"public"`
		Parent  string   `json:"parent"`
		Members []string `json:"members"`
		Team    string   `json:"team"`

		DisplayName string `json:"display_name"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	creator, err := h.store.GetIdentityByID(identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	public := false
	publicSet := d.Public != nil
	if publicSet {
		public = *d.Public
	}
	res, err := executeChannelCreate(h.store, h.policy, h.teams, caller, creator, d.Name, public, publicSet, d.Parent, d.Members, d.Team, d.DisplayName)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSChannelRename(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d struct {
		Channel     string  `json:"channel"`
		Name        string  `json:"name"`
		DisplayName *string `json:"display_name"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	res, err := executeChannelNaming(h.store, h.hub, h.policy, caller, username, d.Channel, d.Name, d.DisplayName)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSChannelSetVisibility(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d struct {
		Channel string `json:"channel"`
		Public  *bool  `json:"public"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	res, err := executeChannelVisibility(h.store, h.hub, h.policy, caller, username, d.Channel, d.Public)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSChannelSetTeam(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d sharkfinv1.SetChannelTeamRequest
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	res, err := executeChannelTeam(h.store, h.hub, h.policy, h.teams, caller, username, d.Channel, d.Team)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSChannelSetDefault(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d sharkfinv1.SetChannelDefaultRequest
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	res, err := executeChannelDefault(h.store, h.hub, h.policy, caller, username, d.Channel, d.Default)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSChannelMove(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d moveChannelRequest
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	res, err := executeChannelMove(h.store, h.hub, h.policy, caller, username, d.Channel, d.Parent)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSChannelArchive(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string, archived bool) {
	var d struct {
		Channel string `json:"channel"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	res, err := executeChannelArchive(h.store, h.hub, h.policy, caller, username, d.Channel, archived)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSChannelInvite(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, callerID string) {
	var d struct {
		Channel  string `json:"channel"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}

	ch, err := h.store.GetChannelByRef(d.Channel)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if !checkPolicyChannel(h.policy, caller, ch.UUID, ch.Name, "manage") {
		sendError(sendCh, ref, "permission denied by policy: manage "+ch.Name)
		return
	}
	if ch.Type == "dm" {
		sendError(sendCh, ref, errInviteDM.Error())
		return
	}

	isMember, err := h.store.IsChannelMember(ch.ID, callerID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if !isMember {
		sendError(sendCh, ref, "you are not a participant of this channel")
		return
	}

	view, err := newDirectoryView(h.store, h.policy, caller, callerID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	invitee := view.find(h.store, d.Username)
	if invitee == nil {
		sendError(sendCh, ref, fmt.Sprintf("user not found: %s", d.Username))
		return
	}

	if err := h.store.AddChannelMember(ch.ID, invitee.ID); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, nil)
}

func (h *WSHandler) handleWSChannelJoin(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	var d struct {
		Channel string `json:"channel"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}

	ch, err := h.store.GetChannelByRef(d.Channel)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		sendError(sendCh, ref, "permission denied by policy: read "+ch.Name)
		return
	}

	isMember, err := h.store.IsChannelMember(ch.ID, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if isMember {
		sendError(sendCh, ref, "already a member")
		return
	}
	if err := selfJoinError(ch); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}

	if err := h.store.AddChannelMember(ch.ID, identityID); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, nil)
}

func (h *WSHandler) handleWSChannelNotify(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	var d struct {
		Channel string `json:"channel"`
		notifyChange
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	if err := d.validate(); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	ch, err := h.store.GetChannelByRef(d.Channel)
	if err != nil {
		sendError(sendCh, ref, "channel not found")
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		sendError(sendCh, ref, "permission denied by policy: read "+ch.Name)
		return
	}
	if ch.Type == "dm" || !ch.Public {
		isMember, err := h.store.IsChannelMember(ch.ID, identityID)
		if err != nil {
			sendError(sendCh, ref, err.Error())
			return
		}
		if !isMember {
			if ch.Type == "dm" {
				sendError(sendCh, ref, "you are not a participant of this channel")
			} else {
				sendError(sendCh, ref, "channel is private, requires an invite")
			}
			return
		}
	}

	deadline, err := d.deadline(d.Level, time.Now())
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	res, err := d.apply(h.store, ch, identityID, deadline)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}

	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSSendMessage(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string, senderType string, identityID string) {
	var d struct {
		Channel       string          `json:"channel"`
		Body          string          `json:"body"`
		ThreadID      *int64          `json:"thread_id"`
		Metadata      *string         `json:"metadata"` // JSON string
		AttachmentIDs []string        `json:"attachment_ids"`
		ReplyTo       []string        `json:"reply_to"`
		A2UI          json.RawMessage `json:"a2ui"`
		// For limits who may act on the card.
		For []string `json:"for"`
		// IdempotencyKey makes a repeated send return the first message.
		IdempotencyKey *string `json:"idempotency_key"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	if err := validateIdempotencyKey(d.IdempotencyKey); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if d.Body == "" && len(d.AttachmentIDs) == 0 {
		sendError(sendCh, ref, "body or attachment_ids is required")
		return
	}
	if err := validateAttachmentIDs(d.AttachmentIDs); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if len(d.AttachmentIDs) > 0 && h.media == nil {
		sendError(sendCh, ref, "media uploads are disabled")
		return
	}

	ch, err := h.store.GetChannelByRef(d.Channel)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "write") {
		sendError(sendCh, ref, "permission denied by policy: write "+ch.Name)
		return
	}
	if ch.IsArchived() {
		sendError(sendCh, ref, domain.ErrChannelArchived.Error())
		return
	}

	if !ch.Public {
		isMember, err := h.store.IsChannelMember(ch.ID, identityID)
		if err != nil {
			sendError(sendCh, ref, err.Error())
			return
		}
		if !isMember {
			sendError(sendCh, ref, "you are not a participant of this channel")
			return
		}
	}

	// Read the sender again: its type and metadata may have changed since this
	// connection opened.
	sender, err := h.store.GetIdentityByID(identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	senderType = sender.Type
	view, err := newDirectoryView(h.store, h.policy, caller, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	metadata, err := domain.StampSenderMetadata(d.Metadata, sender.Metadata)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if metadata, err = applyAgentCard(h.store, metadata, d.A2UI, d.Body, d.AttachmentIDs); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if metadata, err = applyCardFor(h.store, view, metadata, d.For); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if metadata, err = domain.ApplyReplyToForSender(h.store, metadata, d.ReplyTo, sender, ch, func(e error) { log.Error("reply_to handle lookup", "err", e) }); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if metadata, err = h.handles().limitReplyTo(view, metadata); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	metadata = stampCardReaders(metadata, sender)
	mentionIDs, mentionUsernames := resolveMentionsFor(h.store, view, ch.ID, identityID, d.Body)

	sent, err := h.store.SendMessageOnce(domain.NewMessage{
		ChannelID: ch.ID, IdentityID: identityID, Body: d.Body, ThreadID: d.ThreadID,
		MentionIdentityIDs: mentionIDs, Metadata: metadata, AttachmentIDs: d.AttachmentIDs,
		Card: newCardFor(h.store, metadata, sender), IdempotencyKey: d.IdempotencyKey,
	})
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	msgID, msgSeq := sent.ID, sent.Seq

	mentionNames := mentionCandidates(d.Body)
	reply := map[string]interface{}{"id": msgID, "seq": msgSeq, "channel": ch.Name}
	if names := h.handles().unreadableMentions(view, sender, ch, mentionNames); len(names) > 0 {
		reply["unreadable_mentions"] = names
	}
	sendReply(sendCh, ref, true, reply)
	if sent.Duplicate {
		return // broadcast when it was first sent
	}
	attachments := orderedAttachments(h.store, d.AttachmentIDs)

	// Broadcast to other WS clients
	msg := domain.Message{
		ID:          msgID,
		Seq:         msgSeq,
		ChannelID:   ch.ID,
		IdentityID:  identityID,
		Body:        d.Body,
		CreatedAt:   time.Now(),
		From:        username,
		FromType:    senderType,
		FromSubject: caller.ID,
		FromGroups:  caller.Groups,
		Metadata:    metadata,
		Attachments: attachments,
	}
	h.hub.recordMessage(transportWS)
	h.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, msg, mentionUsernames, d.ThreadID, h.store, mentionIDs)
	h.handles().WarnUnattended(ch, view, username, mentionNames)
}

// handleWSAttachmentURLs refreshes signed media URLs (same rules as
// POST /api/v1/attachments/urls).
func (h *WSHandler) handleWSAttachmentURLs(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	if h.media == nil {
		sendError(sendCh, ref, "media is disabled")
		return
	}
	var d struct {
		IDs         []string `json:"ids"`
		Disposition string   `json:"disposition"`
		Proxy       bool     `json:"proxy"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	urls, err := h.media.RefreshURLs(context.Background(), h.policy, caller, identityID, d.IDs, d.Disposition, d.Proxy)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, map[string]any{"urls": urls})
}

func (h *WSHandler) handles() *handleService {
	svc := &handleService{store: h.store, hub: h.hub, policy: h.policy, teams: h.teams}
	if h.presence != nil {
		svc.presence = h.presence
	}
	return svc
}

func (h *WSHandler) handleWSHistory(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	var d struct {
		Channel   string `json:"channel"`
		Before    *int64 `json:"before"`
		After     *int64 `json:"after"`
		BeforeSeq *int64 `json:"before_seq"`
		AfterSeq  *int64 `json:"after_seq"`
		Limit     int    `json:"limit"`
		ThreadID  *int64 `json:"thread_id"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	bySeq := d.BeforeSeq != nil || d.AfterSeq != nil
	if bySeq && (d.Before != nil || d.After != nil) {
		sendError(sendCh, ref, "before_seq/after_seq cannot be combined with before/after")
		return
	}

	ch, err := h.store.GetChannelByRef(d.Channel)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		sendError(sendCh, ref, "permission denied by policy: read "+ch.Name)
		return
	}

	isMember, err := h.store.IsChannelMember(ch.ID, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if !isMember && !ch.Public {
		sendError(sendCh, ref, "you are not a participant of this channel")
		return
	}

	if d.Limit <= 0 {
		d.Limit = 50
	}

	var messages []domain.Message
	if bySeq {
		messages, err = h.store.GetMessagesBySeq(ch.ID, d.BeforeSeq, d.AfterSeq, d.Limit, d.ThreadID)
	} else {
		messages, err = h.store.GetMessages(ch.ID, d.Before, d.After, d.Limit, d.ThreadID)
	}
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}

	type msgInfo struct {
		ID               int64                       `json:"id"`
		Seq              int64                       `json:"seq"`
		From             string                      `json:"from"`
		FromType         string                      `json:"from_type"`
		Body             string                      `json:"body"`
		SentAt           string                      `json:"sent_at"`
		ThreadID         *int64                      `json:"thread_id,omitempty"`
		Mentions         []string                    `json:"mentions,omitempty"`
		MentionsExplicit bool                        `json:"mentions_explicit,omitempty"`
		Reactions        []domain.ReactionGroup      `json:"reactions,omitempty"`
		PromptResponses  []domain.PromptResponse     `json:"prompt_responses,omitempty"`
		ChecklistState   []domain.ChecklistItemState `json:"checklist_state,omitempty"`
		Attachments      []attachmentView            `json:"attachments,omitempty"`
		Metadata         *string                     `json:"metadata,omitempty"`
	}
	list := []msgInfo{}
	for _, m := range messages {
		ft := m.FromType
		if ft == "" {
			ft = "user"
		}
		list = append(list, msgInfo{
			ID:               m.ID,
			Seq:              m.Seq,
			From:             m.From,
			FromType:         ft,
			Body:             m.Body,
			SentAt:           m.CreatedAt.UTC().Format(time.RFC3339),
			ThreadID:         m.ThreadID,
			Mentions:         m.Mentions,
			MentionsExplicit: m.MentionsExplicit,
			Reactions:        m.Reactions,
			PromptResponses:  m.PromptResponses,
			ChecklistState:   m.ChecklistState,
			Attachments:      h.media.attachmentViews(context.Background(), m.Attachments),
			Metadata:         m.Metadata,
		})
	}
	sendReply(sendCh, ref, true, map[string]interface{}{"channel": ch.Name, "messages": list})
}

func (h *WSHandler) handleWSUnreadMessages(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	var d struct {
		Channel      string `json:"channel"`
		MentionsOnly bool   `json:"mentions_only"`
		ThreadID     *int64 `json:"thread_id"`
	}
	if rawD != nil {
		json.Unmarshal(rawD, &d)
	}

	var channelID *int64
	if d.Channel != "" {
		ch, err := h.store.GetChannelByRef(d.Channel)
		if err != nil {
			sendError(sendCh, ref, err.Error())
			return
		}
		if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
			sendError(sendCh, ref, "permission denied by policy: read "+ch.Name)
			return
		}
		ok, err := canReadUnread(h.store, ch, identityID)
		if err != nil {
			sendError(sendCh, ref, err.Error())
			return
		}
		if !ok {
			sendError(sendCh, ref, errJoinNotParticipant.Error())
			return
		}
		channelID = &ch.ID
	}

	messages, err := h.store.GetUnreadMessages(identityID, channelID, d.MentionsOnly, d.ThreadID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}

	type channelRef struct {
		name   string
		uuid   string
		public bool
	}
	channelNames := make(map[int64]channelRef)
	type msgInfo struct {
		Channel          string                      `json:"channel"`
		ID               int64                       `json:"id"`
		Seq              int64                       `json:"seq"`
		From             string                      `json:"from"`
		FromType         string                      `json:"from_type"`
		Body             string                      `json:"body"`
		SentAt           string                      `json:"sent_at"`
		ThreadID         *int64                      `json:"thread_id,omitempty"`
		Mentions         []string                    `json:"mentions,omitempty"`
		MentionsExplicit bool                        `json:"mentions_explicit,omitempty"`
		Reactions        []domain.ReactionGroup      `json:"reactions,omitempty"`
		PromptResponses  []domain.PromptResponse     `json:"prompt_responses,omitempty"`
		ChecklistState   []domain.ChecklistItemState `json:"checklist_state,omitempty"`
		Attachments      []attachmentView            `json:"attachments,omitempty"`
		Metadata         *string                     `json:"metadata,omitempty"`
	}
	list := []msgInfo{}
	for _, m := range messages {
		cr, ok := channelNames[m.ChannelID]
		if !ok {
			if ch, err := h.store.GetChannelByID(m.ChannelID); err == nil {
				cr = channelRef{name: ch.Name, uuid: ch.UUID, public: ch.Public && ch.Type != "dm"}
			}
			channelNames[m.ChannelID] = cr
		}
		if cr.name != "" && !checkPolicyChannelAccess(h.policy, caller, cr.uuid, cr.name, cr.public, "read") {
			continue
		}
		ft := m.FromType
		if ft == "" {
			ft = "user"
		}
		list = append(list, msgInfo{
			Channel:          cr.name,
			ID:               m.ID,
			Seq:              m.Seq,
			From:             m.From,
			FromType:         ft,
			Body:             m.Body,
			SentAt:           m.CreatedAt.UTC().Format(time.RFC3339),
			ThreadID:         m.ThreadID,
			Mentions:         m.Mentions,
			MentionsExplicit: m.MentionsExplicit,
			Reactions:        m.Reactions,
			PromptResponses:  m.PromptResponses,
			ChecklistState:   m.ChecklistState,
			Attachments:      h.media.attachmentViews(context.Background(), m.Attachments),
			Metadata:         m.Metadata,
		})
	}
	sendReply(sendCh, ref, true, map[string]interface{}{"messages": list})
}

// handleWSFeed serves the read-only Latest feed: messages across the caller's
// joined, non-archived channels (no DMs), newest page first, returned in
// ascending order. It never touches read cursors.
func (h *WSHandler) handleWSFeed(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	var d struct {
		BeforeID     *int64 `json:"before_id"`
		Limit        int    `json:"limit"`
		MentionsOnly bool   `json:"mentions_only"`
	}
	if len(rawD) > 0 {
		if err := json.Unmarshal(rawD, &d); err != nil {
			sendError(sendCh, ref, "invalid arguments")
			return
		}
	}
	if d.Limit <= 0 {
		d.Limit = 50
	}
	if d.Limit > 200 {
		d.Limit = 200
	}

	type channelRef struct {
		ok   bool
		name string
	}
	allowed := make(map[int64]channelRef)
	channelAllowed := func(id int64) channelRef {
		if cr, ok := allowed[id]; ok {
			return cr
		}
		var cr channelRef
		if ch, err := h.store.GetChannelByID(id); err == nil {
			cr = channelRef{name: ch.Name, ok: checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read")}
		}
		allowed[id] = cr
		return cr
	}

	// Fetch limit+1 to compute has_more; drop policy-denied channels and
	// keep paging (bounded) so a page stays full.
	var kept []domain.FeedMessage
	before := d.BeforeID
	hasMore := false
	for attempt := 0; attempt < 5 && len(kept) <= d.Limit; attempt++ {
		batch, err := h.store.GetFeedMessages(identityID, before, d.Limit+1, d.MentionsOnly)
		if err != nil {
			sendError(sendCh, ref, err.Error())
			return
		}
		var page []domain.FeedMessage
		for _, m := range batch {
			if cr := channelAllowed(m.ChannelID); cr.ok {
				page = append(page, m)
			}
		}
		kept = append(page, kept...)
		if len(batch) <= d.Limit {
			hasMore = false
			break
		}
		hasMore = true
		oldest := batch[0].ID
		before = &oldest
	}
	if len(kept) > d.Limit {
		kept = kept[len(kept)-d.Limit:]
		hasMore = true
	}

	type msgInfo struct {
		Channel          string                      `json:"channel"`
		ID               int64                       `json:"id"`
		Seq              int64                       `json:"seq"`
		From             string                      `json:"from"`
		FromType         string                      `json:"from_type"`
		Body             string                      `json:"body"`
		SentAt           string                      `json:"sent_at"`
		ThreadID         *int64                      `json:"thread_id,omitempty"`
		Mentions         []string                    `json:"mentions,omitempty"`
		MentionsExplicit bool                        `json:"mentions_explicit,omitempty"`
		Reactions        []domain.ReactionGroup      `json:"reactions,omitempty"`
		PromptResponses  []domain.PromptResponse     `json:"prompt_responses,omitempty"`
		ChecklistState   []domain.ChecklistItemState `json:"checklist_state,omitempty"`
		Attachments      []attachmentView            `json:"attachments,omitempty"`
		Metadata         *string                     `json:"metadata,omitempty"`
	}
	list := []msgInfo{}
	for _, m := range kept {
		ft := m.FromType
		if ft == "" {
			ft = "user"
		}
		list = append(list, msgInfo{
			Channel:          m.ChannelName,
			ID:               m.ID,
			Seq:              m.Seq,
			From:             m.From,
			FromType:         ft,
			Body:             m.Body,
			SentAt:           m.CreatedAt.UTC().Format(time.RFC3339),
			ThreadID:         m.ThreadID,
			Mentions:         m.Mentions,
			MentionsExplicit: m.MentionsExplicit,
			Reactions:        m.Reactions,
			PromptResponses:  m.PromptResponses,
			ChecklistState:   m.ChecklistState,
			Attachments:      h.media.attachmentViews(context.Background(), m.Attachments),
			Metadata:         m.Metadata,
		})
	}
	sendReply(sendCh, ref, true, map[string]interface{}{"messages": list, "has_more": hasMore})
}

func (h *WSHandler) handleWSUnreadCounts(sendCh chan<- []byte, ref string, identityID string) {
	counts, err := h.store.GetUnreadCounts(identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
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
	sendReply(sendCh, ref, true, map[string]interface{}{"counts": list})
}

func (h *WSHandler) handleWSDMList(sendCh chan<- []byte, ref string, identityID string) {
	dms, err := h.store.ListDMsForUser(identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	type dmInfo struct {
		Channel        string `json:"channel"`
		Participant    string `json:"participant"`
		Starred        bool   `json:"starred,omitempty"`
		NotifyLevel    string `json:"notify_level"`
		NotifyCritical bool   `json:"notify_critical,omitempty"`
	}
	list := []dmInfo{}
	for _, dm := range dms {
		list = append(list, dmInfo{
			Channel: dm.ChannelName, Participant: dm.OtherUsername, Starred: dm.Starred,
			NotifyLevel: dm.NotifyLevel, NotifyCritical: dm.NotifyCritical,
		})
	}
	sendReply(sendCh, ref, true, map[string]interface{}{"dms": list})
}

func (h *WSHandler) handleWSDMOpen(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string, identityID string) {
	var d struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	if d.Username == "" {
		sendError(sendCh, ref, "username is required")
		return
	}
	if d.Username == username {
		sendError(sendCh, ref, "cannot open DM with yourself")
		return
	}

	other, err := resolveDMTarget(h.store, h.policy, caller, d.Username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}

	dmName, created, err := h.store.OpenDM(identityID, other.ID, d.Username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, map[string]interface{}{
		"channel":     dmName,
		"participant": d.Username,
		"created":     created,
	})
}

func (h *WSHandler) handleWSMarkRead(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username, senderType, identityID string) {
	var d struct {
		Channel   string `json:"channel"`
		MessageID *int64 `json:"message_id"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	if d.Channel == "" {
		sendError(sendCh, ref, "channel is required")
		return
	}

	ch, err := h.store.GetChannelByRef(d.Channel)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		sendError(sendCh, ref, "permission denied by policy: read "+ch.Name)
		return
	}

	if !ch.Public {
		isMember, err := h.store.IsChannelMember(ch.ID, identityID)
		if err != nil {
			sendError(sendCh, ref, err.Error())
			return
		}
		if !isMember {
			sendError(sendCh, ref, "you are not a participant of this channel")
			return
		}
	}

	if err := markReadAndBroadcast(h.store, h.hub, ch, identityID, username, senderType, d.MessageID); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, nil)
}

func (h *WSHandler) handleWSReadCursors(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	var d struct {
		Channel string `json:"channel"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	if d.Channel == "" {
		sendError(sendCh, ref, "channel is required")
		return
	}
	ch, err := h.store.GetChannelByRef(d.Channel)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		sendError(sendCh, ref, "permission denied by policy: read "+ch.Name)
		return
	}
	isMember, err := h.store.IsChannelMember(ch.ID, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if !isMember && !ch.Public {
		sendError(sendCh, ref, "you are not a participant of this channel")
		return
	}
	resp, err := buildChannelReadCursors(h.store, ch)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, resp)
}

func (h *WSHandler) handleWSSetSetting(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	d.Key = strings.TrimSpace(d.Key)
	if d.Key == "" {
		sendError(sendCh, ref, "key is required")
		return
	}
	if _, err := executeSetSetting(h.store, h.hub, h.policy, caller, username, d.Key, d.Value); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, nil)
}

func (h *WSHandler) handleWSGetSettings(sendCh chan<- []byte, ref string) {
	settings, err := ServerSettings(h.store)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, map[string]interface{}{"settings": settings})
}

// --- Mention group handlers ---

func (h *WSHandler) handleWSMentionGroupCreate(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	view, err := newDirectoryView(h.store, h.policy, caller, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if view.limited() {
		sendError(sendCh, ref, errGroupCreateDenied.Error())
		return
	}
	var d struct {
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	if !slugRe.MatchString(d.Slug) {
		sendError(sendCh, ref, "invalid slug: must match [a-zA-Z0-9_-]+")
		return
	}
	if strings.EqualFold(d.Slug, "all") {
		sendError(sendCh, ref, "reserved mention name: all")
		return
	}
	if _, err := h.store.GetIdentityByUsername(d.Slug); err == nil {
		sendError(sendCh, ref, fmt.Sprintf("slug conflicts with existing username: %s", d.Slug))
		return
	}
	id, err := h.store.CreateMentionGroup(d.Slug, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, map[string]interface{}{"id": id, "slug": d.Slug})
}

func (h *WSHandler) handleWSMentionGroupDelete(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username, identityID string) {
	var d struct {
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	view, err := newDirectoryView(h.store, h.policy, caller, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	g, err := h.handles().findGroup(view, d.Slug)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if g.CreatedBy != username {
		sendError(sendCh, ref, "only the group creator can delete it")
		return
	}
	if err := h.store.DeleteMentionGroup(g.ID); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, nil)
}

func (h *WSHandler) handleWSMentionGroupGet(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	var d struct {
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	g, err := h.store.GetMentionGroup(d.Slug)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	view, err := newDirectoryView(h.store, h.policy, caller, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	seen, ok := h.handles().visible(view, *g)
	if !ok {
		sendError(sendCh, ref, "mention group not found: "+d.Slug)
		return
	}
	sendReply(sendCh, ref, true, seen)
}

func (h *WSHandler) handleWSMentionGroupList(sendCh chan<- []byte, ref string, caller auth.Identity, identityID string) {
	view, err := newDirectoryView(h.store, h.policy, caller, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	groups, err := h.store.ListMentionGroups()
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, map[string]interface{}{"groups": view.groups(groups)})
}

func (h *WSHandler) handleWSMentionGroupAddMember(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username, identityID string) {
	var d struct {
		Slug     string `json:"slug"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	view, err := newDirectoryView(h.store, h.policy, caller, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	g, err := h.handles().findGroup(view, d.Slug)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if g.Mode == domain.MentionGroupModeExclusive {
		sendError(sendCh, ref, "exclusive handle: use handle_claim instead of adding members")
		return
	}
	if g.CreatedBy != username {
		sendError(sendCh, ref, "only the group creator can manage members")
		return
	}
	identity := view.find(h.store, d.Username)
	if identity == nil {
		sendError(sendCh, ref, fmt.Sprintf("user not found: %s", d.Username))
		return
	}
	if err := h.store.AddMentionGroupMember(g.ID, identity.ID); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, nil)
}

func (h *WSHandler) handleWSMentionGroupRemoveMember(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username, identityID string) {
	var d struct {
		Slug     string `json:"slug"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	view, err := newDirectoryView(h.store, h.policy, caller, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	g, err := h.handles().findGroup(view, d.Slug)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if g.CreatedBy != username {
		sendError(sendCh, ref, "only the group creator can manage members")
		return
	}
	identity := view.find(h.store, d.Username)
	if identity == nil {
		sendError(sendCh, ref, fmt.Sprintf("user not found: %s", d.Username))
		return
	}
	if err := h.store.RemoveMentionGroupMember(g.ID, identity.ID); err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, nil)
}

// --- Wire types and helpers ---

type wsRequest struct {
	Type string          `json:"type"`
	D    json.RawMessage `json:"d"`
	Ref  string          `json:"ref"`
}

func sendReply(sendCh chan<- []byte, ref string, ok bool, d interface{}) {
	env := wsEnvelope{Type: "reply", Ref: ref, OK: &ok, D: d}
	data, _ := json.Marshal(env)
	select {
	case sendCh <- data:
	default:
	}
}

func sendError(sendCh chan<- []byte, ref string, message string) {
	ok := false
	env := wsEnvelope{Type: "error", Ref: ref, OK: &ok, D: map[string]string{"message": message}}
	data, _ := json.Marshal(env)
	select {
	case sendCh <- data:
	default:
	}
}

func sendPong(sendCh chan<- []byte, ref string) {
	ok := true
	env := wsEnvelope{Type: "pong", Ref: ref, OK: &ok}
	data, _ := json.Marshal(env)
	select {
	case sendCh <- data:
	default:
	}
}

func writeWSJSON(conn *websocket.Conn, v interface{}) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return conn.WriteMessage(websocket.TextMessage, data)
}

func (h *WSHandler) handleWSReactionMutate(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string, mode string) {
	var d struct {
		MessageID int64  `json:"message_id"`
		Channel   string `json:"channel"`
		Seq       int64  `json:"seq"`
		Emoji     string `json:"emoji"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	identity, err := h.store.GetIdentityByUsername(username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	var bus domain.EventBus
	if h.hub != nil {
		bus = h.hub.bus
	}
	msgID, _, err := resolveMessageRef(h.store, d.MessageID, d.Channel, d.Seq)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	res, _, err := executeReactionMutation(h.store, h.hub, bus, h.policy, caller, identity, msgID, d.Emoji, mode)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSReactionList(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d struct {
		MessageID int64  `json:"message_id"`
		Channel   string `json:"channel"`
		Seq       int64  `json:"seq"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	identity, err := h.store.GetIdentityByUsername(username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	msgID, _, err := resolveMessageRef(h.store, d.MessageID, d.Channel, d.Seq)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	res, _, err := executeReactionList(h.store, h.policy, caller, identity, msgID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSHandleMutate(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username, op string) {
	var d struct {
		Handle string `json:"handle"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	ident, err := h.store.GetIdentityByUsername(username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	var res *HandleChange
	if op == "handle_claim" {
		res, err = h.handles().Claim(caller, ident, d.Handle)
	} else {
		res, err = h.handles().Release(caller, ident, d.Handle)
	}
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSHandleList(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, identityID string) {
	var d struct {
		All bool `json:"all"`
	}
	if len(rawD) > 0 {
		_ = json.Unmarshal(rawD, &d)
	}
	view, err := newDirectoryView(h.store, h.policy, caller, identityID)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	views, err := h.handles().List(view, !d.All)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, map[string]any{"handles": views})
}

func (h *WSHandler) prompts() *promptService {
	svc := &promptService{store: h.store, hub: h.hub, policy: h.policy, mediaEnabled: h.media != nil}
	if h.hub != nil {
		svc.bus = h.hub.bus
	}
	return svc
}

func (h *WSHandler) handleWSAsk(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d askRequest
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	identity, err := h.store.GetIdentityByUsername(username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	res, _, err := h.prompts().Ask(caller, identity, d)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSAnswer(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d answerRequest
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	identity, err := h.store.GetIdentityByUsername(username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	res, _, err := h.prompts().Answer(caller, identity, d)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}

func (h *WSHandler) handleWSChecklistToggle(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d checklistToggleRequest
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	identity, err := h.store.GetIdentityByUsername(username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	res, _, err := h.prompts().ToggleChecklist(caller, identity, d)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}
