// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const eventUserPreferencesUpdated = "user_preferences.updated"

func protoUserPreferences(p domain.UserPreferences) *sharkfinv1.UserPreferences {
	return &sharkfinv1.UserPreferences{DecisionsNewestFirst: p.DecisionsNewestFirst}
}

// StoreUserPreferences stores a change and tells the user's own connections, in
// the order of the changes. Nobody else receives the event.
func (h *Hub) StoreUserPreferences(store domain.Store, identityID string, patch domain.UserPreferencesPatch) (domain.UserPreferences, error) {
	h.preferencesMu.Lock()
	defer h.preferencesMu.Unlock()
	p, err := store.UpdateUserPreferences(identityID, patch)
	if err != nil || patch.Empty() {
		return p, err
	}
	h.sendToIdentity(identityID, marshalEvent(eventUserPreferencesUpdated, &sharkfinv1.UserPreferencesUpdatedEvent{Preferences: protoUserPreferences(p)}))
	return p, nil
}

// --- GET /api/v1/me/preferences ---

func (h *RESTHandler) handleGetMyPreferences(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	p, err := h.store.GetUserPreferences(identity.ID)
	if err != nil {
		log.Error("rest: get preferences", "user", identity.Username, "err", err)
		http.Error(w, "get preferences failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, protoUserPreferences(p))
}

// --- PATCH /api/v1/me/preferences ---

func (h *RESTHandler) handleUpdateMyPreferences(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var req sharkfinv1.UpdateUserPreferencesRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, 16<<10), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p, err := h.hub.StoreUserPreferences(h.store, identity.ID, domain.UserPreferencesPatch{DecisionsNewestFirst: req.DecisionsNewestFirst})
	if err != nil {
		log.Error("rest: update preferences", "user", identity.Username, "err", err)
		http.Error(w, "update preferences failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, protoUserPreferences(p))
}
