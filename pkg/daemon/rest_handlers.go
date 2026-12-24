// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

// restIdentity auto-provisions and returns the calling identity.
// Returns nil and writes 401/403/500 on failure.
func restIdentity(w http.ResponseWriter, r *http.Request, store domain.Store, polRel *policy.Reloader, bootstrap ...*auth.BootstrapSuperAdmins) (auth.Identity, *domain.Identity) {
	caller, localIdentity, err := provisionCaller(r.Context(), store, polRel, bootstrap...)
	if err != nil {
		if errors.Is(err, errForbidden) {
			http.Error(w, "forbidden by policy", http.StatusForbidden)
			return auth.Identity{}, nil
		}
		if errors.Is(err, errUnauthorized) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return auth.Identity{}, nil
		}
		if errors.Is(err, domain.ErrIdentityConflict) {
			http.Error(w, domain.ErrIdentityConflict.Error(), http.StatusConflict)
			return auth.Identity{}, nil
		}
		log.Error("rest: identity provisioning", "err", err)
		http.Error(w, "identity provisioning failed", http.StatusInternalServerError)
		return auth.Identity{}, nil
	}
	return caller, localIdentity
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// RESTHandler holds all REST endpoint handlers.
type RESTHandler struct {
	store     domain.Store
	hub       *Hub
	bus       domain.EventBus
	policy    *policy.Reloader
	teams     *teams.Directory
	sessions  *auth.SessionManager
	bootstrap *auth.BootstrapSuperAdmins
	presence  listenChecker
	media     *MediaService
	wake      *wakeStreams
	stats     *messageStats
	flow      *flowClient // nil: holding agents is off

	metadataMu   sync.Mutex // serializes identity metadata updates
	notifPrefsMu sync.Mutex // serializes notification preference updates
}

// SetMedia enables attachment endpoints and URL issuance on payloads.
func (h *RESTHandler) SetMedia(m *MediaService) { h.media = m }

// SetPresence configures the presence tracker used for handle holder status.
func (h *RESTHandler) SetPresence(p *PresenceHandler) {
	if p != nil {
		h.presence = p
	}
}

func (h *RESTHandler) handles() *handleService {
	return &handleService{store: h.store, hub: h.hub, presence: h.presence, policy: h.policy, teams: h.teams}
}

func NewRESTHandler(store domain.Store, hub *Hub, bus domain.EventBus) *RESTHandler {
	return &RESTHandler{store: store, hub: hub, bus: bus, wake: newWakeStreams(), stats: newMessageStats(store)}
}

// SetPolicy configures an optional hot-reloaded policy for channel ACLs.
func (h *RESTHandler) SetPolicy(pol *policy.Reloader) {
	h.policy = pol
}

// SetTeams enables Hive teams.
func (h *RESTHandler) SetTeams(dir *teams.Directory) {
	h.teams = dir
}

// SetSessions configures the session manager for session exchange endpoints.
func (h *RESTHandler) SetSessions(sessions *auth.SessionManager) {
	h.sessions = sessions
}

// SetBootstrapSuperAdmins configures the bootstrap super_admin allowlist.
func (h *RESTHandler) SetBootstrapSuperAdmins(boot *auth.BootstrapSuperAdmins) {
	h.bootstrap = boot
}

func (h *RESTHandler) callerIdentity(w http.ResponseWriter, r *http.Request) (auth.Identity, *domain.Identity) {
	return restIdentity(w, r, h.store, h.policy, h.bootstrap)
}

// requirePermission reports whether identity's role holds any of the given
// permissions. Otherwise it writes the error response, naming the first one.
func (h *RESTHandler) requirePermission(w http.ResponseWriter, identity *domain.Identity, permissions ...string) bool {
	for _, perm := range permissions {
		ok, err := h.store.HasPermission(identity.Username, perm)
		if err != nil {
			log.Error("rest: check permission", "permission", perm, "err", err)
			http.Error(w, "permission check failed", http.StatusInternalServerError)
			return false
		}
		if ok {
			return true
		}
	}
	http.Error(w, "permission denied: "+permissions[0], http.StatusForbidden)
	return false
}

// --- POST /api/v1/auth/session ---

func (h *RESTHandler) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	if h.sessions == nil {
		http.Error(w, "session exchange unavailable", http.StatusServiceUnavailable)
		return
	}
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if caller.AuthMethod == "session" {
		http.Error(w, "session exchange requires primary credentials (OIDC JWT or mTLS)", http.StatusBadRequest)
		return
	}

	var effectiveGroups []string
	if pol := h.policy.Current(); pol != nil {
		effectiveGroups = pol.EffectiveGroups(caller.ID, caller.Username, caller.Groups)
	} else {
		effectiveGroups = caller.Groups
	}

	rawToken, expiresAt, err := h.sessions.CreateFor(caller, identity.ID, effectiveGroups)
	if err != nil {
		log.Error("rest: create session", "err", err)
		http.Error(w, "create session failed", http.StatusInternalServerError)
		return
	}

	resp, err := protoObject(&sharkfinv1.CreateSessionResponse{
		Token:     rawToken,
		ExpiresAt: expiresAt.UTC().Format(time.RFC3339),
		Identity:  sessionIdentity(identity, effectiveGroups),
	})
	if err != nil {
		log.Error("rest: create session: encode", "err", err)
		http.Error(w, "create session failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}

func sessionIdentity(id *domain.Identity, effectiveGroups []string) *sharkfinv1.SessionIdentity {
	return &sharkfinv1.SessionIdentity{
		Id:          id.ID,
		Username:    id.Username,
		DisplayName: id.DisplayName,
		Type:        id.Type,
		Role:        id.Role,
		Groups:      effectiveGroups,
	}
}

// --- GET /api/v1/auth/session ---

func (h *RESTHandler) handleGetSession(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}

	var effectiveGroups []string
	if pol := h.policy.Current(); pol != nil {
		effectiveGroups = pol.EffectiveGroups(caller.ID, caller.Username, caller.Groups)
	} else {
		effectiveGroups = caller.Groups
	}
	out := &sharkfinv1.GetSessionResponse{
		AuthMethod: caller.AuthMethod,
		Identity:   sessionIdentity(identity, effectiveGroups),
	}
	if tok, ok := auth.SessionTokenFromContext(r.Context()); ok && h.sessions != nil {
		if _, sess, err := h.sessions.Validate(tok); err == nil {
			out.ExpiresAt = sess.ExpiresAt.UTC().Format(time.RFC3339)
		}
	}
	resp, err := protoObject(out)
	if err != nil {
		log.Error("rest: get session: encode", "err", err)
		http.Error(w, "get session failed", http.StatusInternalServerError)
		return
	}
	if out.ExpiresAt == "" {
		delete(resp, "expires_at") // only session token callers have one
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- DELETE /api/v1/auth/session ---

func (h *RESTHandler) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	tok, _ := auth.SessionTokenFromContext(r.Context())
	if tok == "" {
		if hdr := r.Header.Get("Authorization"); strings.HasPrefix(hdr, auth.SchemeBearer+" ") {
			cand := strings.TrimPrefix(hdr, auth.SchemeBearer+" ")
			if auth.IsSessionOrKeyToken(cand) {
				tok = cand
			}
		}
	}
	if tok != "" && h.sessions != nil {
		if err := h.sessions.Revoke(tok); err != nil {
			log.Error("rest: revoke session", "err", err)
			http.Error(w, "revoke session failed", http.StatusInternalServerError)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		MaxAge:   -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

// --- POST /api/v1/auth/register ---

func (h *RESTHandler) handleRegisterIdentity(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":       identity.ID,
		"username": identity.Username,
		"type":     identity.Type,
		"role":     identity.Role,
	})
}

// channelResp is the metadata-only JSON shape of a channel shared by
// GET /api/v1/channels and GET /api/v1/channels/{channel}.
type channelResp struct {
	ID          int64  `json:"id"`
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	ParentID    *int64 `json:"parent_id,omitempty"`
	ParentUUID  string `json:"parent_uuid,omitempty"`
	ParentName  string `json:"parent_name,omitempty"`
	Public      bool   `json:"public"`
	Member      bool   `json:"member"`
	NotifyLevel string `json:"notify_level,omitempty"`
	// NotifyCritical is whether the caller marked the channel critical.
	NotifyCritical bool                    `json:"notify_critical,omitempty"`
	Archived       bool                    `json:"archived"`
	ArchivedAt     string                  `json:"archived_at,omitempty"`
	ArchivedBy     string                  `json:"archived_by,omitempty"`
	Starred        bool                    `json:"starred,omitempty"`
	Aliases        []string                `json:"aliases,omitempty"`
	Team           *sharkfinv1.ChannelTeam `json:"team,omitempty"`
	Default        bool                    `json:"default,omitempty"`
}

func newChannelResp(ch domain.ChannelWithMembership, view teamView) channelResp {
	nl := ""
	if ch.Member {
		nl = ch.NotifyLevel
	}
	item := channelResp{
		ID:             ch.ID,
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
	return item
}

// --- GET /api/v1/channels ---

func (h *RESTHandler) handleListChannels(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "channel_list") {
		return
	}
	includeArchived := r.URL.Query().Get("include_archived") == "true"
	channels, err := h.store.ListAllChannelsWithMembership(identity.ID)
	if err != nil {
		log.Error("rest: list channels", "err", err)
		http.Error(w, "list channels failed", http.StatusInternalServerError)
		return
	}
	out := []channelResp{}
	view := newTeamView(h.teams, h.policy, caller)
	for _, ch := range channels {
		if ch.IsArchived() && !includeArchived {
			continue
		}
		// With no active policy, private channels are members only. An active
		// policy decides instead, which keeps super_admin discovery.
		if !ch.Public && !ch.Member && (h.policy == nil || h.policy.Current() == nil) {
			continue
		}
		if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
			continue
		}
		item := newChannelResp(ch, view)
		out = append(out, item)
	}
	if out == nil {
		out = []channelResp{}
	}
	writeJSON(w, http.StatusOK, out)
}

// --- POST /api/v1/channels ---

// handleCreateChannel creates a channel or sub-channel. Without an active
// policy the caller's role must hold create_channel. An active policy decides
// instead: executeChannelCreate requires its channel "manage" grant, so scoped
// grants work for callers whose role lacks create_channel (ADR 0047).
func (h *RESTHandler) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if h.policy == nil || h.policy.Current() == nil {
		if !h.requirePermission(w, identity, "create_channel") {
			return
		}
	}
	var req sharkfinv1.CreateChannelRequest
	members, err := decodeRequest(r.Body, &req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.GetName()) == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	// Proto's CreateChannelRequest has no display_name yet (wi_795a956b), so it
	// is read from the body's members until then.
	var displayName string
	if raw, ok := members["display_name"]; ok {
		if err := json.Unmarshal(raw, &displayName); err != nil {
			http.Error(w, `invalid JSON body: "display_name" has the wrong type`, http.StatusBadRequest)
			return
		}
	}
	res, err := executeChannelCreate(h.store, h.policy, h.teams, caller, identity, req.GetName(), req.GetPublic(), req.Public != nil, req.GetParent(), req.GetMembers(), req.GetTeam(), displayName)
	if err != nil {
		if re, ok := err.(*channelRenameError); ok {
			http.Error(w, re.message, re.status)
			return
		}
		log.Error("rest: create channel", "err", err)
		http.Error(w, "create channel failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

// --- GET /api/v1/channels/{channel} ---

// handleGetChannel returns one channel's metadata (never message content),
// resolved by UUID, name or rename alias. The caller's role must hold
// channel_list, or rename_channel so that rename tooling can look channels up.
// Beyond that, an active policy requires channel "read" or "manage"; without
// one, public channels, members and holders of rename_channel are allowed.
func (h *RESTHandler) handleGetChannel(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "channel_list", "rename_channel") {
		return
	}
	ref := strings.TrimPrefix(strings.TrimSpace(r.PathValue("channel")), "#")
	if ref == "" {
		http.Error(w, "channel is required", http.StatusBadRequest)
		return
	}
	ch, err := h.store.GetChannelByRef(ref)
	if err != nil {
		if errors.Is(err, domain.ErrChannelNotFound) {
			http.Error(w, "channel not found", http.StatusNotFound)
			return
		}
		log.Error("rest: get channel", "err", err)
		http.Error(w, "get channel failed", http.StatusInternalServerError)
		return
	}
	if ch.Type != "channel" {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	notify, err := h.store.GetChannelNotify(ch.ID, identity.ID)
	if err != nil {
		log.Error("rest: get channel membership", "err", err)
		http.Error(w, "get channel failed", http.StatusInternalServerError)
		return
	}
	allowed := false
	if h.policy != nil && h.policy.Current() != nil {
		allowed = checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") ||
			checkPolicyChannel(h.policy, caller, ch.UUID, ch.Name, "manage")
	} else {
		allowed = ch.Public || notify.Member
		if !allowed {
			ok, err := h.store.HasPermission(identity.Username, "rename_channel")
			if err != nil {
				log.Error("rest: get channel permission", "err", err)
				http.Error(w, "get channel failed", http.StatusInternalServerError)
				return
			}
			allowed = ok
		}
	}
	if !allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	starred, err := h.store.IsChannelStarred(ch.ID, identity.ID)
	if err != nil {
		log.Error("rest: get channel star", "err", err)
		http.Error(w, "get channel failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, newChannelResp(domain.ChannelWithMembership{
		Channel:        *ch,
		Member:         notify.Member,
		NotifyLevel:    notify.Level,
		NotifyCritical: notify.Critical,
		Starred:        starred,
	}, newTeamView(h.teams, h.policy, caller)))
}

// --- PATCH /api/v1/channels/{channel} ---

// handleUpdateChannel renames a channel ({"name": ...}), sets a top-level
// channel's display name ({"display_name": ...}, "" for none), changes its visibility
// ({"public": true|false}), groups it under a team ({"team": "<slug>"}, "" for
// none), sets whether new users join it ({"default": true|false}) or moves it
// under a parent ({"parent": "<channel>"}, "" for the top level), one change per
// request. The team never changes who has access.
func (h *RESTHandler) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var req struct {
		Name    *string `json:"name"`
		Public  *bool   `json:"public"`
		Default *bool   `json:"default"`
		Parent  *string `json:"parent"`

		DisplayName *string `json:"display_name"`
		sharkfinv1.SetChannelTeamRequest
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	changes := 0
	for _, set := range []bool{req.Name != nil, req.Public != nil, req.Team != nil, req.Default != nil, req.Parent != nil, req.DisplayName != nil} {
		if set {
			changes++
		}
	}
	if changes > 1 {
		http.Error(w, "change name, display_name, public, team, default and parent in separate requests", http.StatusBadRequest)
		return
	}
	var res any
	var err error
	switch {
	case req.Public != nil:
		res, err = executeChannelVisibility(h.store, h.hub, h.policy, caller, identity.Username, r.PathValue("channel"), req.Public)
	case req.Team != nil:
		res, err = executeChannelTeam(h.store, h.hub, h.policy, h.teams, caller, identity.Username, r.PathValue("channel"), req.Team)
	case req.Default != nil:
		res, err = executeChannelDefault(h.store, h.hub, h.policy, caller, identity.Username, r.PathValue("channel"), req.Default)
	case req.Parent != nil:
		res, err = executeChannelMove(h.store, h.hub, h.policy, caller, identity.Username, r.PathValue("channel"), req.Parent)
	case req.DisplayName != nil:
		res, err = executeChannelDisplayName(h.store, h.hub, h.policy, caller, identity.Username, r.PathValue("channel"), *req.DisplayName)
	default:
		name := ""
		if req.Name != nil {
			name = *req.Name
		}
		res, err = executeChannelRename(h.store, h.hub, h.policy, caller, identity.Username, r.PathValue("channel"), name)
	}
	if err != nil {
		if re, ok := err.(*channelRenameError); ok {
			http.Error(w, re.message, re.status)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *RESTHandler) handleSetChannelArchived(w http.ResponseWriter, r *http.Request, archived bool) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	res, err := executeChannelArchive(h.store, h.hub, h.policy, caller, identity.Username, r.PathValue("channel"), archived)
	if err != nil {
		if re, ok := err.(*channelRenameError); ok {
			http.Error(w, re.message, re.status)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- POST /api/v1/channels/{channel}/archive ---

func (h *RESTHandler) handleArchiveChannel(w http.ResponseWriter, r *http.Request) {
	h.handleSetChannelArchived(w, r, true)
}

// --- POST /api/v1/channels/{channel}/unarchive ---

func (h *RESTHandler) handleUnarchiveChannel(w http.ResponseWriter, r *http.Request) {
	h.handleSetChannelArchived(w, r, false)
}

// --- POST /api/v1/channels/{channel}/join ---

func (h *RESTHandler) handleJoinChannel(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "join_channel") {
		return
	}
	channelName := r.PathValue("channel")
	ch, err := h.store.GetChannelByRef(channelName)
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		http.Error(w, "forbidden by policy", http.StatusForbidden)
		return
	}
	isMember, err := h.store.IsChannelMember(ch.ID, identity.ID)
	if err != nil {
		log.Error("rest: check channel membership", "err", err)
		http.Error(w, "join channel failed", http.StatusInternalServerError)
		return
	}
	if isMember {
		w.WriteHeader(http.StatusOK)
		return
	}
	if err := selfJoinError(ch); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err := h.store.AddChannelMember(ch.ID, identity.ID); err != nil {
		log.Error("rest: join channel", "err", err)
		http.Error(w, "join channel failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// --- GET /api/v1/watches ---

func (h *RESTHandler) handleListWatches(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "channel_list") {
		return
	}
	watches, err := h.store.ListChannelWatches(identity.ID)
	if err != nil {
		log.Error("rest: list watches", "err", err)
		http.Error(w, "list watches failed", http.StatusInternalServerError)
		return
	}
	q := r.URL.Query()
	includeMuted := q.Get("all") == "true" || q.Get("all") == "1" || q.Get("include_muted") == "true"

	now := time.Now()
	out := make([]watchInfo, 0, len(watches))
	for _, cw := range watches {
		if !checkPolicyChannelAccess(h.policy, caller, cw.ChannelUUID, cw.Channel, cw.Public, "read") {
			continue
		}
		if !includeMuted && cw.NotifyLevel == domain.NotifyNone {
			continue
		}
		out = append(out, newWatchInfo(cw, now))
	}
	writeJSON(w, http.StatusOK, out)
}

// --- PUT /api/v1/channels/{channel}/notify ---

func (h *RESTHandler) handleSetChannelNotify(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "channel_list") {
		return
	}
	var req notifyChange
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid body: "+errNotifyLevel.Error()+"; notify_critical must be true or false", http.StatusBadRequest)
		return
	}
	if err := req.validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	channelName := r.PathValue("channel")
	ch, err := h.store.GetChannelByRef(channelName)
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		http.Error(w, "forbidden by policy", http.StatusForbidden)
		return
	}
	if ch.Type == "dm" || !ch.Public {
		isMember, err := h.store.IsChannelMember(ch.ID, identity.ID)
		if err != nil {
			log.Error("rest: check channel membership", "err", err)
			http.Error(w, "set notify level failed", http.StatusInternalServerError)
			return
		}
		if !isMember {
			http.Error(w, "forbidden: not a member of private channel", http.StatusForbidden)
			return
		}
	}

	deadline, err := req.deadline(req.Level, time.Now())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res, err := req.apply(h.store, ch, identity.ID, deadline)
	if errors.Is(err, errCriticalMember) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		log.Error("rest: set notify level", "err", err)
		http.Error(w, "set notify level failed", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, res)
}

// --- POST /api/v1/channels/{channel}/messages ---

// maxIdempotencyKeyBytes caps idempotency_key on message sends.
const maxIdempotencyKeyBytes = 255

// validateIdempotencyKey checks a send's optional idempotency key.
func validateIdempotencyKey(k *string) error {
	if k != nil && (*k == "" || len(*k) > maxIdempotencyKeyBytes || strings.ContainsRune(*k, 0)) {
		return fmt.Errorf("idempotency_key must be 1 to %d bytes without NUL", maxIdempotencyKeyBytes)
	}
	return nil
}

func (h *RESTHandler) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "send_message") {
		return
	}
	channelName := r.PathValue("channel")
	ch, err := h.store.GetChannelByRef(channelName)
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "write") {
		http.Error(w, "forbidden by policy", http.StatusForbidden)
		return
	}
	// DMs always require membership. Private channels do too unless a policy is
	// active, in which case its rules (checked above) decide.
	if ch.Type == "dm" || (!ch.Public && (h.policy == nil || h.policy.Current() == nil)) {
		isMember, err := h.store.IsChannelMember(ch.ID, identity.ID)
		if err != nil {
			log.Error("rest: check membership", "err", err)
			http.Error(w, "send message failed", http.StatusInternalServerError)
			return
		}
		if !isMember {
			http.Error(w, "you are not a participant of this channel", http.StatusForbidden)
			return
		}
	}
	if ch.IsArchived() {
		http.Error(w, domain.ErrChannelArchived.Error(), http.StatusConflict)
		return
	}

	var req sharkfinv1.SendMessageRequest
	members, err := decodeRequest(r.Body, &req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.GetBody() == "" && len(req.GetAttachmentIds()) == 0 {
		http.Error(w, "body is required", http.StatusBadRequest)
		return
	}
	if err := validateAttachmentIDs(req.GetAttachmentIds()); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(req.GetAttachmentIds()) > 0 && h.media == nil {
		http.Error(w, "media uploads are disabled", http.StatusServiceUnavailable)
		return
	}

	if err := validateIdempotencyKey(req.IdempotencyKey); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// mentions, when present, replaces parsing mentions from the body. A null
	// is refused, so that it doesn't silently turn the parsing back on.
	_, explicitMentions := members["mentions"]
	var mentionNames []string
	if explicitMentions {
		list, ok := stringList(req.GetMentions())
		if !ok {
			http.Error(w, "mentions must be an array of strings", http.StatusBadRequest)
			return
		}
		if mentionNames, err = normalizeMentionList(list); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	var metadataStr *string
	if req.GetMetadata() != nil {
		b, _ := json.Marshal(req.GetMetadata().AsMap())
		s := string(b)
		metadataStr = &s
	}
	if metadataStr, err = domain.StampSenderMetadata(metadataStr, identity.Metadata); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if metadataStr, err = applyAgentCard(h.store, metadataStr, members["a2ui"], req.GetBody(), req.GetAttachmentIds()); err != nil {
		writeCardError(w, err)
		return
	}
	view := h.directoryViewFor(w, caller, identity)
	if view == nil {
		return
	}
	if metadataStr, err = applyCardFor(h.store, view, metadataStr, req.GetFor()); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if metadataStr, err = domain.ApplyReplyToForSender(h.store, metadataStr, req.GetReplyTo(), identity, ch, func(e error) { log.Error("reply_to handle lookup", "err", e) }); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if metadataStr, err = h.handles().limitReplyTo(view, metadataStr); err != nil {
		log.Error("rest: limit reply_to", "err", err)
		http.Error(w, "send message failed", http.StatusInternalServerError)
		return
	}
	metadataStr = stampCardReaders(metadataStr, identity)

	sentAt := time.Now()
	var mentionIDs, mentionUsernames, unresolved []string
	if explicitMentions {
		mentionIDs, mentionUsernames, unresolved, err = h.handles().resolveMentionList(view, mentionNames)
		if err != nil {
			log.Error("rest: resolve mentions", "err", err)
			http.Error(w, "send message failed", http.StatusInternalServerError)
			return
		}
	} else {
		mentionIDs, mentionUsernames = resolveMentionsFor(h.store, view, ch.ID, identity.ID, req.GetBody())
		mentionNames = mentionCandidates(req.GetBody())
	}
	notes := mentionNotes{
		unresolved: unresolved,
		unreadable: h.handles().unreadableMentions(view, identity, ch, mentionNames),
	}
	sent, err := h.store.SendMessageOnce(domain.NewMessage{
		ChannelID:          ch.ID,
		IdentityID:         identity.ID,
		Body:               req.GetBody(),
		ThreadID:           req.ThreadId,
		MentionIdentityIDs: mentionIDs,
		MentionsExplicit:   explicitMentions,
		Metadata:           metadataStr,
		AttachmentIDs:      req.GetAttachmentIds(),
		IdempotencyKey:     req.IdempotencyKey,
		Card:               newCardFor(h.store, metadataStr, identity),
	})
	if err != nil {
		if errors.Is(err, domain.ErrIdempotencyKeyConflict) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if errors.Is(err, domain.ErrAttachmentUnavailable) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		log.Error("rest: send message", "err", err)
		http.Error(w, "send message failed", http.StatusInternalServerError)
		return
	}
	msgID, msgSeq := sent.ID, sent.Seq
	if req.IdempotencyKey != nil {
		// Answer from the stored row so the first response and every repeat
		// agree, including on sent_at.
		stored, err := h.store.GetMessageByID(msgID)
		if err != nil {
			log.Error("rest: load sent message", "err", err)
			if sent.Duplicate {
				http.Error(w, "send message failed", http.StatusInternalServerError)
				return
			}
		} else {
			sentAt = stored.CreatedAt
		}
		if sent.Duplicate {
			h.writeSentMessage(w, r, http.StatusOK, ch, stored, notes)
			return
		}
	}
	attachments := orderedAttachments(h.store, req.GetAttachmentIds())

	if h.hub != nil {
		msg := domain.Message{
			ID:          msgID,
			Seq:         msgSeq,
			ChannelID:   ch.ID,
			IdentityID:  identity.ID,
			Body:        req.GetBody(),
			CreatedAt:   sentAt,
			From:        identity.Username,
			FromType:    identity.Type,
			Metadata:    metadataStr,
			Attachments: attachments,

			MentionsExplicit: explicitMentions,
			FromSubject:      caller.ID,
			FromGroups:       caller.Groups,
		}
		h.hub.recordMessage(transportREST)
		h.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, msg, mentionUsernames, req.ThreadId, h.store, mentionIDs)
		h.handles().WarnUnattended(ch, view, identity.Username, mentionNames)
	} else if h.bus != nil {
		h.bus.Publish(domain.Event{
			Type: domain.EventMessageNew,
			Payload: domain.MessageEvent{
				ChannelUUID:        ch.UUID,
				ChannelName:        ch.Name,
				ChannelType:        ch.Type,
				ChannelPublic:      ch.Public,
				From:               identity.Username,
				FromType:           identity.Type,
				Body:               req.GetBody(),
				MessageID:          msgID,
				MessageSeq:         msgSeq,
				SentAt:             sentAt,
				Mentions:           mentionUsernames,
				MentionIdentityIDs: mentionIDs,
				MentionsExplicit:   explicitMentions,
				FromSubject:        caller.ID,
				FromGroups:         caller.Groups,
				ThreadID:           req.ThreadId,
				Metadata:           metadataStr,
				Attachments:        attachments,
			},
		})
	}

	h.writeSentMessage(w, r, http.StatusCreated, ch, &domain.Message{
		ID:          msgID,
		Seq:         msgSeq,
		Body:        req.GetBody(),
		Metadata:    metadataStr,
		Attachments: attachments,
		CreatedAt:   sentAt,
	}, notes)
}

// mentionNotes tells the sender which mentions reached nobody.
type mentionNotes struct {
	unresolved []string // match nobody (explicit lists only)
	unreadable []string // can't read the channel
}

// writeSentMessage writes the send-message response for m.
func (h *RESTHandler) writeSentMessage(w http.ResponseWriter, r *http.Request, status int, ch *domain.Channel, m *domain.Message, notes mentionNotes) {
	var metadata json.RawMessage
	if m.Metadata != nil {
		metadata = json.RawMessage(*m.Metadata)
	}
	resp := map[string]any{
		"id":       m.ID,
		"seq":      m.Seq,
		"channel":  ch.Name,
		"body":     m.Body,
		"metadata": metadata,
		"sent_at":  m.CreatedAt.UTC().Format(time.RFC3339),
	}
	if len(m.Attachments) > 0 {
		resp["attachments"] = h.media.attachmentViews(r.Context(), m.Attachments)
	}
	if len(notes.unresolved) > 0 {
		resp["unresolved_mentions"] = notes.unresolved
	}
	if len(notes.unreadable) > 0 {
		resp["unreadable_mentions"] = notes.unreadable
	}
	writeJSON(w, status, resp)
}

// --- GET /api/v1/channels/{channel}/messages ---

// restMessage is the REST wire shape of a message. Seq is the per-channel
// sequential number; ID is the global id (read cursors, watch --since).
type restMessage struct {
	ID              int64                       `json:"id"`
	Seq             int64                       `json:"seq"`
	Channel         string                      `json:"channel,omitempty"`
	ChannelType     string                      `json:"channel_type,omitempty"`
	From            string                      `json:"from"`
	FromType        string                      `json:"from_type"`
	Body            string                      `json:"body"`
	Metadata        *string                     `json:"metadata,omitempty"`
	ThreadID        *int64                      `json:"thread_id,omitempty"`
	Reactions       []domain.ReactionGroup      `json:"reactions,omitempty"`
	PromptResponses []domain.PromptResponse     `json:"prompt_responses,omitempty"`
	ChecklistState  []domain.ChecklistItemState `json:"checklist_state,omitempty"`
	Attachments     []attachmentView            `json:"attachments,omitempty"`
	SentAt          string                      `json:"sent_at"`
}

func (h *RESTHandler) toRESTMessage(ctx context.Context, ch *domain.Channel, m domain.Message) restMessage {
	ft := m.FromType
	if ft == "" {
		ft = "user"
	}
	return restMessage{
		ID:              m.ID,
		Seq:             m.Seq,
		Channel:         ch.Name,
		ChannelType:     ch.Type,
		From:            m.From,
		FromType:        ft,
		Body:            m.Body,
		Metadata:        m.Metadata,
		ThreadID:        m.ThreadID,
		Reactions:       m.Reactions,
		PromptResponses: m.PromptResponses,
		ChecklistState:  m.ChecklistState,
		Attachments:     h.media.attachmentViews(ctx, m.Attachments),
		SentAt:          m.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
}

// readableChannel resolves {channel} and applies the message read checks
// (the history permission, policy, then membership for DMs and policy-less private channels). It
// writes the error response and returns nil when access is denied.
func (h *RESTHandler) readableChannel(w http.ResponseWriter, r *http.Request) *domain.Channel {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return nil
	}
	if !h.requirePermission(w, identity, "history") {
		return nil
	}
	ch, err := h.store.GetChannelByRef(r.PathValue("channel"))
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return nil
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		http.Error(w, "forbidden by policy", http.StatusForbidden)
		return nil
	}
	// DMs always require membership. Private channels do too unless a policy is
	// active, in which case its rules (checked above) decide.
	if ch.Type == "dm" || (!ch.Public && (h.policy == nil || h.policy.Current() == nil)) {
		isMember, err := h.store.IsChannelMember(ch.ID, identity.ID)
		if err != nil {
			log.Error("rest: check membership", "err", err)
			http.Error(w, "list messages failed", http.StatusInternalServerError)
			return nil
		}
		if !isMember {
			http.Error(w, "you are not a participant of this channel", http.StatusForbidden)
			return nil
		}
	}
	return ch
}

func parseInt64Param(q url.Values, key string) (*int64, error) {
	v := q.Get(key)
	if v == "" {
		return nil, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid %s", key)
	}
	return &n, nil
}

func (h *RESTHandler) handleListMessages(w http.ResponseWriter, r *http.Request) {
	ch := h.readableChannel(w, r)
	if ch == nil {
		return
	}

	q := r.URL.Query()
	var before, after *int64
	var limit int = 50
	if v := q.Get("before"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			before = &n
		}
	}
	if v := q.Get("after"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			after = &n
		}
	}
	beforeSeq, err := parseInt64Param(q, "before_seq")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	afterSeq, err := parseInt64Param(q, "after_seq")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	bySeq := beforeSeq != nil || afterSeq != nil
	if bySeq && (before != nil || after != nil) {
		http.Error(w, "before_seq/after_seq cannot be combined with before/after", http.StatusBadRequest)
		return
	}
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	var msgs []domain.Message
	if bySeq {
		msgs, err = h.store.GetMessagesBySeq(ch.ID, beforeSeq, afterSeq, limit, nil)
	} else {
		msgs, err = h.store.GetMessages(ch.ID, before, after, limit, nil)
	}
	if err != nil {
		log.Error("rest: list messages", "err", err)
		http.Error(w, "list messages failed", http.StatusInternalServerError)
		return
	}

	out := make([]restMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, h.toRESTMessage(r.Context(), ch, m))
	}
	writeJSON(w, http.StatusOK, out)
}

// --- GET /api/v1/channels/{channel}/messages/{seq} ---

func (h *RESTHandler) handleGetMessageBySeq(w http.ResponseWriter, r *http.Request) {
	seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	if err != nil || seq <= 0 {
		http.Error(w, "invalid seq", http.StatusBadRequest)
		return
	}
	ch := h.readableChannel(w, r)
	if ch == nil {
		return
	}
	m, err := h.store.GetMessageBySeq(ch.ID, seq)
	if errors.Is(err, domain.ErrMessageNotFound) {
		http.Error(w, "message not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Error("rest: get message by seq", "err", err)
		http.Error(w, "get message failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, h.toRESTMessage(r.Context(), ch, *m))
}

// --- GET /api/v1/channels/{channel}/read-cursors ---

func (h *RESTHandler) handleGetReadCursors(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "history") {
		return
	}
	ch, err := h.store.GetChannelByRef(r.PathValue("channel"))
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		http.Error(w, "forbidden by policy", http.StatusForbidden)
		return
	}
	isMember, err := h.store.IsChannelMember(ch.ID, identity.ID)
	if err != nil {
		log.Error("rest: check membership", "err", err)
		http.Error(w, "get read cursors failed", http.StatusInternalServerError)
		return
	}
	if !isMember && !ch.Public {
		http.Error(w, "you are not a participant of this channel", http.StatusForbidden)
		return
	}
	resp, err := buildChannelReadCursors(h.store, ch)
	if err != nil {
		log.Error("rest: get read cursors", "err", err)
		http.Error(w, "get read cursors failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- POST /api/v1/channels/{channel}/read ---

func (h *RESTHandler) handleMarkRead(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	ok, err := h.store.HasPermission(identity.Username, "mark_read")
	if err != nil || !ok {
		http.Error(w, "permission denied: mark_read", http.StatusForbidden)
		return
	}
	ch, err := h.store.GetChannelByRef(r.PathValue("channel"))
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
		http.Error(w, "forbidden by policy", http.StatusForbidden)
		return
	}
	if !ch.Public {
		isMember, err := h.store.IsChannelMember(ch.ID, identity.ID)
		if err != nil {
			log.Error("rest: check membership", "err", err)
			http.Error(w, "mark read failed", http.StatusInternalServerError)
			return
		}
		if !isMember {
			http.Error(w, "you are not a participant of this channel", http.StatusForbidden)
			return
		}
	}

	var req struct {
		MessageID *int64 `json:"message_id"`
	}
	if r.Body != nil {
		var bodyBytes []byte
		bodyBytes, err = io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if len(bytes.TrimSpace(bodyBytes)) > 0 {
			if err := json.Unmarshal(bodyBytes, &req); err != nil {
				http.Error(w, "invalid request body", http.StatusBadRequest)
				return
			}
		}
	}

	if err := markReadAndBroadcast(h.store, h.hub, ch, identity.ID, identity.Username, identity.Type, req.MessageID); err != nil {
		log.Error("rest: mark read", "err", err)
		http.Error(w, "mark read failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// webhookResp is a webhook in REST responses and update_webhook results.
type webhookResp struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Active bool   `json:"active"`
	Format string `json:"format"`
}

func webhookView(h domain.IdentityWebhook) webhookResp {
	return webhookResp{ID: h.ID, URL: h.URL, Active: h.Active, Format: h.Format}
}

const webhookFormatError = `format must be "legacy" or "proto"`

// parseWebhookFormat reads a request's format, which may be any JSON value.
func parseWebhookFormat(v any) (string, bool) {
	s, _ := v.(string)
	return s, domain.ValidWebhookFormat(s)
}

// --- POST /api/v1/webhooks ---

func (h *RESTHandler) handleRegisterWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !mayUseWebhooks(h.policy, caller) {
		http.Error(w, webhookForbiddenError, http.StatusForbidden)
		return
	}
	var req sharkfinv1.RegisterWebhookRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.GetUrl() == "" {
		http.Error(w, "url is required", http.StatusBadRequest)
		return
	}
	// No format: the store's default.
	if req.Format != nil && !domain.ValidWebhookFormat(req.GetFormat()) {
		http.Error(w, webhookFormatError, http.StatusBadRequest)
		return
	}
	hook, err := h.store.RegisterWebhook(identity.ID, req.GetUrl(), req.GetFormat())
	if err != nil {
		log.Error("rest: register webhook", "err", err)
		http.Error(w, "register webhook failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, webhookView(*hook))
}

// --- GET /api/v1/webhooks ---

func (h *RESTHandler) handleListWebhooks(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	hooks, err := h.store.GetActiveWebhooksForIdentity(identity.ID)
	if err != nil {
		log.Error("rest: list webhooks", "err", err)
		http.Error(w, "list webhooks failed", http.StatusInternalServerError)
		return
	}
	out := make([]webhookResp, 0, len(hooks))
	for _, h := range hooks {
		out = append(out, webhookView(h))
	}
	writeJSON(w, http.StatusOK, out)
}

// --- PATCH /api/v1/webhooks/{id} ---

func (h *RESTHandler) handleUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !mayUseWebhooks(h.policy, caller) {
		http.Error(w, webhookForbiddenError, http.StatusForbidden)
		return
	}
	var req struct {
		Format any `json:"format"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body: "+webhookFormatError, http.StatusBadRequest)
		return
	}
	format, ok := parseWebhookFormat(req.Format)
	if !ok {
		http.Error(w, webhookFormatError, http.StatusBadRequest)
		return
	}
	hook, err := h.store.SetWebhookFormat(identity.ID, r.PathValue("id"), format)
	if errors.Is(err, domain.ErrWebhookNotFound) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		log.Error("rest: update webhook", "err", err)
		http.Error(w, "update webhook failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, webhookView(*hook))
}

// --- DELETE /api/v1/webhooks/{id} ---

func (h *RESTHandler) handleDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	webhookID := r.PathValue("id")
	if webhookID == "" {
		http.Error(w, "id is required", http.StatusBadRequest)
		return
	}
	if err := h.store.UnregisterWebhook(identity.ID, webhookID); err != nil {
		log.Error("rest: delete webhook", "err", err)
		http.Error(w, "delete webhook failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- GET /api/v1/admin/settings ---

func (h *RESTHandler) handleAdminGetSettings(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	ok, err := h.store.HasPermission(identity.Username, "manage_roles")
	if err != nil || !ok {
		http.Error(w, "permission denied: manage_roles", http.StatusForbidden)
		return
	}
	settings, err := ServerSettings(h.store)
	if err != nil {
		log.Error("rest: list settings", "err", err)
		http.Error(w, "list settings failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

// --- PUT /api/v1/admin/settings ---

func (h *RESTHandler) handleAdminSetSetting(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	ok, err := h.store.HasPermission(identity.Username, "manage_roles")
	if err != nil || !ok {
		http.Error(w, "permission denied: manage_roles", http.StatusForbidden)
		return
	}
	var req struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	req.Key = strings.TrimSpace(req.Key)
	if req.Key == "" {
		http.Error(w, "key is required", http.StatusBadRequest)
		return
	}
	req.Value, err = executeSetSetting(h.store, h.hub, h.policy, caller, identity.Username, req.Key, req.Value)
	if errors.Is(err, errSettingStore) {
		log.Error("rest: set setting", "key", req.Key, "err", err)
		http.Error(w, "set setting failed", http.StatusInternalServerError)
		return
	}
	if err != nil {
		status := http.StatusBadRequest
		if e := (*channelRenameError)(nil); errors.As(err, &e) {
			status = e.status
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key":   req.Key,
		"value": req.Value,
	})
}

func (h *RESTHandler) requireManageRoles(w http.ResponseWriter, r *http.Request) *domain.Identity {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return nil
	}
	ok, err := h.store.HasPermission(identity.Username, "manage_roles")
	if err != nil || !ok {
		http.Error(w, "permission denied: manage_roles", http.StatusForbidden)
		return nil
	}
	return identity
}

// --- GET /api/v1/admin/roles ---

func (h *RESTHandler) handleAdminListRoles(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r) == nil {
		return
	}
	roles, err := h.store.ListRoles()
	if err != nil {
		log.Error("rest: list roles", "err", err)
		http.Error(w, "list roles failed", http.StatusInternalServerError)
		return
	}
	type roleResp struct {
		Name        string   `json:"name"`
		BuiltIn     bool     `json:"built_in"`
		Permissions []string `json:"permissions"`
	}
	out := make([]roleResp, 0, len(roles))
	for _, rl := range roles {
		perms, err := h.store.GetRolePermissions(rl.Name)
		if err != nil {
			log.Error("rest: role permissions", "role", rl.Name, "err", err)
			http.Error(w, "list roles failed", http.StatusInternalServerError)
			return
		}
		out = append(out, roleResp{Name: rl.Name, BuiltIn: rl.BuiltIn, Permissions: perms})
	}
	writeJSON(w, http.StatusOK, map[string]any{"roles": out})
}

// --- PUT /api/v1/admin/identities/{username}/role ---

func (h *RESTHandler) handleAdminSetUserRole(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	actor := h.requireManageRoles(w, r)
	if actor == nil {
		return
	}
	targetUsername := strings.TrimSpace(r.PathValue("username"))
	var req struct {
		Role string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	req.Role = strings.TrimSpace(req.Role)
	if status, err := validateRoleAssignment(h.store, h.bootstrap, actor.Role, targetUsername, req.Role); err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	if err := h.store.SetUserRole(targetUsername, req.Role); err != nil {
		log.Error("rest: set user role", "user", targetUsername, "role", req.Role, "err", err)
		http.Error(w, "set user role failed", http.StatusInternalServerError)
		return
	}
	broadcastRoleCapabilities(h.store, h.hub, req.Role)
	writeJSON(w, http.StatusOK, map[string]any{
		"username": targetUsername,
		"role":     req.Role,
	})
}

// --- PUT /api/v1/admin/identities/{username}/type ---

func (h *RESTHandler) handleAdminSetUserType(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	actor := h.requireManageRoles(w, r)
	if actor == nil {
		return
	}
	targetUsername := strings.TrimSpace(r.PathValue("username"))
	target, err := h.store.GetIdentityByUsername(targetUsername)
	if err != nil {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	if status, err := validateTargetIdentityMutation(actor.Role, target); err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	var req struct {
		Type string `json:"type"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	req.Type = strings.TrimSpace(req.Type)
	if err := domain.ValidateIdentityType(req.Type); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := h.store.SetUserType(targetUsername, req.Type); err != nil {
		log.Error("rest: set user type", "user", targetUsername, "type", req.Type, "err", err)
		http.Error(w, "set user type failed", http.StatusInternalServerError)
		return
	}
	if h.hub != nil && req.Type != target.Type {
		target.Type = req.Type
		h.hub.BroadcastIdentityType(presenceEntryFor(h.hub, h.presence, *target))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"username": targetUsername,
		"type":     req.Type,
	})
}

// --- DELETE /api/v1/admin/identities/{username}/sessions ---

func (h *RESTHandler) handleAdminRevokeUserSessions(w http.ResponseWriter, r *http.Request) {
	actor := h.requireManageRoles(w, r)
	if actor == nil {
		return
	}
	targetUsername := strings.TrimSpace(r.PathValue("username"))
	target, err := h.store.GetIdentityByUsername(targetUsername)
	if err != nil {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	if status, err := validateTargetIdentityMutation(actor.Role, target); err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	if err := h.store.RevokeSessionsForIdentity(target.ID); err != nil {
		log.Error("rest: revoke user sessions", "user", targetUsername, "err", err)
		http.Error(w, "revoke sessions failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- GET /api/v1/admin/identities ---

func (h *RESTHandler) handleAdminListIdentities(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r) == nil {
		return
	}
	identities, err := h.store.ListIdentities()
	if err != nil {
		log.Error("rest: list identities", "err", err)
		http.Error(w, "list identities failed", http.StatusInternalServerError)
		return
	}
	type identityResp struct {
		ID            string `json:"id"`
		Username      string `json:"username"`
		DisplayName   string `json:"display_name,omitempty"`
		Type          string `json:"type"`
		Role          string `json:"role"`
		Deactivated   bool   `json:"deactivated"`
		DeactivatedAt string `json:"deactivated_at,omitempty"`
	}
	out := make([]identityResp, 0, len(identities))
	for _, ident := range identities {
		item := identityResp{
			ID:          ident.ID,
			Username:    ident.Username,
			DisplayName: ident.DisplayName,
			Type:        ident.Type,
			Role:        ident.Role,
			Deactivated: ident.IsDeactivated(),
		}
		if ident.DeactivatedAt != nil {
			item.DeactivatedAt = ident.DeactivatedAt.UTC().Format(time.RFC3339)
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"identities": out})
}

func (h *RESTHandler) handleAdminSetIdentityDeactivated(w http.ResponseWriter, r *http.Request, deactivate bool) {
	actor := h.requireManageRoles(w, r)
	if actor == nil {
		return
	}
	targetUsername := strings.TrimSpace(r.PathValue("username"))
	target, err := h.store.GetIdentityByUsername(targetUsername)
	if err != nil {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	if status, err := validateIdentityDeactivation(h.store, h.bootstrap, actor.Role, target, deactivate); err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	updated, err := h.store.SetIdentityDeactivated(targetUsername, deactivate)
	if err != nil {
		log.Error("rest: set identity deactivated", "user", targetUsername, "deactivated", deactivate, "err", err)
		http.Error(w, "update identity state failed", http.StatusInternalServerError)
		return
	}
	if deactivate && h.hub != nil {
		h.hub.BroadcastPresence(targetUsername, false, "")
	}
	resp := map[string]any{
		"username":    updated.Username,
		"deactivated": updated.IsDeactivated(),
	}
	if updated.DeactivatedAt != nil {
		resp["deactivated_at"] = updated.DeactivatedAt.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- POST /api/v1/admin/identities/{username}/deactivate ---

func (h *RESTHandler) handleAdminDeactivateIdentity(w http.ResponseWriter, r *http.Request) {
	h.handleAdminSetIdentityDeactivated(w, r, true)
}

// --- POST /api/v1/admin/identities/{username}/reactivate ---

func (h *RESTHandler) handleAdminReactivateIdentity(w http.ResponseWriter, r *http.Request) {
	h.handleAdminSetIdentityDeactivated(w, r, false)
}

// parseReactionMessageID resolves the target message of a reaction route:
// /api/v1/messages/{id}/... (global id) or
// /api/v1/channels/{channel}/messages/{seq}/... (per-channel seq).
func (h *RESTHandler) parseReactionMessageID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if channel := r.PathValue("channel"); channel != "" {
		seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
		if err != nil || seq <= 0 {
			http.Error(w, "invalid seq", http.StatusBadRequest)
			return 0, false
		}
		msgID, status, err := resolveMessageRef(h.store, 0, channel, seq)
		if err != nil {
			if status >= 500 {
				log.Error("rest: resolve message seq", "channel", channel, "seq", seq, "err", err)
			}
			http.Error(w, err.Error(), status)
			return 0, false
		}
		return msgID, true
	}
	msgID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || msgID <= 0 {
		http.Error(w, "invalid message id", http.StatusBadRequest)
		return 0, false
	}
	return msgID, true
}

func (h *RESTHandler) handleListReactions(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "history") {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	res, status, err := executeReactionList(h.store, h.policy, caller, identity, msgID)
	if err != nil {
		if status >= 500 {
			log.Error("rest: list reactions", "message_id", msgID, "err", err)
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *RESTHandler) handlePostReaction(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "send_message") {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	var req sharkfinv1.AddReactionRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	mode := "add"
	if req.GetToggle() {
		mode = "toggle"
	}
	res, status, err := executeReactionMutation(h.store, h.hub, h.bus, h.policy, caller, identity, msgID, req.GetEmoji(), mode)
	if err != nil {
		if status >= 500 {
			log.Error("rest: react", "message_id", msgID, "err", err)
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *RESTHandler) handleAddReaction(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "send_message") {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	res, status, err := executeReactionMutation(h.store, h.hub, h.bus, h.policy, caller, identity, msgID, r.PathValue("emoji"), "add")
	if err != nil {
		if status >= 500 {
			log.Error("rest: add reaction", "message_id", msgID, "err", err)
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *RESTHandler) handleRemoveReaction(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "send_message") {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	res, status, err := executeReactionMutation(h.store, h.hub, h.bus, h.policy, caller, identity, msgID, r.PathValue("emoji"), "remove")
	if err != nil {
		if status >= 500 {
			log.Error("rest: remove reaction", "message_id", msgID, "err", err)
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *RESTHandler) prompts() *promptService {
	return &promptService{store: h.store, hub: h.hub, bus: h.bus, policy: h.policy, mediaEnabled: h.media != nil}
}

// --- POST /api/v1/channels/{channel}/ask ---

func (h *RESTHandler) handleAsk(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var req sharkfinv1.AskQuestionRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res, status, err := h.prompts().Ask(caller, identity, askRequestFromProto(r.PathValue("channel"), &req))
	if err != nil {
		if status >= 500 {
			log.Error("rest: ask", "err", err)
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

// --- POST /api/v1/messages/{id}/a2ui-resolve (or channels/{channel}/messages/{seq}/a2ui-resolve) ---

func (h *RESTHandler) handleResolvePrompt(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	var req sharkfinv1.ResolveQuestionRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res, status, err := h.prompts().Resolve(caller, identity, resolveRequestFromProto(msgID, &req))
	if err != nil {
		if status >= 500 {
			log.Error("rest: resolve prompt", "message_id", msgID, "err", err)
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- POST /api/v1/messages/{id}/a2ui-respond (or channels/{channel}/messages/{seq}/a2ui-respond) ---

func (h *RESTHandler) handleAnswer(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	var req answerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	req.MessageID, req.Channel, req.Seq = msgID, "", 0
	res, status, err := h.prompts().Answer(caller, identity, req)
	if err != nil {
		if status >= 500 {
			log.Error("rest: answer", "message_id", msgID, "err", err)
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- POST /api/v1/messages/{id}/a2ui-checklist (or channels/{channel}/messages/{seq}/a2ui-checklist) ---

func (h *RESTHandler) handleChecklistToggle(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	var req checklistToggleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	req.MessageID, req.Channel, req.Seq = msgID, "", 0
	res, status, err := h.prompts().ToggleChecklist(caller, identity, req)
	if err != nil {
		if status >= 500 {
			log.Error("rest: checklist toggle", "message_id", msgID, "err", err)
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
