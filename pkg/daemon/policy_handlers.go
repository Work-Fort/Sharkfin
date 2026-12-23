// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func sortedGroupMembers(pol *policy.Policy, group string) []string {
	if pol == nil || len(pol.Groups[group]) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(pol.Groups[group]))
	out := make([]string, 0, len(pol.Groups[group]))
	for _, m := range pol.Groups[group] {
		if _, ok := seen[m]; !ok {
			seen[m] = struct{}{}
			out = append(out, m)
		}
	}
	sort.Strings(out)
	return out
}

func superAdminGroupChanged(oldPol, newPol *policy.Policy) bool {
	a := sortedGroupMembers(oldPol, domain.RoleSuperAdmin)
	b := sortedGroupMembers(newPol, domain.RoleSuperAdmin)
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		if a[i] != b[i] {
			return true
		}
	}
	return false
}

// checkSavable refuses rules that a stored policy may still have but a new one
// may not. bases are the policies whose team references may stay.
func (h *RESTHandler) checkSavable(pol *policy.Policy, bases ...*policy.Policy) error {
	if err := h.policy.CheckOutsiders(pol); err != nil {
		return err
	}
	return checkTeamRefs(h.teams, pol, bases...)
}

// --- GET /api/v1/admin/policy ---

func (h *RESTHandler) handleAdminGetPolicy(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r) == nil {
		return
	}

	source := h.policy.Source()
	if source == "file" {
		raw := string(h.policy.Raw())
		writeJSON(w, http.StatusOK, map[string]any{
			"source":     "file",
			"path":       h.policy.Path(),
			"version":    0,
			"policy_raw": raw,
			"policy":     h.policy.Current(),
		})
		return
	}

	rev, err := h.store.GetLatestPolicyRevision()
	if err != nil {
		log.Error("rest: get latest policy revision", "err", err)
		http.Error(w, "get policy failed", http.StatusInternalServerError)
		return
	}
	if rev == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"source":     "none",
			"version":    0,
			"policy_raw": "",
			"policy":     nil,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"source":     "db",
		"version":    rev.Version,
		"policy_raw": rev.PolicyJSON,
		"policy":     h.policy.Current(),
		"updated_by": rev.UpdatedBy,
		"note":       rev.Note,
		"created_at": rev.CreatedAt.UTC().Format(time.RFC3339),
	})
}

// --- POST /api/v1/admin/policy/validate ---

func (h *RESTHandler) handleAdminValidatePolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if h.requireManageRoles(w, r) == nil {
		return
	}

	var req struct {
		Policy string          `json:"policy"`
		Tests  json.RawMessage `json:"tests,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Policy) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"valid": false,
			"error": "policy is required",
		})
		return
	}

	pol, err := policy.Parse([]byte(req.Policy))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"valid": false,
			"error": err.Error(),
		})
		return
	}
	if err := h.checkSavable(pol, h.policy.Current()); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"valid": false,
			"error": err.Error(),
		})
		return
	}
	if h.teams != nil {
		pol = pol.WithTeams(h.teams)
	}

	resp := map[string]any{
		"valid":  true,
		"policy": pol,
	}

	trimmedTests := bytes.TrimSpace(req.Tests)
	if len(trimmedTests) > 0 && !bytes.Equal(trimmedTests, []byte("null")) {
		testPayload := trimmedTests
		if trimmedTests[0] == '[' {
			testPayload = fmt.Appendf(nil, `{"tests":%s}`, trimmedTests)
		}
		results, err := policy.RunTests(pol, testPayload)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"valid": false,
				"error": err.Error(),
			})
			return
		}
		allPassed := true
		for _, res := range results {
			if !res.Passed {
				allPassed = false
				break
			}
		}
		resp["results"] = results
		resp["tests_passed"] = allPassed
		if !allPassed {
			resp["valid"] = false
			writeJSON(w, http.StatusBadRequest, resp)
			return
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

// --- PUT /api/v1/admin/policy ---

func (h *RESTHandler) handleAdminSetPolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	actor := h.requireManageRoles(w, r)
	if actor == nil {
		return
	}
	if h.policy != nil && h.policy.Path() != "" {
		http.Error(w, "policy is managed by --policy-file; import to DB and omit --policy-file to enable live DB policy edits", http.StatusConflict)
		return
	}

	var req struct {
		Policy string `json:"policy"`
		Note   string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Policy) == "" {
		http.Error(w, "policy is required", http.StatusBadRequest)
		return
	}

	newPol, err := policy.Parse([]byte(req.Policy))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := h.checkSavable(newPol, h.policy.Current()); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if actor.Role != domain.RoleSuperAdmin {
		var currentPol *policy.Policy
		if h.policy != nil {
			currentPol = h.policy.Current()
		}
		if superAdminGroupChanged(currentPol, newPol) {
			http.Error(w, "forbidden: only super_admin can modify groups.super_admin", http.StatusForbidden)
			return
		}
	}

	rev, err := h.store.SavePolicyRevision(req.Policy, actor.Username, strings.TrimSpace(req.Note))
	if err != nil {
		log.Error("rest: save policy revision", "err", err)
		http.Error(w, "save policy failed", http.StatusInternalServerError)
		return
	}

	if h.policy != nil {
		h.policy.SetPolicy(newPol, []byte(req.Policy))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"source":     "db",
		"version":    rev.Version,
		"updated_by": rev.UpdatedBy,
		"note":       rev.Note,
		"created_at": rev.CreatedAt.UTC().Format(time.RFC3339),
	})
}

// --- POST /api/v1/admin/policy/import ---

func (h *RESTHandler) handleAdminImportPolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	actor := h.requireManageRoles(w, r)
	if actor == nil {
		return
	}

	var req struct {
		Policy string `json:"policy"`
		Note   string `json:"note"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err.Error() != "EOF" {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
	}

	rawPolicy := req.Policy
	if strings.TrimSpace(rawPolicy) == "" && h.policy != nil {
		rawPolicy = string(h.policy.Raw())
	}
	if strings.TrimSpace(rawPolicy) == "" {
		http.Error(w, "policy is required (no --policy-file loaded and request body policy is empty)", http.StatusBadRequest)
		return
	}

	newPol, err := policy.Parse([]byte(rawPolicy))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	bases := []*policy.Policy{h.policy.Current()}
	if saved, savedErr := h.store.GetLatestPolicyRevision(); savedErr == nil && saved != nil {
		if savedPol, parseErr := policy.Parse([]byte(saved.PolicyJSON)); parseErr == nil {
			bases = append(bases, savedPol)
		}
	}
	if err := h.checkSavable(newPol, bases...); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if actor.Role != domain.RoleSuperAdmin {
		var basePol *policy.Policy
		if prevRev, revErr := h.store.GetLatestPolicyRevision(); revErr == nil && prevRev != nil {
			basePol, _ = policy.Parse([]byte(prevRev.PolicyJSON))
		} else if h.policy != nil {
			basePol = h.policy.Current()
		}
		if superAdminGroupChanged(basePol, newPol) {
			http.Error(w, "forbidden: only super_admin can modify groups.super_admin", http.StatusForbidden)
			return
		}
	}

	note := strings.TrimSpace(req.Note)
	if note == "" && h.policy != nil && h.policy.Path() != "" && req.Policy == "" {
		note = "imported from --policy-file"
	}
	rev, err := h.store.SavePolicyRevision(rawPolicy, actor.Username, note)
	if err != nil {
		log.Error("rest: import policy revision", "err", err)
		http.Error(w, "import policy failed", http.StatusInternalServerError)
		return
	}

	activeInMemory := false
	source := h.policy.Source()
	if h.policy != nil && h.policy.Path() == "" {
		h.policy.SetPolicy(newPol, []byte(rawPolicy))
		activeInMemory = true
		source = "db"
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"source":           source,
		"active_in_memory": activeInMemory,
		"version":          rev.Version,
		"updated_by":       rev.UpdatedBy,
		"note":             rev.Note,
		"created_at":       rev.CreatedAt.UTC().Format(time.RFC3339),
	})
}

// --- GET /api/v1/admin/policy/revisions ---

func (h *RESTHandler) handleAdminListPolicyRevisions(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r) == nil {
		return
	}

	limit := 50
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	revs, err := h.store.ListPolicyRevisions(limit)
	if err != nil {
		log.Error("rest: list policy revisions", "err", err)
		http.Error(w, "list policy revisions failed", http.StatusInternalServerError)
		return
	}

	type revResp struct {
		Version   int64  `json:"version"`
		UpdatedBy string `json:"updated_by"`
		Note      string `json:"note,omitempty"`
		CreatedAt string `json:"created_at"`
	}
	out := make([]revResp, 0, len(revs))
	for _, rev := range revs {
		out = append(out, revResp{
			Version:   rev.Version,
			UpdatedBy: rev.UpdatedBy,
			Note:      rev.Note,
			CreatedAt: rev.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": out})
}
