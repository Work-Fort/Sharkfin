// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	policyv1 "github.com/Work-Fort/Proto/gen/go/workfort/policy/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// The shared policy API, workfort.policy.v1, that Hive, Flow and the admin UI
// use for every service. Its contract is Proto's docs/policy-v1.md.
const (
	sharedPolicyContract = "workfort.policy.v1"
	sharedPolicyBase     = "/api/v1/policy/shared"
	maxPolicyBody        = 1 << 20
	evalPageDefault      = 100
	evalPageMax          = 500
)

func writeWire(w http.ResponseWriter, status int, m proto.Message) {
	body, err := wire.Marshal(m)
	if err != nil {
		log.Error("rest: encode policy response", "err", err)
		http.Error(w, "encode response failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// policyFailed writes err: a refusal as it is, anything else as a 500.
func policyFailed(w http.ResponseWriter, what string, err error) {
	var refused *policySaveError
	if errors.As(err, &refused) {
		http.Error(w, refused.reason, refused.status)
		return
	}
	log.Error("rest: "+what, "err", err)
	http.Error(w, what+" failed", http.StatusInternalServerError)
}

func protoRevision(r *domain.PolicyRevision) *policyv1.PolicyRevision {
	return &policyv1.PolicyRevision{
		Revision: r.Version, Sha256: policySHA([]byte(r.PolicyJSON)), CreatedBy: r.UpdatedBy, Note: r.Note,
		CreatedAt: timestamppb.New(r.CreatedAt), RolledBackFrom: r.RolledBackFrom,
	}
}

func snapshotOf(s *storedPolicy) (*policyv1.PolicySnapshot, error) {
	shared, err := s.pol.Shared()
	if err != nil {
		return nil, err
	}
	return &policyv1.PolicySnapshot{Revision: s.revision(), Policy: shared, Hujson: string(s.raw)}, nil
}

// --- GET /api/v1/policy/shared/capabilities ---

func (h *RESTHandler) handleSharedCapabilities(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r, policy.CapPolicyAdmin) == nil {
		return
	}
	res := &policyv1.ListCapabilitiesResponse{Service: "sharkfin", BundlesSupported: proto.Bool(false), ScopeKeys: []*policyv1.ScopeKey{
		{Key: policy.ScopeChannel, Label: "Channel", Description: "Channels the grant is for. It never replaces being a member of a private one.", ValueSyntax: "channel name, UUID or glob", Examples: []string{"general", "flow-*", "*"}},
		{Key: policy.ScopeHandle, Label: "Handle", Description: "Handles that may be claimed.", ValueSyntax: "handle or glob, without @", Examples: []string{"triage", "sharkfin-*"}},
		{Key: policy.ScopeTo, Label: "Recipient", Description: "Who may be messaged directly.", ValueSyntax: "username, group:<name>, team:<slug> or *", Examples: []string{"group:human"}},
		{Key: policy.ScopeTeam, Label: "Team", Description: "The team the grant is for.", ValueSyntax: "Hive team ID", Examples: []string{"team_1"}},
	}}
	for _, c := range policy.Capabilities {
		out := &policyv1.Capability{
			Name: c.Name, Label: c.Label, Description: c.Description, Aliases: c.Aliases, Privileged: c.Privileged, Category: c.Category, ExplicitOnly: c.ExplicitOnly,
		}
		if c.ScopeKey != "" {
			out.ScopeKeys = []string{c.ScopeKey}
		}
		res.Capabilities = append(res.Capabilities, out)
	}
	writeWire(w, http.StatusOK, res)
}

// --- GET /api/v1/policy/shared ---

func (h *RESTHandler) handleSharedGetPolicy(w http.ResponseWriter, r *http.Request) {
	actor := h.requireManageRoles(w, r, policy.CapPolicyAdmin)
	if actor == nil {
		return
	}
	stored, err := h.latestPolicy()
	if err != nil {
		policyFailed(w, "get policy", err)
		return
	}
	snapshot, err := snapshotOf(stored)
	if err != nil {
		policyFailed(w, "get policy", err)
		return
	}
	super, err := h.isPolicyAdmin(actor)
	if err != nil {
		policyFailed(w, "get policy", err)
		return
	}
	// Only a super admin may save the first policy.
	can := h.policy.Path() == "" && (super || !stored.builtIn)
	writeWire(w, http.StatusOK, &policyv1.GetPolicyResponse{Snapshot: snapshot, CanReplace: can})
}

// --- PUT /api/v1/policy/shared ---

func (h *RESTHandler) handleSharedReplacePolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPolicyBody)
	actor := h.requireManageRoles(w, r, policy.CapPolicyAdmin)
	if actor == nil {
		return
	}
	var req policyv1.ReplacePolicyRequest
	if err := decodeKnownRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.GetDraft().GetSource() == nil {
		http.Error(w, "draft is required", http.StatusBadRequest)
		return
	}
	rev, report, err := h.savePolicy(actor, policySave{
		base: req.BaseRevision, note: req.GetNote(),
		build: func(base *storedPolicy) ([]byte, uint32, []policy.ValidationIssue, error) {
			return sharedDraft(base, req.GetDraft())
		},
	})
	if err != nil {
		policyFailed(w, "save policy", err)
		return
	}
	res := &policyv1.ReplacePolicyResponse{Report: report}
	status := http.StatusUnprocessableEntity
	if rev != nil {
		res.Saved, res.Revision, status = true, protoRevision(rev), http.StatusOK
	}
	writeWire(w, status, res)
}

// --- POST /api/v1/policy/shared/validate ---

func (h *RESTHandler) handleSharedValidatePolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPolicyBody)
	actor := h.requireManageRoles(w, r, policy.CapPolicyAdmin)
	if actor == nil {
		return
	}
	var req policyv1.ValidatePolicyRequest
	if err := decodeKnownRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.GetDraft().GetSource() == nil {
		http.Error(w, "draft is required", http.StatusBadRequest)
		return
	}
	d, err := h.draftFor(actor, req.GetDraft())
	if err != nil {
		policyFailed(w, "validate policy", err)
		return
	}
	writeWire(w, http.StatusOK, &policyv1.ValidatePolicyResponse{Report: d.report})
}

// draftFor checks a draft against the current policy without saving it.
func (h *RESTHandler) draftFor(actor *domain.Identity, draft *policyv1.PolicyDraft) (*policyDraft, error) {
	base, err := h.latestPolicy()
	if err != nil {
		return nil, err
	}
	super, err := h.isPolicyAdmin(actor)
	if err != nil {
		return nil, err
	}
	raw, dropped, issues, err := sharedDraft(base, draft)
	if err != nil {
		return nil, err
	}
	if policy.HasErrors(issues) {
		return &policyDraft{report: &policyv1.ValidationReport{Issues: policy.IssuesProto(issues)}}, nil
	}
	d, err := h.checkDraft(actor, super, base, raw)
	if err != nil {
		return nil, err
	}
	d.report.CommentsDropped = dropped
	return d, nil
}

// --- POST /api/v1/policy/shared/eval ---

// evalPage is a page token: where to go on, in which list.
type evalPage struct {
	After string `json:"a"`
	For   string `json:"f"` // the policy and the query
}

func (h *RESTHandler) handleSharedEvalPolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPolicyBody)
	actor := h.requireManageRoles(w, r, policy.CapPolicyAdmin)
	if actor == nil {
		return
	}
	var req policyv1.EvalPolicyRequest
	if err := decodeKnownRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	principal := strings.TrimPrefix(strings.TrimSpace(req.GetPrincipal()), "@")
	c := policy.FindCapability(req.GetPermission())
	switch {
	case principal == "" && req.GetPermission() == "":
		http.Error(w, "principal or permission is required", http.StatusBadRequest)
		return
	case req.GetPermission() != "" && c == nil:
		http.Error(w, fmt.Sprintf("unknown permission %q", req.GetPermission()), http.StatusBadRequest)
		return
	case req.GetAnywhere() && len(req.GetResource()) > 0:
		http.Error(w, "anywhere and resource can't be combined", http.StatusBadRequest)
		return
	}
	for key := range req.GetResource() {
		if !slices.Contains([]string{policy.ScopeChannel, policy.ScopeHandle, policy.ScopeTo, policy.ScopeTeam}, key) {
			http.Error(w, fmt.Sprintf("unknown scope key %q", key), http.StatusBadRequest)
			return
		}
	}

	stored, err := h.latestPolicy()
	if err != nil {
		policyFailed(w, "evaluate policy", err)
		return
	}
	pol, sum := stored.pol, policySHA(stored.raw)
	res := &policyv1.EvalPolicyResponse{Resource: req.GetResource()}
	if req.GetDraft().GetSource() != nil {
		d, err := h.draftFor(actor, req.GetDraft())
		if err != nil {
			policyFailed(w, "evaluate policy", err)
			return
		}
		if d.pol == nil {
			http.Error(w, "the draft is invalid: "+firstIssue(d.report), http.StatusBadRequest)
			return
		}
		pol, sum = d.pol, policySHA(d.raw)
	} else {
		res.Revision = proto.Int64(stored.version())
	}
	pol, err = h.deciding(pol, res.Revision != nil)
	if err != nil {
		policyFailed(w, "evaluate policy", err)
		return
	}
	people, err := h.people(pol)
	if err != nil {
		policyFailed(w, "evaluate policy", err)
		return
	}
	decide := func(s policy.Subject, c *policy.Capability) *policyv1.EvalDecision {
		return pol.Decide(s, c, req.GetResource(), req.GetAnywhere(), people).Proto()
	}
	if c != nil {
		res.Permission = c.Name
	}
	if principal != "" {
		s := people.Subject(principal)
		if c != nil {
			res.Decisions = []*policyv1.EvalDecision{decide(s, c)}
		} else {
			for i := range policy.Capabilities {
				res.Decisions = append(res.Decisions, decide(s, &policy.Capabilities[i]))
			}
		}
		writeWire(w, http.StatusOK, res)
		return
	}

	query := strings.ToLower(req.GetPrincipalQuery())
	keyed, _ := json.Marshal([]any{sum, res.Permission, req.GetResource(), req.GetAnywhere(), query})
	page := evalPage{For: policySHA(keyed)}
	if token := req.GetPageToken(); token != "" {
		raw, err := base64.RawURLEncoding.DecodeString(token)
		var given evalPage
		if err != nil || json.Unmarshal(raw, &given) != nil {
			http.Error(w, "invalid page_token", http.StatusBadRequest)
			return
		}
		if given.For != page.For {
			http.Error(w, "the policy or the query has changed; start the list again", http.StatusConflict)
			return
		}
		page.After = given.After
	}
	var all []*policyv1.EvalDecision
	for i := range people.list {
		if ident := &people.list[i]; !ident.IsDeactivated() && strings.Contains(strings.ToLower(ident.Username), query) {
			if d := decide(people.subject(ident), c); d.GetAllowed() {
				all = append(all, d)
			}
		}
	}
	if h.teams == nil || h.teams.Usable() != nil {
		for _, team := range pol.TeamsGranted(c) {
			if strings.Contains(strings.ToLower(team), query) {
				all = append(all, &policyv1.EvalDecision{Principal: team, Permission: c.Name, Allowed: true})
			}
		}
	}
	slices.SortFunc(all, func(a, b *policyv1.EvalDecision) int { return strings.Compare(a.GetPrincipal(), b.GetPrincipal()) })
	limit := evalPageDefault
	if n := req.GetLimit(); n > 0 {
		limit = int(min(n, evalPageMax))
	}
	res.Total = proto.Uint32(uint32(len(all)))
	for _, d := range all {
		if d.GetPrincipal() <= page.After {
			continue
		}
		if len(res.Decisions) == limit {
			page.After = res.Decisions[limit-1].GetPrincipal()
			token, _ := json.Marshal(page)
			res.NextPageToken = proto.String(base64.RawURLEncoding.EncodeToString(token))
			break
		}
		res.Decisions = append(res.Decisions, d)
	}
	writeWire(w, http.StatusOK, res)
}

// firstIssue describes what is wrong with a draft, on one line.
func firstIssue(report *policyv1.ValidationReport) string {
	for _, i := range report.GetIssues() {
		if i.GetSeverity() == "error" {
			if i.GetPath() == "" {
				return i.GetMessage()
			}
			return i.GetPath() + ": " + i.GetMessage()
		}
	}
	for _, t := range report.GetTests() {
		if !t.GetPassed() {
			return fmt.Sprintf("test %q failed: %s %s allowed=%t, want %t", t.GetTestName(), t.GetPrincipal(), t.GetPermission(), t.GetAllowed(), t.GetWantAllowed())
		}
	}
	return "invalid policy"
}

// --- GET /api/v1/policy/shared/revisions[?before=&limit=] ---

func (h *RESTHandler) handleSharedListRevisions(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r, policy.CapPolicyAdmin) == nil {
		return
	}
	number := func(key string, fallback int64) (int64, bool) {
		raw := r.URL.Query().Get(key)
		if raw == "" {
			return fallback, true
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		return n, err == nil && n > 0
	}
	before, okBefore := number("before", 0)
	limit, okLimit := number("limit", 50)
	if !okBefore || !okLimit {
		http.Error(w, "before and limit must be positive numbers", http.StatusBadRequest)
		return
	}
	limit = min(limit, 200)
	revs, err := h.store.ListPolicyRevisionsBefore(before, int(limit)+1)
	if err != nil {
		policyFailed(w, "list policy revisions", err)
		return
	}
	res := &policyv1.ListPolicyRevisionsResponse{}
	if len(revs) > int(limit) {
		revs = revs[:limit]
		res.NextBefore = proto.Int64(revs[limit-1].Version)
	}
	for i := range revs {
		res.Revisions = append(res.Revisions, protoRevision(&revs[i]))
	}
	writeWire(w, http.StatusOK, res)
}

// --- GET /api/v1/policy/shared/revisions/{revision} ---

func (h *RESTHandler) handleSharedGetRevision(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r, policy.CapPolicyAdmin) == nil {
		return
	}
	version, err := strconv.ParseInt(r.PathValue("revision"), 10, 64)
	if err != nil || version <= 0 {
		http.Error(w, "revision must be a positive number", http.StatusBadRequest)
		return
	}
	rev, err := h.store.GetPolicyRevision(version)
	if err != nil {
		policyFailed(w, "get policy revision", err)
		return
	}
	if rev == nil {
		http.Error(w, "policy revision not found", http.StatusNotFound)
		return
	}
	// An old revision may no longer be valid. Its source is still worth showing.
	snapshot := &policyv1.PolicySnapshot{Revision: protoRevision(rev), Hujson: rev.PolicyJSON}
	if pol, _, err := policy.ParseDraft([]byte(rev.PolicyJSON)); err == nil {
		if snapshot.Policy, err = pol.Shared(); err != nil {
			policyFailed(w, "get policy revision", err)
			return
		}
	}
	writeWire(w, http.StatusOK, &policyv1.GetPolicyRevisionResponse{Snapshot: snapshot})
}

// --- POST /api/v1/policy/shared/rollback ---

func (h *RESTHandler) handleSharedRollbackPolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPolicyBody)
	actor := h.requirePolicyAdmin(w, r, "roll back the policy")
	if actor == nil {
		return
	}
	var req policyv1.RollbackPolicyRequest
	if err := decodeKnownRequest(r.Body, &req); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.GetRevision() <= 0 {
		http.Error(w, "revision is required", http.StatusBadRequest)
		return
	}
	old, err := h.store.GetPolicyRevision(req.GetRevision())
	if err != nil {
		policyFailed(w, "roll back policy", err)
		return
	}
	if old == nil {
		http.Error(w, "policy revision not found", http.StatusNotFound)
		return
	}
	rev, report, err := h.savePolicy(actor, policySave{
		base: req.BaseRevision, note: req.GetNote(), rolledBackFrom: &old.Version,
		build: func(*storedPolicy) ([]byte, uint32, []policy.ValidationIssue, error) {
			return []byte(old.PolicyJSON), 0, nil, nil
		},
	})
	if err != nil {
		policyFailed(w, "roll back policy", err)
		return
	}
	res := &policyv1.RollbackPolicyResponse{Report: report}
	status := http.StatusUnprocessableEntity
	if rev != nil {
		res.Saved, res.Revision, status = true, protoRevision(rev), http.StatusOK
	}
	writeWire(w, status, res)
}
