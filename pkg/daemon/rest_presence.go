// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// PresenceEntry is the API shape for one user's live presence.
type PresenceEntry struct {
	Username       string              `json:"username"`
	Type           string              `json:"type"`
	Online         bool                `json:"online"`
	State          string              `json:"state,omitempty"`
	WorkItem       string              `json:"work_item,omitempty"`
	LastSeen       *time.Time          `json:"last_seen,omitempty"`
	Connections    PresenceConnections `json:"connections"`
	ResolvedHandle string              `json:"resolved_handle,omitempty"`
}

// userListEntry is the user_list (WS and MCP) shape.
type userListEntry struct {
	Username string     `json:"username"`
	Online   bool       `json:"online"`
	Type     string     `json:"type"`
	State    string     `json:"state,omitempty"`
	WorkItem string     `json:"work_item,omitempty"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
	// Metadata is the user's self-published metadata object, if any.
	Metadata json.RawMessage `json:"metadata,omitempty"`
	// AutocompleteHidden asks clients to leave the user out of @-mention
	// suggestions (policy "autocomplete" section). Set on WS user_list only.
	AutocompleteHidden bool `json:"autocomplete_hidden,omitempty"`
}

// presenceEntryFor builds the presence entry for one identity.
func presenceEntryFor(hub *Hub, presence listenChecker, ident domain.Identity) PresenceEntry {
	e := PresenceEntry{Username: ident.Username, Type: ident.Type}
	if hub == nil {
		e.Online = presenceIsOnline(presence, ident.Username)
		e.Connections.Presence = e.Online
		return e
	}
	snap := hub.PresenceSnapshot(ident.Username, presenceIsOnline(presence, ident.Username))
	e.Online = snap.Online
	e.State = snap.State
	e.WorkItem = snap.WorkItem
	e.LastSeen = snap.LastSeen
	e.Connections = snap.Connections
	return e
}

// buildUserList renders user_list for active identities with unified online
// status across /presence, /ws, and notification watchers.
func buildUserList(hub *Hub, presence listenChecker, identities []domain.Identity) []userListEntry {
	list := []userListEntry{}
	for _, ident := range identities {
		if ident.IsDeactivated() {
			continue
		}
		e := presenceEntryFor(hub, presence, ident)
		var metadata json.RawMessage
		if ident.Metadata != nil {
			metadata = json.RawMessage(*ident.Metadata)
		}
		list = append(list, userListEntry{
			Username: e.Username,
			Online:   e.Online,
			Type:     e.Type,
			State:    e.State,
			WorkItem: e.WorkItem,
			LastSeen: e.LastSeen,
			Metadata: metadata,
		})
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
	ok, err := h.store.HasPermission(identity.Username, "user_list")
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
	users := []PresenceEntry{}
	for _, ident := range view.identities(identities) {
		if ident.IsDeactivated() {
			continue
		}
		if typeFilter != "" && ident.Type != typeFilter {
			continue
		}
		e := presenceEntryFor(h.hub, h.presence, ident)
		if onlineFilter != nil && e.Online != *onlineFilter {
			continue
		}
		users = append(users, e)
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Username < users[j].Username })
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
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
		writeJSON(w, http.StatusOK, presenceEntryFor(h.hub, h.presence, *ident))
		return
	}
	slug := strings.TrimPrefix(target, "@")
	if slug != target {
		if ident, err := h.store.GetIdentityByUsername(slug); err == nil && ident != nil && !ident.IsDeactivated() && view.sees(*ident) {
			writeJSON(w, http.StatusOK, presenceEntryFor(h.hub, h.presence, *ident))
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
	e := presenceEntryFor(h.hub, h.presence, *holder)
	e.ResolvedHandle = g.Slug
	writeJSON(w, http.StatusOK, e)
}

// --- PUT /api/v1/me/state ---

func (h *RESTHandler) handleSetMyState(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var body struct {
		State    string `json:"state"`
		WorkItem string `json:"work_item"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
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
