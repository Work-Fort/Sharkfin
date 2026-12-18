// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// --- GET /api/v1/me/notification-preferences ---

func (h *RESTHandler) handleGetMyNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	prefs, err := h.store.GetNotificationPreferences(identity.ID)
	if err != nil {
		log.Error("rest: get notification preferences", "username", identity.Username, "err", err)
		http.Error(w, "get notification preferences failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}

// --- PUT /api/v1/me/notification-preferences ---

// handlePutMyNotificationPreferences stores the caller's notification modes.
// Omitted or empty fields keep their current (stored or default) value.
func (h *RESTHandler) handlePutMyNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil {
		http.Error(w, "notification preferences: request body is unreadable or too large", http.StatusBadRequest)
		return
	}
	var in domain.NotificationPreferences
	if err := json.Unmarshal(body, &in); err != nil {
		http.Error(w, "notification preferences: body must be a JSON object", http.StatusBadRequest)
		return
	}

	// Serialize read-modify-write so concurrent partial updates both apply.
	h.notifPrefsMu.Lock()
	defer h.notifPrefsMu.Unlock()

	prefs, err := h.store.GetNotificationPreferences(identity.ID)
	if err != nil {
		log.Error("rest: get notification preferences", "username", identity.Username, "err", err)
		http.Error(w, "update notification preferences failed", http.StatusInternalServerError)
		return
	}
	if in.DesktopMode != "" {
		prefs.DesktopMode = in.DesktopMode
	}
	if in.MobileMode != "" {
		prefs.MobileMode = in.MobileMode
	}
	if err := h.store.SetNotificationPreferences(identity.ID, prefs); err != nil {
		if errors.Is(err, domain.ErrInvalidNotificationMode) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		log.Error("rest: set notification preferences", "username", identity.Username, "err", err)
		http.Error(w, "update notification preferences failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}
