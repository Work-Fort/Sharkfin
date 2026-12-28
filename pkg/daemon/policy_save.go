// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	policyv1 "github.com/Work-Fort/Proto/gen/go/workfort/policy/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// policyPeople answers what decisions need to know of the stored people and
// channels. It reads the people once, so use a new one for each request.
type policyPeople struct {
	h      *RESTHandler
	pol    *policy.Policy
	idents map[string]*domain.Identity
	list   []domain.Identity
	groups map[string][]string // of current sign-ins, by identity ID
	scopes map[string][]string // of API keys, by username
	roles  bool                // the stored administrative roles count too
}

// people loads the stored people for decisions under pol.
func (h *RESTHandler) people(pol *policy.Policy) (*policyPeople, error) {
	list, err := h.store.ListIdentities()
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}
	groups, err := h.store.ListSessionGroups(time.Now())
	if err != nil {
		return nil, fmt.Errorf("list session groups: %w", err)
	}
	scopes, err := activeKeyScopes(h.store, time.Now().Unix)
	if err != nil {
		return nil, err
	}
	p := &policyPeople{h: h, pol: pol, idents: map[string]*domain.Identity{}, list: list, groups: groups, scopes: scopes, roles: !h.policy.Unified()}
	for i := range list {
		p.idents[list[i].Username] = &list[i]
	}
	return p, nil
}

// under is the same people under another policy, by that policy alone.
func (p *policyPeople) under(pol *policy.Policy) *policyPeople {
	cp := *p
	cp.pol, cp.roles = pol, false
	return &cp
}

func (p *policyPeople) subject(ident *domain.Identity) policy.Subject {
	s := policy.Subject{Person: targetPerson(*ident)}
	s.TokenGroups, s.Granted = p.groups[ident.ID], slices.Clone(p.scopes[ident.Username])
	if p.h.bootstrap.MatchesStored(ident) {
		s.Granted = append(s.Granted, domain.RoleSuperAdmin)
	}
	if p.roles && ((ident.Role == domain.RoleSuperAdmin && !ident.External) || ident.Role == domain.RoleAdmin) {
		s.Granted = append(s.Granted, ident.Role)
	}
	role := p.pol.ResolvedRole(s.Person, ident.Type)
	if role == domain.RoleSuperAdmin || role == domain.RoleAdmin {
		return s
	}
	other := *ident
	if other.Role == domain.RoleSuperAdmin || other.Role == domain.RoleAdmin {
		other.Role = role
	}
	s.Kind = subjectKind(&other)
	return s
}

func (p *policyPeople) Subject(name string) policy.Subject {
	if ident := p.idents[name]; ident != nil {
		return p.subject(ident)
	}
	s := policy.Subject{Person: policy.Person{Subject: name, Username: name, External: p.h.actors.external.Has(name)}}
	if !s.External && p.h.bootstrap.Matches(name, name) {
		s.Granted = []string{domain.RoleSuperAdmin}
	}
	return s
}

func (p *policyPeople) Channel(ref string) (policy.ChannelInfo, bool) {
	ch, err := p.h.store.GetChannelByRef(ref)
	if err != nil || ch.Type != "channel" {
		return policy.ChannelInfo{}, false
	}
	return policy.ChannelInfo{UUID: ch.UUID, Name: ch.Name, Public: ch.Public, Audience: ch.Audience, AudienceTeamID: ch.AudienceTeamID}, true
}

func (p *policyPeople) IsMember(info policy.ChannelInfo, name string) bool {
	ident := p.idents[name]
	if ident == nil {
		return false
	}
	ref := info.UUID
	if ref == "" {
		ref = info.Name
	}
	ch, err := p.h.store.GetChannelByRef(ref)
	if err != nil {
		return false
	}
	ok, err := p.h.store.IsChannelMember(ch.ID, ident.ID)
	return err == nil && ok
}

// rolePermissions returns the database roles as rules can express them.
func (h *RESTHandler) roleRules() ([]policy.Rule, error) {
	roles, err := h.store.ListRoles()
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}
	idents, err := h.store.ListIdentities()
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}
	in := make([]policy.RolePermissions, 0, len(roles))
	for _, r := range roles {
		perms, err := h.store.GetRolePermissions(r.Name)
		if err != nil {
			return nil, fmt.Errorf("get permissions of %s: %w", r.Name, err)
		}
		rp := policy.RolePermissions{Role: r.Name, Permissions: perms}
		for _, i := range idents {
			if i.Role == r.Name {
				rp.Holders = append(rp.Holders, i.Username)
			}
		}
		in = append(in, rp)
	}
	return policy.RulesFromRoles(in), nil
}

// storedPolicy is the document that a save replaces.
type storedPolicy struct {
	pol *policy.Policy // never nil
	raw []byte
	rev *domain.PolicyRevision // nil for a policy file, and before the first save
	// builtIn marks the default roles, shown while no policy was ever saved.
	builtIn bool
}

func (s *storedPolicy) version() int64 {
	if s.rev == nil {
		return 0
	}
	return s.rev.Version
}

func (s *storedPolicy) revision() *policyv1.PolicyRevision {
	if s.rev == nil {
		return &policyv1.PolicyRevision{Sha256: policySHA(s.raw)}
	}
	return protoRevision(s.rev)
}

func policySHA(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// latestPolicy returns the policy in use. The built-in roles stand in only when
// no policy was ever saved: a saved one that doesn't parse is an error.
func (h *RESTHandler) latestPolicy() (*storedPolicy, error) {
	if h.policy.Path() != "" {
		raw := h.policy.Raw()
		pol, err := policy.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("policy file: %w", err)
		}
		return &storedPolicy{pol: h.bind(pol), raw: raw}, nil
	}
	return h.savedPolicy()
}

// savedPolicy is latestPolicy without regard to a policy file.
func (h *RESTHandler) savedPolicy() (*storedPolicy, error) {
	rev, err := h.store.GetLatestPolicyRevision()
	if err != nil {
		return nil, fmt.Errorf("get latest policy revision: %w", err)
	}
	if rev != nil {
		pol, err := policy.Parse([]byte(rev.PolicyJSON))
		if err != nil {
			return nil, fmt.Errorf("saved policy revision %d is invalid: %w", rev.Version, err)
		}
		return &storedPolicy{pol: h.bind(pol), raw: []byte(rev.PolicyJSON), rev: rev}, nil
	}
	rules, err := h.roleRules()
	if err != nil {
		return nil, err
	}
	raw, err := json.MarshalIndent(map[string]any{"sharkfin": rules}, "", "  ")
	if err != nil {
		return nil, err
	}
	pol, err := policy.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("built-in roles: %w", err)
	}
	return &storedPolicy{pol: h.bind(pol), raw: raw, builtIn: true}, nil
}

func (h *RESTHandler) bind(pol *policy.Policy) *policy.Policy {
	if h.teams != nil {
		return pol.WithTeams(h.teams)
	}
	return pol
}

// deciding returns pol with the rules that decide about role permissions: its
// own, or those of the database roles while it has none and isn't activated.
func (h *RESTHandler) deciding(pol *policy.Policy, current bool) (*policy.Policy, error) {
	if h.policy.Unified() || (!current && len(pol.Rules) > 0) {
		return pol, nil
	}
	rules, err := h.roleRules()
	if err != nil {
		return nil, err
	}
	return pol.WithRules(rules), nil
}

// policyDraft is a document somebody wants to save, checked.
type policyDraft struct {
	pol    *policy.Policy // nil when the document can't be read
	raw    []byte
	report *policyv1.ValidationReport
	// refused is why a delegated admin may not save it.
	refused error
	// invalid means that nobody may save it.
	invalid bool
}

func (d *policyDraft) fail(code, where string, err error) {
	d.report.Valid = false
	d.report.Issues = append(d.report.Issues, &policyv1.ValidationIssue{Severity: "error", Code: code, Path: where, Message: err.Error()})
}

// sharedDraft turns the draft of the shared API into a document.
func sharedDraft(base *storedPolicy, draft *policyv1.PolicyDraft) ([]byte, uint32, []policy.ValidationIssue, error) {
	if s, ok := draft.GetSource().(*policyv1.PolicyDraft_Policy); ok {
		return base.pol.ApplyShared(base.raw, s.Policy)
	}
	return []byte(draft.GetHujson()), 0, nil, nil
}

// checkDraft validates a document that would replace base, runs its tests and
// compares it with base for a delegated admin. Every way to save uses it.
func (h *RESTHandler) checkDraft(actor *domain.Identity, super bool, base *storedPolicy, raw []byte) (*policyDraft, error) {
	d := &policyDraft{raw: raw, report: &policyv1.ValidationReport{Valid: true}}
	pol, issues, err := policy.ParseDraft(raw)
	if err != nil {
		d.fail("syntax", "", err)
		return d, nil
	}
	pol = h.bind(pol)
	d.report.Issues = policy.IssuesProto(issues)
	d.report.Valid = !policy.HasErrors(issues)
	if !d.report.Valid {
		if !super {
			if d.refused = policy.CheckProtectedGrants(base.pol, pol); d.refused != nil {
				d.fail("policy_admin_required", "", d.refused)
			}
		}
		return d, nil
	}
	d.pol = pol
	if err := h.checkSavable(pol, base.pol, h.policy.Current()); err != nil {
		d.fail("invalid_pattern", "", err)
	}

	people, err := h.people(pol)
	if err != nil {
		return nil, err
	}
	if h.policy.Unified() {
		if len(pol.Rules) == 0 {
			d.fail("invalid_document", "sharkfin", policy.ErrNoRules)
		} else if super && !pol.Holds(people.Subject(actor.Username), policy.CapPolicyAdmin, nil) {
			d.fail("lockout", "", errors.New("this would take policy:admin away from you; another super admin has to do that"))
		}
	}
	d.invalid = !d.report.Valid
	if !super {
		ctx, err := h.delegatedContext(people, base.pol, pol)
		if err != nil {
			return nil, err
		}
		before := base.pol
		if base.builtIn {
			before = nil
		}
		if d.refused = policy.CheckDelegated(before, base.raw, pol, raw, ctx); d.refused != nil {
			d.fail("policy_admin_required", "", d.refused)
		}
	}

	tested, err := h.deciding(pol, false)
	if err != nil {
		return nil, err
	}
	people.pol = tested
	results, passed := tested.RunAssertions(people)
	d.report.Tests = policy.AssertionsProto(results)
	d.report.Valid = d.report.Valid && passed
	return d, nil
}

// delegatedContext gathers who is an administrator, and which handles are taken.
func (h *RESTHandler) delegatedContext(people *policyPeople, before, after *policy.Policy) (policy.DelegatedContext, error) {
	ctx := policy.DelegatedContext{Channel: people.Channel, TeamsKnown: h.teams != nil && h.teams.Usable() == nil}
	admins := map[string]bool{}
	for i := range people.list {
		ident := &people.list[i]
		who := targetPerson(*ident)
		who.TokenGroups, who.Granted = people.groups[ident.ID], people.scopes[ident.Username]
		ctx.People = append(ctx.People, who)
		privileged, err := isPrivilegedIdentity(h.store, h.bootstrap, h.policy, ident)
		if err != nil {
			return ctx, err
		}
		if privileged || before.IsAdmin(who) || after.IsAdmin(who) {
			ctx.Admins = append(ctx.Admins, who)
			admins[ident.AuthID], admins[ident.Username] = true, true
		}
	}
	ctx.IsAdmin = func(entry string) bool {
		who := policy.Person{Subject: entry, Username: entry}
		return admins[entry] || before.IsAdmin(who) || after.IsAdmin(who) || h.bootstrap.Matches(entry, entry)
	}
	groups, err := h.store.ListMentionGroups()
	if err != nil {
		return ctx, fmt.Errorf("list handles: %w", err)
	}
	ctx.HandleTaken = func(handle string) bool {
		return people.idents[handle] != nil || h.teams.HandleTeam(handle) != nil ||
			slices.ContainsFunc(groups, func(g domain.MentionGroup) bool { return strings.EqualFold(g.Slug, handle) })
	}
	return ctx, nil
}

// policySaveError is a refused save, with text that is safe to show.
type policySaveError struct {
	status int
	reason string
}

func (e *policySaveError) Error() string { return e.reason }

const msgPolicyFile = "policy is managed by --policy-file; import to DB and omit --policy-file to enable live DB policy edits"

type policySave struct {
	base           *int64
	note           string
	rolledBackFrom *int64
	// importing saves next to a policy file, which stays in use.
	importing bool
	// build makes the document to save from the one it replaces.
	build func(base *storedPolicy) (raw []byte, commentsDropped uint32, issues []policy.ValidationIssue, err error)
}

func (h *RESTHandler) isPolicyAdmin(actor *domain.Identity) (bool, error) {
	return authorizer{h.store, h.policy}.Has(actor.Username, policy.CapPolicyAdmin)
}

// savePolicy checks and saves a policy and puts it to use. Every route that
// saves goes through here, so that they can't apply different rules. The
// revision is nil when the report has errors.
func (h *RESTHandler) savePolicy(actor *domain.Identity, in policySave) (*domain.PolicyRevision, *policyv1.ValidationReport, error) {
	if h.policy.Path() != "" && !in.importing {
		return nil, nil, &policySaveError{http.StatusForbidden, msgPolicyFile}
	}
	h.policyMu.Lock()
	defer h.policyMu.Unlock()

	base, err := h.savedPolicy()
	if err == nil && base.builtIn && h.policy.Path() != "" {
		base, err = h.latestPolicy() // the first import replaces the file
	}
	if err != nil {
		return nil, nil, err
	}
	if in.base != nil && *in.base != base.version() {
		return nil, nil, &policySaveError{http.StatusConflict, fmt.Sprintf("the policy has changed: base_revision is %d, the current revision is %d", *in.base, base.version())}
	}
	super, err := h.isPolicyAdmin(actor)
	if err != nil {
		return nil, nil, err
	}
	raw, dropped, issues, err := in.build(base)
	if err != nil {
		return nil, nil, err
	}
	if policy.HasErrors(issues) {
		return nil, &policyv1.ValidationReport{Issues: policy.IssuesProto(issues)}, nil
	}
	d, err := h.checkDraft(actor, super, base, raw)
	if err != nil {
		return nil, nil, err
	}
	d.report.CommentsDropped = dropped
	if d.refused != nil && !d.invalid {
		return nil, d.report, &policySaveError{http.StatusForbidden, "forbidden: " + d.refused.Error()}
	}
	if !d.report.GetValid() {
		return nil, d.report, nil
	}
	rev, err := h.store.SavePolicyRevisionAt(domain.NewPolicyRevision{
		PolicyJSON: string(raw), UpdatedBy: actor.Username, Note: strings.TrimSpace(in.note), Latest: base.version(), RolledBackFrom: in.rolledBackFrom,
	})
	if errors.Is(err, domain.ErrPolicyRevisionStale) {
		return nil, nil, &policySaveError{http.StatusConflict, err.Error()}
	}
	if err != nil {
		return nil, nil, err
	}
	if h.policy != nil && h.policy.Path() == "" {
		h.policy.SetPolicy(d.pol, raw)
		if h.policy.Unified() {
			h.applyRoles()
		}
	}
	return rev, d.report, nil
}

// applyRoles brings stored roles and connected clients in line with the
// activated policy. A failure is logged only: the next sign-in corrects it.
func (h *RESTHandler) applyRoles() {
	scopes, err := activeKeyScopes(h.store, time.Now().Unix)
	if err != nil {
		log.Error("policy: read API key scopes", "err", err)
		return
	}
	changed, err := projectRoles(h.store, h.policy.Current(), h.bootstrap, scopes)
	if err != nil {
		log.Error("policy: update roles", "err", err)
	}
	if h.hub == nil {
		return
	}
	// A connection keeps the groups it signed in with, so these start again.
	h.hub.disconnect(changed)
	h.hub.broadcastCapabilities(authorizer{h.store, h.policy}, h.flow != nil)
}

// disconnect closes the WebSocket connections of some users.
func (h *Hub) disconnect(usernames []string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, name := range usernames {
		for client := range h.clients[name] {
			if client.disconnect != nil {
				client.disconnect()
			}
		}
	}
}

// broadcastCapabilities tells every connected client what it may do now.
func (h *Hub) broadcastCapabilities(az authorizer, agentControl bool) {
	h.mu.RLock()
	clients := make(map[string][]*WSClient, len(h.clients))
	for name, conns := range h.clients {
		for client := range conns {
			clients[name] = append(clients[name], client)
		}
	}
	h.mu.RUnlock()
	for name, conns := range clients {
		perms, err := az.Permissions(name)
		if err != nil {
			log.Warn("policy: read permissions for connected client", "user", name, "err", err)
			continue
		}
		for _, client := range conns {
			own := perms
			if !agentControl || !client.person {
				own = withoutAgentControl(slices.Clone(perms))
			}
			h.sendTo(client, marshalEvent("capabilities", capabilitiesChanged(own)))
		}
	}
}

// sendTo sends to one client if it is still connected.
func (h *Hub) sendTo(client *WSClient, data []byte) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if _, ok := h.clients[client.username][client]; !ok {
		return
	}
	select {
	case client.send <- data:
	default:
		h.metrics.RecordWSDrop()
	}
}
