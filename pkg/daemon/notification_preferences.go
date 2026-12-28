// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func protoNotificationModes(p domain.NotificationPreferences) *sharkfinv1.NotificationModes {
	return &sharkfinv1.NotificationModes{DesktopMode: p.DesktopMode, MobileMode: p.MobileMode, DefaultChannelNotifyLevel: p.DefaultChannelNotifyLevel}
}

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
	writeJSON(w, http.StatusOK, protoNotificationModes(prefs))
}

// --- PUT /api/v1/me/notification-preferences ---

// handlePutMyNotificationPreferences stores the caller's notification modes and
// default level for new channels.
// Omitted or empty fields keep their current (stored or default) value.
func (h *RESTHandler) handlePutMyNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var in sharkfinv1.NotificationModes
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, 4<<10), &in); err != nil {
		msg := "notification preferences: body must be a JSON object"
		if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
			msg = "notification preferences: request body is unreadable or too large"
		}
		http.Error(w, msg, http.StatusBadRequest)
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
	if in.DefaultChannelNotifyLevel != "" {
		prefs.DefaultChannelNotifyLevel = in.DefaultChannelNotifyLevel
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
	writeJSON(w, http.StatusOK, protoNotificationModes(prefs))
}
