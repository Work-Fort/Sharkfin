// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

// Setup grants for newly created teams, by the contract in
// workfort/common/v1/delegation_opt_in.proto. An administrator opts in once for a
// service and an operation. Sharkfin then issues the grant by itself for teams
// that Hive proves were created afterwards.

const (
	optInContract         = "workfort.common.v1.delegation_opt_in"
	setupGrantPageDefault = 100
	setupGrantPageMax     = 500
)

// setupGrantOperations can be opted in to. CapProvisionDelegate never can.
var setupGrantOperations = []string{policy.CapProvisionChannelPreview, policy.CapProvisionChannelCreate, policy.CapProvisionChannelArchive}

// --- Deciding a delegated call ---

func (c *provisionCall) grantKey() domain.SetupGrantKey {
	k := domain.SetupGrantKey{ServicePrincipal: c.caller.Username, Operation: provisionCapabilities[c.op]}
	if c.team != nil {
		k.TeamID = c.team.ID
	}
	return k
}

// hasGrantPath reports whether the caller has anything for the operation,
// whatever the team: a permission by hand, an active grant or an enabled rule.
func (c *provisionCall) hasGrantPath() (bool, error) {
	pol, s := c.h.policy.Current(), policy.Subject{Person: c.caller.Principal()}
	if pol.Holds(s, policy.CapProvisionDelegate, nil) || pol.Holds(s, provisionCapabilities[c.op], nil) {
		return true, nil
	}
	access, err := c.h.store.GetSetupGrantAccess(c.grantKey())
	if err != nil {
		return false, err
	}
	return access.AnyActive || (access.Rule != nil && access.Rule.State == domain.SetupRuleEnabled), nil
}

// hasManualGrant reports whether the policy lets the caller do it in the team.
func (c *provisionCall) hasManualGrant() bool {
	pol, s := c.h.policy.Current(), policy.Subject{Person: c.caller.Principal()}
	return pol.Holds(s, policy.CapProvisionDelegate, nil) || pol.HoldsInTeam(s, provisionCapabilities[c.op], c.team.ID)
}

// hasGrant reports whether the caller may do it in the team already.
func (c *provisionCall) hasGrant() (bool, error) {
	if c.hasManualGrant() {
		return true, nil
	}
	access, err := c.h.store.GetSetupGrantAccess(c.grantKey())
	return err == nil && access.GrantState == domain.SetupGrantActive, err
}

// authorizeDelegation checks that the service may act in the team, and issues a
// setup grant when a rule allows it. Call it last, when the person's own rights
// are checked: a call that is refused must not issue one. checkRights checks
// those again after the directory was read again; nil if there are none.
func (c *provisionCall) authorizeDelegation(checkRights func() error) error {
	if c.hasManualGrant() {
		return nil
	}
	key := c.grantKey()
	access, err := c.h.store.GetSetupGrantAccess(key)
	switch {
	case err != nil:
		return err
	case access.GrantState == domain.SetupGrantActive:
		return nil
	case access.GrantState != "", access.Rule == nil, access.Rule.State != domain.SetupRuleEnabled:
		return errDelegationDenied
	}

	proof := &teams.Proof{Cutoff: access.Rule.Cutoff, TeamID: key.TeamID, Checkpoint: func(seq uint64) (*teams.Checkpoint, error) {
		return c.h.teams.ReadCheckpoint(c.ctx, seq)
	}}
	outcome, why := teams.NotProven, ""
	for attempt := range 2 {
		if attempt > 0 || c.history == nil {
			if err := c.readDirectory(); err != nil {
				return err
			}
			// Another read may have replaced this one meanwhile, so ask it itself.
			if !c.history.HasTeam(key.TeamID) {
				return provisionUnavailable("The directory doesn't have the team now.")
			}
			if checkRights != nil {
				if err := checkRights(); err != nil {
					return err
				}
			}
		}
		if outcome, why = proof.Check(c.history); outcome != teams.ReadAgain {
			break
		}
	}
	switch outcome {
	case teams.Proven:
		ok, err := c.h.store.IssueSetupGrant(key, proof.Cutoff, time.Now())
		if err != nil {
			return err
		}
		if !ok {
			return errDelegationDenied
		}
		c.audit("setup grant issued", "operation", key.Operation, "rule_revision", access.Rule.Revision)
		return nil
	case teams.Unreadable, teams.ReadAgain:
		return provisionUnavailable("The team directory can't be read now.")
	case teams.Changed:
		done, err := c.h.store.SuspendSetupGrantRule(key.ServicePrincipal, key.Operation, proof.Cutoff, why, time.Now())
		if err != nil {
			return err
		}
		if done {
			log.Warn("audit: setup grants", "op", "suspend", "service", key.ServicePrincipal, "operation", key.Operation, "reason", why)
		}
	}
	return errDelegationDenied
}

// --- Managing rules and grants ---

var (
	setupRuleStates = map[string]commonv1.SetupGrantRuleState{
		domain.SetupRuleEnabled:   commonv1.SetupGrantRuleState_SETUP_GRANT_RULE_STATE_ENABLED,
		domain.SetupRuleDisabled:  commonv1.SetupGrantRuleState_SETUP_GRANT_RULE_STATE_DISABLED,
		domain.SetupRuleSuspended: commonv1.SetupGrantRuleState_SETUP_GRANT_RULE_STATE_SUSPENDED,
	}
	setupSuspensions = map[string]commonv1.SetupGrantSuspensionReason{
		domain.SuspendedEpochChanged:     commonv1.SetupGrantSuspensionReason_SETUP_GRANT_SUSPENSION_REASON_EPOCH_CHANGED,
		domain.SuspendedHistoryRegressed: commonv1.SetupGrantSuspensionReason_SETUP_GRANT_SUSPENSION_REASON_HISTORY_REGRESSED,
		domain.SuspendedHistoryMismatch:  commonv1.SetupGrantSuspensionReason_SETUP_GRANT_SUSPENSION_REASON_HISTORY_MISMATCH,
	}
	setupGrantStates = map[string]commonv1.SetupGrantState{
		domain.SetupGrantActive:  commonv1.SetupGrantState_SETUP_GRANT_STATE_ACTIVE,
		domain.SetupGrantRevoked: commonv1.SetupGrantState_SETUP_GRANT_STATE_REVOKED,
	}
)

func protoSetupActor(a domain.SetupGrantActor) *commonv1.ActorRef {
	if a == (domain.SetupGrantActor{}) {
		return nil
	}
	return &commonv1.ActorRef{Id: a.ID, Username: a.Username, Kind: a.Kind}
}

func protoSetupRules(rules []domain.SetupGrantRule) []*commonv1.SetupGrantRule {
	out := make([]*commonv1.SetupGrantRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, &commonv1.SetupGrantRule{
			ServicePrincipal: r.ServicePrincipal, Operation: r.Operation, State: setupRuleStates[r.State],
			Cutoff: &commonv1.SetupGrantCutoff{
				DirectoryEpoch: r.Cutoff.DirectoryEpoch, OptInAfterSeq: proto.Uint64(uint64(r.Cutoff.OptInAfterSeq)), CutoffDigest: r.Cutoff.CutoffDigest,
			},
			SuspensionReason: setupSuspensions[r.SuspensionReason], Revision: r.Revision,
			UpdatedBy: protoSetupActor(r.UpdatedBy), UpdatedAt: timestamppb.New(r.UpdatedAt), ActiveGrantCount: uint32(r.ActiveGrants),
		})
	}
	return out
}

func protoSetupGrant(g *domain.SetupGrant) *commonv1.SetupGrant {
	out := &commonv1.SetupGrant{
		ServicePrincipal: g.ServicePrincipal, Operation: g.Operation, TeamId: g.TeamID, State: setupGrantStates[g.State],
		RuleRevision: g.RuleRevision, IssuedAt: timestamppb.New(g.IssuedAt), RevokedBy: protoSetupActor(g.RevokedBy),
	}
	if g.RevokedAt != nil {
		out.RevokedAt = timestamppb.New(*g.RevokedAt)
	}
	return out
}

// requireSetupGrantAdmin returns the caller if they are a policy administrator. A
// delegated administrator isn't enough. Otherwise it writes the refusal.
func (h *RESTHandler) requireSetupGrantAdmin(w http.ResponseWriter, r *http.Request) *domain.SetupGrantActor {
	_, ident := h.callerIdentity(w, r)
	if ident == nil {
		return nil
	}
	if ident.External || !h.requirePermission(w, ident, policy.CapPolicyAdmin) {
		if ident.External {
			http.Error(w, "permission denied: "+policy.CapPolicyAdmin, http.StatusForbidden)
		}
		return nil
	}
	return &domain.SetupGrantActor{ID: ident.ID, Username: ident.Username, Kind: ident.Type}
}

func literalName(s string) bool { return s != "" && !strings.ContainsAny(s, "*?[] \t\r\n") }

// checkSetupNames refuses anything but the exact name of a caller and of
// operations. A group, type or team entry of the policy is no caller.
func checkSetupNames(principal string, operations []string) string {
	switch {
	case !literalName(principal) || strings.Contains(principal, ":"):
		return "service_principal must be the exact name of one service"
	case len(operations) == 0:
		return "operations is required"
	}
	for _, op := range operations {
		if !slices.Contains(setupGrantOperations, op) {
			return "unknown operation " + strconv.Quote(op)
		}
	}
	return ""
}

// setupGrantsFailed answers err: 409 and 503 with a ProvisioningError.
func setupGrantsFailed(w http.ResponseWriter, what string, err error) {
	var refused *provisionError
	switch {
	case errors.Is(err, domain.ErrSetupRevisionStale):
		err = provisionConflict(commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_POLICY_REVISION_STALE, "The rules changed. Load them again.")
	case errors.Is(err, domain.ErrSetupKeyConflict):
		err = provisionConflict(commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_IDEMPOTENCY_CONFLICT, "The idempotency key was used for a different request.")
	}
	if errors.As(err, &refused) {
		writeWire(w, refused.status, &commonv1.ProvisioningError{Code: refused.code, Message: refused.message})
		return
	}
	policyFailed(w, what, err)
}

// setupRequestHash identifies a request, with its kind.
func setupRequestHash(req proto.Message) (string, error) {
	b, err := wire.Marshal(req)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append([]byte(req.ProtoReflect().Descriptor().Name()+"\n"), b...))
	return hex.EncodeToString(sum[:]), nil
}

// --- GET /api/v1/policy/setup-grants/rules ---

func (h *RESTHandler) handleListSetupRules(w http.ResponseWriter, r *http.Request) {
	if h.requireSetupGrantAdmin(w, r) == nil {
		return
	}
	rules, revision, err := h.store.ListSetupGrantRules()
	if err != nil {
		policyFailed(w, "list setup grant rules", err)
		return
	}
	writeWire(w, http.StatusOK, &commonv1.ListSetupGrantRulesResponse{Rules: protoSetupRules(rules), Operations: setupGrantOperations, Revision: &revision})
}

// setupChangeRequest is what enabling and disabling have in common.
type setupChangeRequest interface {
	proto.Message
	GetIdempotencyKey() string
	GetServicePrincipal() string
	GetOperations() []string
	GetNote() string
}

// changeSetupRules checks a decoded request and saves it. cutoff is for enabling.
func (h *RESTHandler) changeSetupRules(admin *domain.SetupGrantActor, req setupChangeRequest, base *int64, cutoff func() (*domain.SetupGrantCutoff, error), answer func([]domain.SetupGrantRule, int64) proto.Message) (string, error) {
	hash, err := setupRequestHash(req)
	if err != nil {
		return "", err
	}
	// A request that was saved needs neither Hive nor the current revision.
	if saved, err := h.store.GetSetupGrantReplay(admin.ID, req.GetIdempotencyKey(), hash); err != nil || saved != "" {
		return saved, err
	}
	change := domain.SetupGrantChange{
		Admin: *admin, Key: req.GetIdempotencyKey(), RequestHash: hash, ServicePrincipal: req.GetServicePrincipal(), Operations: req.GetOperations(),
		BaseRevision: base, Enable: cutoff != nil, At: time.Now(),
		Response: func(rules []domain.SetupGrantRule, revision int64) (string, error) {
			b, err := wire.Marshal(answer(rules, revision))
			return string(b), err
		},
	}
	if cutoff != nil {
		if change.Cutoff, err = cutoff(); err != nil {
			return "", err
		}
	}
	body, err := h.store.ChangeSetupGrantRules(change)
	if err != nil {
		return "", err
	}
	op := "disable"
	if change.Enable {
		op = "enable"
	}
	log.Info("audit: setup grants", "op", op, "admin", admin.Username, "service", change.ServicePrincipal, "operations", change.Operations, "note", req.GetNote())
	return body, nil
}

// checkSetupChange returns what is wrong with a request, or "".
func checkSetupChange(req setupChangeRequest) string {
	if key := req.GetIdempotencyKey(); key == "" || utf8.RuneCountInString(key) > maxIdempotencyKeyLen {
		return "idempotency_key is required and has at most " + strconv.Itoa(maxIdempotencyKeyLen) + " characters"
	}
	return checkSetupNames(req.GetServicePrincipal(), req.GetOperations())
}

func writeSetupChange(w http.ResponseWriter, body string, err error) {
	if err != nil {
		setupGrantsFailed(w, "change setup grant rules", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(body))
}

// --- POST /api/v1/policy/setup-grants/rules/enable ---

func (h *RESTHandler) handleEnableSetupRules(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPolicyBody)
	admin := h.requireSetupGrantAdmin(w, r)
	if admin == nil {
		return
	}
	var req commonv1.EnableSetupGrantsRequest
	if err := decodeKnownRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	wrong := checkSetupChange(&req)
	if wrong == "" && req.BaseRevision == nil {
		wrong = "base_revision is required"
	}
	if wrong != "" {
		http.Error(w, wrong, http.StatusBadRequest)
		return
	}
	cutoff := func() (*domain.SetupGrantCutoff, error) {
		rules, revision, err := h.store.ListSetupGrantRules()
		if err != nil {
			return nil, err
		}
		if req.GetBaseRevision() != revision {
			return nil, domain.ErrSetupRevisionStale
		}
		if !slices.ContainsFunc(req.Operations, func(op string) bool {
			return !slices.ContainsFunc(rules, func(rule domain.SetupGrantRule) bool {
				return rule.ServicePrincipal == req.ServicePrincipal && rule.Operation == op && rule.State == domain.SetupRuleEnabled
			})
		}) {
			return nil, nil // all are on, and keep their cutoffs
		}
		history, err := h.teams.ReadHistory(r.Context())
		if err != nil || !history.Complete {
			log.Warn("setup grants: Hive's team history can't be read", "err", err)
			return nil, provisionUnavailable("Hive's team history can't be read now.")
		}
		return &domain.SetupGrantCutoff{DirectoryEpoch: history.Epoch, OptInAfterSeq: int64(history.Watermark), CutoffDigest: history.Digest}, nil
	}
	body, err := h.changeSetupRules(admin, &req, req.BaseRevision, cutoff, func(rules []domain.SetupGrantRule, revision int64) proto.Message {
		return &commonv1.EnableSetupGrantsResponse{Rules: protoSetupRules(rules), Revision: revision}
	})
	writeSetupChange(w, body, err)
}

// --- POST /api/v1/policy/setup-grants/rules/disable ---

func (h *RESTHandler) handleDisableSetupRules(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPolicyBody)
	admin := h.requireSetupGrantAdmin(w, r)
	if admin == nil {
		return
	}
	var req commonv1.DisableSetupGrantsRequest
	if err := decodeKnownRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if wrong := checkSetupChange(&req); wrong != "" {
		http.Error(w, wrong, http.StatusBadRequest)
		return
	}
	body, err := h.changeSetupRules(admin, &req, req.BaseRevision, nil, func(rules []domain.SetupGrantRule, revision int64) proto.Message {
		return &commonv1.DisableSetupGrantsResponse{Rules: protoSetupRules(rules), Revision: revision}
	})
	writeSetupChange(w, body, err)
}

// --- GET /api/v1/policy/setup-grants/grants ---

func (h *RESTHandler) handleListSetupGrants(w http.ResponseWriter, r *http.Request) {
	if h.requireSetupGrantAdmin(w, r) == nil {
		return
	}
	q := r.URL.Query()
	filter := domain.SetupGrantFilter{
		SetupGrantKey: domain.SetupGrantKey{ServicePrincipal: q.Get("service_principal"), Operation: q.Get("operation"), TeamID: q.Get("team_id")},
		Limit:         setupGrantPageDefault,
	}
	var err error
	if v := q.Get("include_revoked"); v != "" {
		if filter.IncludeRevoked, err = strconv.ParseBool(v); err != nil {
			http.Error(w, "include_revoked must be true or false", http.StatusBadRequest)
			return
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			http.Error(w, "invalid limit", http.StatusBadRequest)
			return
		}
		if n > 0 {
			filter.Limit = int(min(n, setupGrantPageMax))
		}
	}
	if v := q.Get("page_token"); v != "" {
		var after [3]string
		raw, err := base64.RawURLEncoding.DecodeString(v)
		if err != nil || json.Unmarshal(raw, &after) != nil {
			http.Error(w, "invalid page_token", http.StatusBadRequest)
			return
		}
		filter.After = &domain.SetupGrantKey{ServicePrincipal: after[0], Operation: after[1], TeamID: after[2]}
	}
	limit := filter.Limit
	filter.Limit++ // one more tells whether there is a next page
	grants, err := h.store.ListSetupGrants(filter)
	if err != nil {
		policyFailed(w, "list setup grants", err)
		return
	}
	res := &commonv1.ListSetupGrantsResponse{}
	if len(grants) > limit {
		grants = grants[:limit]
		last := grants[limit-1]
		raw, _ := json.Marshal([3]string{last.ServicePrincipal, last.Operation, last.TeamID}) // strings always encode
		res.NextPageToken = base64.RawURLEncoding.EncodeToString(raw)
	}
	for i := range grants {
		res.Grants = append(res.Grants, protoSetupGrant(&grants[i]))
	}
	writeWire(w, http.StatusOK, res)
}

// --- POST /api/v1/policy/setup-grants/grants/revoke ---

func (h *RESTHandler) handleRevokeSetupGrant(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPolicyBody)
	admin := h.requireSetupGrantAdmin(w, r)
	if admin == nil {
		return
	}
	var req commonv1.RevokeSetupGrantRequest
	if err := decodeKnownRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	wrong := checkSetupNames(req.GetServicePrincipal(), []string{req.GetOperation()})
	if wrong == "" && !literalName(req.GetTeamId()) {
		wrong = "team_id must be the ID of one team"
	}
	if wrong != "" {
		http.Error(w, wrong, http.StatusBadRequest)
		return
	}
	grant, err := h.store.RevokeSetupGrant(domain.SetupGrantKey{ServicePrincipal: req.GetServicePrincipal(), Operation: req.GetOperation(), TeamID: req.GetTeamId()}, *admin, time.Now())
	if errors.Is(err, domain.ErrSetupGrantNotFound) {
		http.Error(w, "no such grant was issued", http.StatusNotFound)
		return
	}
	if err != nil {
		policyFailed(w, "revoke setup grant", err)
		return
	}
	log.Info("audit: setup grants", "op", "revoke", "admin", admin.Username, "service", grant.ServicePrincipal, "operation", grant.Operation, "team", grant.TeamID, "note", req.GetNote())
	writeWire(w, http.StatusOK, &commonv1.RevokeSetupGrantResponse{Grant: protoSetupGrant(grant)})
}

// --- POST /api/v1/policy/setup-grants/grants/bulk-revoke ---

func (h *RESTHandler) handleBulkRevokeSetupGrants(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPolicyBody)
	admin := h.requireSetupGrantAdmin(w, r)
	if admin == nil {
		return
	}
	var req commonv1.BulkRevokeSetupGrantsRequest
	if err := decodeKnownRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	wrong := checkSetupNames(req.GetServicePrincipal(), req.GetOperations())
	switch {
	case wrong != "":
	case req.GetAllTeams() == (len(req.GetTeamIds()) > 0):
		wrong = "set either team_ids or all_teams"
	case slices.ContainsFunc(req.GetTeamIds(), func(id string) bool { return !literalName(id) }):
		wrong = "team_ids must be the IDs of teams"
	}
	if wrong != "" {
		http.Error(w, wrong, http.StatusBadRequest)
		return
	}
	n, err := h.store.RevokeSetupGrants(domain.SetupGrantRevocation{
		ServicePrincipal: req.GetServicePrincipal(), Operations: req.GetOperations(), TeamIDs: req.GetTeamIds(), AllTeams: req.GetAllTeams(), By: *admin, At: time.Now(),
	})
	if err != nil {
		policyFailed(w, "revoke setup grants", err)
		return
	}
	log.Info("audit: setup grants", "op", "bulk revoke", "admin", admin.Username, "service", req.GetServicePrincipal(), "operations", req.GetOperations(),
		"teams", req.GetTeamIds(), "all_teams", req.GetAllTeams(), "revoked", n, "note", req.GetNote())
	writeWire(w, http.StatusOK, &commonv1.BulkRevokeSetupGrantsResponse{RevokedCount: uint32(n)})
}
