// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"
	"strings"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// handleErrorStatus maps handle service errors to HTTP status codes.
func handleErrorStatus(err error) int {
	switch {
	case errors.Is(err, errHandleClaimDenied), errors.Is(err, errHandleReleaseDenied),
		errors.Is(err, errHandleDeleteDenied), errors.Is(err, errHandleReserved):
		return http.StatusForbidden
	case errors.Is(err, domain.ErrMentionGroupNotExclusive), errors.Is(err, domain.ErrHandleHeld), errors.Is(err, errHandleOwnedByTeam):
		return http.StatusConflict
	case strings.Contains(err.Error(), "not found"):
		return http.StatusNotFound
	case strings.Contains(err.Error(), "invalid handle"), strings.Contains(err.Error(), "reserved mention"):
		return http.StatusBadRequest
	case strings.Contains(err.Error(), "conflicts with existing username"):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

// directoryView authenticates the caller and returns what it may see of the
// other identities. It writes the error response and returns nil on failure.
func (h *RESTHandler) directoryView(w http.ResponseWriter, r *http.Request) *directoryView {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return nil
	}
	return h.directoryViewFor(w, caller, identity)
}

func (h *RESTHandler) directoryViewFor(w http.ResponseWriter, caller auth.Identity, identity *domain.Identity) *directoryView {
	view, err := newDirectoryView(h.store, h.policy, caller, identity.ID)
	if err != nil {
		log.Error("rest: directory view", "err", err)
		http.Error(w, "list identities failed", http.StatusInternalServerError)
		return nil
	}
	return view
}

// --- GET /api/v1/handles[?all=true] ---

func (h *RESTHandler) handleListHandles(w http.ResponseWriter, r *http.Request) {
	view := h.directoryView(w, r)
	if view == nil {
		return
	}
	all := r.URL.Query().Get("all") == "true" || r.URL.Query().Get("all") == "1"
	views, err := h.handles().List(view, !all)
	if err != nil {
		http.Error(w, err.Error(), handleErrorStatus(err))
		return
	}
	writeJSON(w, http.StatusOK, clientList(views))
}

// --- GET /api/v1/handles/{slug} ---

func (h *RESTHandler) handleGetHandle(w http.ResponseWriter, r *http.Request) {
	view := h.directoryView(w, r)
	if view == nil {
		return
	}
	v, err := h.handles().GetFor(view, r.PathValue("slug"))
	if err != nil {
		http.Error(w, err.Error(), handleErrorStatus(err))
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// --- POST /api/v1/handles/{slug}/claim ---

func (h *RESTHandler) handleClaimHandle(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	res, err := h.handles().Claim(caller, identity, r.PathValue("slug"))
	if err != nil {
		http.Error(w, err.Error(), handleErrorStatus(err))
		return
	}
	writeJSON(w, http.StatusOK, res.proto())
}

// --- POST /api/v1/handles/{slug}/release ---

func (h *RESTHandler) handleReleaseHandle(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	res, err := h.handles().Release(caller, identity, r.PathValue("slug"))
	if err != nil {
		http.Error(w, err.Error(), handleErrorStatus(err))
		return
	}
	writeJSON(w, http.StatusOK, res.proto())
}

// --- DELETE /api/v1/handles/{slug} ---

func (h *RESTHandler) handleDeleteHandle(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if err := h.handles().Delete(caller, identity, r.PathValue("slug")); err != nil {
		http.Error(w, err.Error(), handleErrorStatus(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
