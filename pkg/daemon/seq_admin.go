// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"
	"strconv"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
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
	writeJSON(w, http.StatusOK, clientJSON{
		msg: &sharkfinv1.MessageSeqMap{CutoffMaxId: m.CutoffMaxID},
		raw: map[string]any{"channels": m.Channels}, // large: not copied into Structs
	})
}

// --- POST /api/v1/admin/rewrite-refs ---

func (h *RESTHandler) handleAdminRewriteRefs(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if !h.requireAdmin(w, r) {
		return
	}
	var req sharkfinv1.RewriteMessageRefsRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	if req.GetCutoffMaxId() <= 0 {
		http.Error(w, "cutoff_max_id is required", http.StatusBadRequest)
		return
	}
	// Dry run unless explicitly disabled.
	dryRun := req.DryRun == nil || *req.DryRun
	res, err := seqrewrite.RewriteStore(h.store, req.GetCutoffMaxId(), dryRun, req.Force)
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
	out := &sharkfinv1.RewriteMessageRefsResponse{
		CutoffMaxId: res.CutoffMaxID, DryRun: res.DryRun, Applied: res.Applied, Scanned: int32(res.Scanned),
		ChangedMessages: int32(res.ChangedMessages), Replacements: int32(res.Replacements), PreviousCutoff: res.PreviousCutoff,
	}
	for _, s := range res.Samples {
		out.Samples = append(out.Samples, &sharkfinv1.RewrittenMessageSample{Id: s.ID, Before: s.Before, After: s.After})
	}
	writeJSON(w, http.StatusOK, out)
}
