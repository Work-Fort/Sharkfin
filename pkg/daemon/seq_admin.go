// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/seqrewrite"
)

// seqRefsRewrittenSetting is the rewrite-refs idempotency guard.
const seqRefsRewrittenSetting = seqrewrite.GuardSetting

func (h *RESTHandler) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return false
	}
	ok, err := h.store.HasPermission(identity.Username, "manage_roles")
	if err != nil || !ok {
		http.Error(w, "permission denied: manage_roles", http.StatusForbidden)
		return false
	}
	return true
}

// --- GET /api/v1/admin/seq-map[?max_id=N] ---

func (h *RESTHandler) handleAdminSeqMap(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	var cutoff int64
	if v := r.URL.Query().Get("max_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			http.Error(w, "invalid max_id", http.StatusBadRequest)
			return
		}
		cutoff = n
	}
	m, err := seqrewrite.BuildMap(h.store, cutoff)
	if err != nil {
		log.Error("rest: export seq map", "err", err)
		http.Error(w, "export seq map failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// --- POST /api/v1/admin/rewrite-refs ---

func (h *RESTHandler) handleAdminRewriteRefs(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if !h.requireAdmin(w, r) {
		return
	}
	var req struct {
		CutoffMaxID *int64 `json:"cutoff_max_id"`
		DryRun      *bool  `json:"dry_run"`
		Force       bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	if req.CutoffMaxID == nil || *req.CutoffMaxID <= 0 {
		http.Error(w, "cutoff_max_id is required", http.StatusBadRequest)
		return
	}
	// Dry run unless explicitly disabled.
	dryRun := req.DryRun == nil || *req.DryRun
	res, err := seqrewrite.RewriteStore(h.store, *req.CutoffMaxID, dryRun, req.Force)
	switch {
	case errors.Is(err, seqrewrite.ErrAlreadyRewritten):
		http.Error(w, err.Error()+" (previous cutoff_max_id "+res.PreviousCutoff+")", http.StatusConflict)
		return
	case errors.Is(err, seqrewrite.ErrCutoffBeyondLatest):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case err != nil:
		log.Error("rest: rewrite refs", "err", err)
		http.Error(w, "rewrite refs failed", http.StatusInternalServerError)
		return
	}
	if res.Applied {
		log.Info("rest: rewrite refs applied", "cutoff_max_id", res.CutoffMaxID, "messages", res.ChangedMessages, "replacements", res.Replacements)
	}
	writeJSON(w, http.StatusOK, res)
}
