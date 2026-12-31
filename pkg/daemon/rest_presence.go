// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// userListEntry is the user_list (WS and MCP) shape.
type userListEntry struct {
	*sharkfinv1.ChatUser
	// metadata is the user's self-published metadata object as they sent it.
	metadata json.RawMessage
}

func (u userListEntry) MarshalJSON() ([]byte, error) {
	c := clientJSON{msg: u.ChatUser}
	if len(u.metadata) > 0 {
		c.raw = map[string]any{"metadata": u.metadata}
	}
	return json.Marshal(c)
}

// presenceEntryFor builds the presence entry for one identity as it really is,
// also when the user appears offline: use profiles.presence for answers.
func presenceEntryFor(hub *Hub, presence listenChecker, ident domain.Identity) *sharkfinv1.UserPresence {
	e := &sharkfinv1.UserPresence{Username: ident.Username, Type: ident.Type, Connections: &sharkfinv1.PresenceConnections{}}
	if hub == nil {
		e.Online = presenceIsOnline(presence, ident.Username)
		e.Connections.Presence = e.Online
		return e
	}
	snap := hub.PresenceSnapshot(ident.Username, presenceIsOnline(presence, ident.Username))
	e.Online = snap.Online
	e.State = snap.State
	e.WorkItem = snap.WorkItem
	if snap.LastSeen != nil {
		e.LastSeen = timestamppb.New(*snap.LastSeen)
	}
	e.Connections = &sharkfinv1.PresenceConnections{
		Ws: int32(snap.Connections.WS), Watch: int32(snap.Connections.Watch), Presence: snap.Connections.Presence,
	}
	return e
}

// buildUserList renders user_list for active identities with unified online
// status across /presence, /ws, and notification watchers.
func buildUserList(hub *Hub, presence listenChecker, profiles *profiles, identities []domain.Identity) []userListEntry {
	list := []userListEntry{}
	for _, ident := range identities {
		if ident.IsDeactivated() {
			continue
		}
		e := profiles.presence(hub, presence, ident)
		u := userListEntry{ChatUser: &sharkfinv1.ChatUser{
			Username:    e.Username,
			Online:      e.Online,
			Type:        e.Type,
			State:       e.State,
			WorkItem:    e.WorkItem,
			LastSeen:    e.LastSeen,
			AvatarRef:   e.AvatarRef,
			Status:      e.Status,
			DisplayName: ident.DisplayName,
		}}
		if ident.Metadata != nil {
			u.metadata = json.RawMessage(*ident.Metadata)
		}
		list = append(list, u)
	}
	return list
}

// requireUserList authenticates the caller and checks the user_list
// permission. It returns what the caller may see, or writes the error response
// and returns nil.
func (h *RESTHandler) requireUserList(w http.ResponseWriter, r *http.Request) *directoryView {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return nil
	}
	ok, err := authorizer{h.store, h.policy}.Has(identity.Username, policy.CapPresenceRead)
	if err != nil || !ok {
		http.Error(w, "permission denied: user_list", http.StatusForbidden)
		return nil
	}
	return h.directoryViewFor(w, caller, identity)
}

// --- GET /api/v1/presence[?online=true|false][&type=agent|user|service] ---

func (h *RESTHandler) handleListPresence(w http.ResponseWriter, r *http.Request) {
	view := h.requireUserList(w, r)
	if view == nil {
		return
	}
	q := r.URL.Query()
	var onlineFilter *bool
	switch v := q.Get("online"); v {
	case "":
	case "true", "1":
		t := true
		onlineFilter = &t
	case "false", "0":
		f := false
		onlineFilter = &f
	default:
		http.Error(w, "online must be true or false", http.StatusBadRequest)
		return
	}
	typeFilter := q.Get("type")
	switch typeFilter {
	case "", "agent", "user", "service":
	default:
		http.Error(w, "type must be agent, user, or service", http.StatusBadRequest)
		return
	}

	identities, err := h.store.ListIdentities()
	if err != nil {
		http.Error(w, "list identities failed", http.StatusInternalServerError)
		return
	}
	profiles, err := loadProfiles(h.store, h.policy, view.caller.Username, time.Now())
	if err != nil {
		log.Error("rest: list profiles", "err", err)
		http.Error(w, "list profiles failed", http.StatusInternalServerError)
		return
	}
	var users []*sharkfinv1.UserPresence
	for _, ident := range view.identities(identities) {
		if ident.IsDeactivated() {
			continue
		}
		if typeFilter != "" && ident.Type != typeFilter {
			continue
		}
		e := profiles.presence(h.hub, h.presence, ident)
		if onlineFilter != nil && e.Online != *onlineFilter {
			continue
		}
		users = append(users, e)
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Username < users[j].Username })
	writeJSON(w, http.StatusOK, &sharkfinv1.ListUserPresenceResponse{Users: users})
}

// --- GET /api/v1/presence/{target} ---
//
// target is an exact username or, failing that, an exclusive handle slug
// (optional leading @) resolved to its current holder.

func (h *RESTHandler) handleGetPresence(w http.ResponseWriter, r *http.Request) {
	view := h.requireUserList(w, r)
	if view == nil {
		return
	}
	target := strings.TrimSpace(r.PathValue("target"))
	if ident, err := h.store.GetIdentityByUsername(target); err == nil && ident != nil && !ident.IsDeactivated() && view.sees(*ident) {
		h.writePresence(w, view, *ident, "")
		return
	}
	slug := strings.TrimPrefix(target, "@")
	if slug != target {
		if ident, err := h.store.GetIdentityByUsername(slug); err == nil && ident != nil && !ident.IsDeactivated() && view.sees(*ident) {
			h.writePresence(w, view, *ident, "")
			return
		}
	}
	g, err := h.store.GetMentionGroup(slug)
	if err == nil && g != nil {
		if seen, ok := h.handles().visible(view, *g); ok {
			g = &seen
		} else {
			g = nil
		}
	}
	if err != nil || g == nil || g.Mode != domain.MentionGroupModeExclusive {
		http.Error(w, "user or handle not found: "+target, http.StatusNotFound)
		return
	}
	if len(g.Members) == 0 {
		http.Error(w, "handle is not held: @"+slug, http.StatusNotFound)
		return
	}
	holder, err := h.store.GetIdentityByUsername(g.Members[0])
	if err != nil || holder == nil || holder.IsDeactivated() {
		http.Error(w, "handle holder not found: @"+slug, http.StatusNotFound)
		return
	}
	h.writePresence(w, view, *holder, g.Slug)
}

// writePresence answers with the presence of ident as the viewer may see it.
func (h *RESTHandler) writePresence(w http.ResponseWriter, view *directoryView, ident domain.Identity, handle string) {
	profiles, err := loadProfile(h.store, h.policy, view.caller.Username, ident.ID, time.Now())
	if err != nil {
		log.Error("rest: get profile", "err", err)
		http.Error(w, "get profile failed", http.StatusInternalServerError)
		return
	}
	e := profiles.presence(h.hub, h.presence, ident)
	e.ResolvedHandle = handle
	writeJSON(w, http.StatusOK, e)
}

// --- PUT /api/v1/me/state ---

func (h *RESTHandler) handleSetMyState(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var body sharkfinv1.SetPresenceStateRequest
	if _, err := decodeRequest(r.Body, &body); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	state, workItem, err := ValidatePresenceState(body.State, body.WorkItem)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if h.hub == nil {
		http.Error(w, "presence unavailable", http.StatusServiceUnavailable)
		return
	}
	h.hub.SetPresenceState(identity.Username, state, workItem)
	e := presenceEntryFor(h.hub, h.presence, *identity)
	// The caller's state is recorded even when no connection is live (a REST
	// set-state from a script); report it so the response confirms the write.
	e.State = state
	e.WorkItem = workItem
	h.hub.BroadcastPresence(identity.Username, e.Online, state, workItem)
	writeJSON(w, http.StatusOK, e)
}
