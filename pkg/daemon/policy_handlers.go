// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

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

// lockedGroups are the policy groups whose members only a super_admin may
// change, because membership confers an administrative role.
var lockedGroups = []string{domain.RoleSuperAdmin, domain.RoleAdmin}

// changedLockedGroup returns the first locked group whose members differ
// between the two policies, or "" when none do.
func changedLockedGroup(oldPol, newPol *policy.Policy) string {
	for _, group := range lockedGroups {
		if !slices.Equal(sortedGroupMembers(oldPol, group), sortedGroupMembers(newPol, group)) {
			return group
		}
	}
	return ""
}

// checkSavable refuses rules that a stored policy may still have but a new one
// may not. bases are the policies whose team references may stay.
func (h *RESTHandler) checkSavable(pol *policy.Policy, bases ...*policy.Policy) error {
	if err := h.policy.CheckOutsiders(pol); err != nil {
		return err
	}
	return checkTeamRefs(h.teams, pol, bases...)
}

// policyJSON writes a parsed policy, null for none. Its document decides between
// null and [] for a list that it must have, which the type can't tell apart.
func policyJSON(p *policy.Policy) any {
	if p == nil {
		return nil
	}
	c := clientJSON{msg: protoPolicy(p), raw: map[string]any{}}
	if p.Channels == nil {
		c.raw["channels"] = nil
	}
	for _, members := range p.Groups {
		if members == nil {
			c.raw["groups"] = p.Groups
		}
	}
	return c
}

func protoPolicy(p *policy.Policy) *sharkfinv1.SharkfinPolicy {
	out := &sharkfinv1.SharkfinPolicy{Groups: make(map[string]*structpb.ListValue, len(p.Groups))}
	for name, members := range p.Groups {
		list := &structpb.ListValue{}
		for _, m := range members {
			list.Values = append(list.Values, structpb.NewStringValue(m))
		}
		out.Groups[name] = list
	}
	for _, r := range p.Channels {
		out.Channels = append(out.Channels, &sharkfinv1.SharkfinPolicyChannelRule{Channel: r.Channel, Read: r.Read, Write: r.Write, Share: r.Share, Manage: r.Manage})
	}
	if r := p.PublicChannels; r != nil {
		out.PublicChannels = &sharkfinv1.SharkfinPolicyPublicChannels{Read: r.Read, Write: r.Write}
	}
	for _, r := range p.Handles {
		out.Handles = append(out.Handles, &sharkfinv1.SharkfinPolicyHandleRule{Handle: r.Handle, Claim: r.Claim})
	}
	if r := p.Autocomplete; r != nil {
		out.Autocomplete = &sharkfinv1.SharkfinPolicyAutocomplete{HideHandleHolders: r.HideHandleHolders, Hide: r.Hide}
	}
	if r := p.Wake; r != nil {
		out.Wake = &sharkfinv1.SharkfinPolicyWake{Subscribers: r.Subscribers, Callers: r.Callers, Targets: r.Targets}
	}
	if r := p.Prompts; r != nil {
		out.Prompts = &sharkfinv1.SharkfinPolicyPrompts{Resolvers: r.Resolvers}
	}
	for _, r := range p.DMs {
		out.Dms = append(out.Dms, &sharkfinv1.SharkfinPolicyDirectMessageRule{From: r.From, To: r.To})
	}
	if r := p.Directory; r != nil {
		out.Directory = &sharkfinv1.SharkfinPolicyDirectory{Read: r.Read}
	}
	return out
}

func writeInvalidPolicy(w http.ResponseWriter, reason string) {
	writeJSON(w, http.StatusBadRequest, &sharkfinv1.ValidateSharkfinPolicyResponse{Error: reason})
}

// --- GET /api/v1/admin/policy ---

func (h *RESTHandler) handleAdminGetPolicy(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r) == nil {
		return
	}

	source := h.policy.Source()
	if source == "file" {
		writeJSON(w, http.StatusOK, clientJSON{
			msg: &sharkfinv1.GetSharkfinPolicyResponse{Source: "file", Path: h.policy.Path(), PolicyRaw: string(h.policy.Raw())},
			raw: map[string]any{"policy": policyJSON(h.policy.Current())},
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
		writeJSON(w, http.StatusOK, clientJSON{
			msg: &sharkfinv1.GetSharkfinPolicyResponse{Source: "none"},
			raw: map[string]any{"policy": nil},
		})
		return
	}

	writeJSON(w, http.StatusOK, clientJSON{
		msg: &sharkfinv1.GetSharkfinPolicyResponse{
			Source: "db", Version: rev.Version, PolicyRaw: rev.PolicyJSON,
			UpdatedBy: rev.UpdatedBy, Note: rev.Note, CreatedAt: rev.CreatedAt.UTC().Format(time.RFC3339),
		},
		always: []string{"updated_by", "note", "created_at"},
		raw:    map[string]any{"policy": policyJSON(h.policy.Current())},
	})
}

// --- POST /api/v1/admin/policy/validate ---

func (h *RESTHandler) handleAdminValidatePolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if h.requireManageRoles(w, r) == nil {
		return
	}

	// tests may also be a test suite, an object with the list, which the type
	// doesn't have. RunTests reads both and refuses unknown keys.
	tests, body, err := takeMember(r.Body, "tests")
	var req sharkfinv1.ValidateSharkfinPolicyRequest
	if err == nil {
		_, err = decodeRequest(body, &req)
	}
	if err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Policy) == "" {
		writeInvalidPolicy(w, "policy is required")
		return
	}

	pol, err := policy.Parse([]byte(req.Policy))
	if err != nil {
		writeInvalidPolicy(w, err.Error())
		return
	}
	if err := h.checkSavable(pol, h.policy.Current()); err != nil {
		writeInvalidPolicy(w, err.Error())
		return
	}
	if h.teams != nil {
		pol = pol.WithTeams(h.teams)
	}

	res := &sharkfinv1.ValidateSharkfinPolicyResponse{Valid: true}
	resp := clientJSON{msg: res, raw: map[string]any{"policy": policyJSON(pol)}}

	trimmedTests := bytes.TrimSpace(tests)
	if len(trimmedTests) > 0 && !bytes.Equal(trimmedTests, []byte("null")) {
		testPayload := trimmedTests
		if trimmedTests[0] == '[' {
			testPayload = fmt.Appendf(nil, `{"tests":%s}`, trimmedTests)
		}
		results, err := policy.RunTests(pol, testPayload)
		if err != nil {
			writeInvalidPolicy(w, err.Error())
			return
		}
		allPassed := true
		for _, t := range results {
			allPassed = allPassed && t.Passed
			res.Results = append(res.Results, &sharkfinv1.SharkfinPolicyTestResult{Name: t.Name, Passed: t.Passed, Got: t.Got, Want: t.Want})
		}
		res.Valid, res.TestsPassed = allPassed, proto.Bool(allPassed)
		resp.always = []string{"results"}
		if !allPassed {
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

	var req sharkfinv1.SetSharkfinPolicyRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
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
		if group := changedLockedGroup(currentPol, newPol); group != "" {
			http.Error(w, "forbidden: only super_admin can modify groups."+group, http.StatusForbidden)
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

	writeJSON(w, http.StatusOK, &sharkfinv1.SetSharkfinPolicyResponse{
		Source: "db", Version: rev.Version, UpdatedBy: rev.UpdatedBy, Note: rev.Note, CreatedAt: rev.CreatedAt.UTC().Format(time.RFC3339),
	})
}

// --- POST /api/v1/admin/policy/import ---

func (h *RESTHandler) handleAdminImportPolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	actor := h.requireManageRoles(w, r)
	if actor == nil {
		return
	}

	var req sharkfinv1.ImportSharkfinPolicyRequest
	if r.Body != nil {
		if _, err := decodeRequest(r.Body, &req); err != nil && !errors.Is(err, io.EOF) {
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
		if group := changedLockedGroup(basePol, newPol); group != "" {
			http.Error(w, "forbidden: only super_admin can modify groups."+group, http.StatusForbidden)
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

	writeJSON(w, http.StatusCreated, &sharkfinv1.ImportSharkfinPolicyResponse{
		Source: source, ActiveInMemory: activeInMemory, Version: rev.Version,
		UpdatedBy: rev.UpdatedBy, Note: rev.Note, CreatedAt: rev.CreatedAt.UTC().Format(time.RFC3339),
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

	out := make([]*sharkfinv1.SharkfinPolicyRevision, 0, len(revs))
	for _, rev := range revs {
		out = append(out, &sharkfinv1.SharkfinPolicyRevision{
			Version:   rev.Version,
			UpdatedBy: rev.UpdatedBy,
			Note:      rev.Note,
			CreatedAt: rev.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, &sharkfinv1.ListSharkfinPolicyRevisionsResponse{Revisions: out})
}
