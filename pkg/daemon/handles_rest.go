// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// handleErrorStatus maps handle service errors to HTTP status codes.
func handleErrorStatus(err error) int {
	switch {
	case errors.Is(err, errHandleClaimDenied), errors.Is(err, errHandleReleaseDenied):
		return http.StatusForbidden
	case errors.Is(err, domain.ErrMentionGroupNotExclusive):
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

// --- GET /api/v1/handles[?all=true] ---

func (h *RESTHandler) handleListHandles(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.callerIdentity(w, r); identity == nil {
		return
	}
	all := r.URL.Query().Get("all") == "true" || r.URL.Query().Get("all") == "1"
	views, err := h.handles().List(!all)
	if err != nil {
		http.Error(w, err.Error(), handleErrorStatus(err))
		return
	}
	writeJSON(w, http.StatusOK, views)
}

// --- GET /api/v1/handles/{slug} ---

func (h *RESTHandler) handleGetHandle(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.callerIdentity(w, r); identity == nil {
		return
	}
	v, err := h.handles().Get(r.PathValue("slug"))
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
	writeJSON(w, http.StatusOK, res)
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
	writeJSON(w, http.StatusOK, res)
}
