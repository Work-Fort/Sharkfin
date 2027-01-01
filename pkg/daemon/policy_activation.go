// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Until an admin activates the policy's rules, the database roles decide
// about role permissions. These endpoints show what would change for every
// identity, and switch. They are Sharkfin's own and have no Proto types.

// policyActivationReport compares everyone's rights now with those after
// activation.
type policyActivationReport struct {
	Active bool `json:"active"`
	// CanActivate is false for the reason in Blocked.
	CanActivate bool   `json:"can_activate"`
	Blocked     string `json:"blocked,omitempty"`
	Revision    int64  `json:"revision"`
	// ReportSHA256 is what an activation has to quote.
	ReportSHA256 string `json:"report_sha256"`
	// ProposedRules are saved on activation when the policy has no rules yet.
	ProposedRules []policy.Rule      `json:"proposed_rules"`
	Compared      int                `json:"identities_compared"`
	Differences   []rightsDifference `json:"differences"`
	// DatabaseOnly lists who is an administrator or has a protected right only
	// through a database role, so not through the policy.
	DatabaseOnly []databaseOnlyRight `json:"database_only"`
}

type rightsDifference struct {
	Username    string   `json:"username"`
	Type        string   `json:"type"`
	Role        string   `json:"role"`
	NewRole     string   `json:"new_role"`
	Deactivated bool     `json:"deactivated,omitempty"`
	Gained      []string `json:"gained"`
	Lost        []string `json:"lost"`
}

type databaseOnlyRight struct {
	Username    string   `json:"username"`
	Type        string   `json:"type"`
	Role        string   `json:"role"`
	Deactivated bool     `json:"deactivated,omitempty"`
	Rights      []string `json:"rights"`
}

type activatePolicyRequest struct {
	BaseRevision      *int64 `json:"base_revision"`
	ReportSHA256      string `json:"report_sha256"`
	AcceptDifferences bool   `json:"accept_differences"`
}

// activationPlan is the policy as activation would put it to use.
type activationPlan struct {
	base   *storedPolicy
	pol    *policy.Policy
	raw    []byte // differs from the base when rules are added
	report *policyActivationReport
}

func (h *RESTHandler) planActivation() (*activationPlan, error) {
	base, err := h.latestPolicy()
	if err != nil {
		return nil, err
	}
	if base.builtIn {
		return nil, &policySaveError{http.StatusConflict, "no policy is saved yet: save one before activating it"}
	}
	plan := &activationPlan{base: base, pol: base.pol, raw: base.raw}
	report := &policyActivationReport{Revision: base.version(), ProposedRules: []policy.Rule{}, Differences: []rightsDifference{}, DatabaseOnly: []databaseOnlyRight{}}
	plan.report = report
	if len(base.pol.Rules) == 0 {
		rules, err := h.roleRules()
		if err != nil {
			return nil, err
		}
		draft, err := base.pol.WithRules(rules).Shared()
		if err != nil {
			return nil, err
		}
		raw, _, issues, err := base.pol.ApplyShared(base.raw, draft)
		if err != nil {
			return nil, err
		}
		if policy.HasErrors(issues) {
			return nil, fmt.Errorf("write proposed rules: %s", issues[0].Message)
		}
		pol, err := policy.Parse(raw)
		if err != nil {
			// The saved policy has to change first, for example a prefix in groups.admin.
			return nil, &policySaveError{http.StatusConflict, "the policy can't be activated with the rules for the database roles: " + err.Error()}
		}
		plan.raw, plan.pol, report.ProposedRules = raw, h.bind(pol), rules
	}
	if err := h.compareRights(plan); err != nil {
		return nil, err
	}
	sum, err := json.Marshal(report)
	if err != nil {
		return nil, err
	}
	report.ReportSHA256 = policySHA(append(sum, plan.raw...))
	report.Active = h.policy.Unified()
	switch {
	case report.Active:
		report.Blocked = "the policy is already active"
	case h.policy.Path() != "":
		report.Blocked = msgPolicyFile
	}
	report.CanActivate = report.Blocked == ""
	return plan, nil
}

// compareRights fills in the report. It covers deactivated identities too,
// because they can be reactivated.
func (h *RESTHandler) compareRights(plan *activationPlan) error {
	people, err := h.people(plan.base.pol)
	if err != nil {
		return err
	}
	people.roles = true
	after := people.under(plan.pol)
	var admin domain.Identity
	if len(people.list) > 0 {
		admin = people.list[0] // whose membership is listed doesn't matter
	}
	listed, err := h.store.ListAllChannelsWithMembership(admin.ID)
	if err != nil {
		return fmt.Errorf("list channels: %w", err)
	}
	var channels []domain.Channel
	for _, ch := range listed {
		if ch.Type == "channel" {
			channels = append(channels, ch.Channel)
		}
	}
	slices.SortFunc(channels, func(a, b domain.Channel) int { return strings.Compare(a.Name, b.Name) })

	perms := map[string][]string{}
	idents := slices.Clone(people.list)
	slices.SortFunc(idents, func(a, b domain.Identity) int { return strings.Compare(a.Username, b.Username) })
	for i := range idents {
		ident := &idents[i]
		if _, ok := perms[ident.Role]; !ok {
			if perms[ident.Role], err = h.store.GetRolePermissions(ident.Role); err != nil {
				return fmt.Errorf("get permissions of %s: %w", ident.Role, err)
			}
		}
		c := rightsComparison{h: h, old: plan.base.pol.WithPendingRules(), new: plan.pol, role: ident.Role, perms: effectivePermissions(perms[ident.Role], ident.External), was: people.subject(ident), is: after.subject(ident)}
		if err := c.compare(ident, channels); err != nil {
			return err
		}
		newRole := policyRole(plan.pol, h.bootstrap, ident, people.scopes[ident.Username])
		if ident.Role != domain.RoleSuperAdmin && ident.Role != domain.RoleAdmin && newRole != domain.RoleSuperAdmin && newRole != domain.RoleAdmin {
			newRole = ident.Role
		}
		if len(c.gained)+len(c.lost) > 0 || newRole != ident.Role {
			plan.report.Differences = append(plan.report.Differences, rightsDifference{
				Username: ident.Username, Type: ident.Type, Role: ident.Role, NewRole: newRole, Deactivated: ident.IsDeactivated(),
				Gained: append([]string{}, c.gained...), Lost: append([]string{}, c.lost...),
			})
		}
		if len(c.databaseOnly) > 0 {
			plan.report.DatabaseOnly = append(plan.report.DatabaseOnly, databaseOnlyRight{
				Username: ident.Username, Type: ident.Type, Role: ident.Role, Deactivated: ident.IsDeactivated(), Rights: c.databaseOnly,
			})
		}
	}
	plan.report.Compared = len(idents)
	return nil
}

type rightsComparison struct {
	h        *RESTHandler
	old, new *policy.Policy
	role     string
	perms    []string // of the database role
	was, is  policy.Subject
	// implied: the database role gives every permission, as admin and any other
	// with manage_roles do, whether it names them or not.
	implied                    bool
	gained, lost, databaseOnly []string
}

func (c *rightsComparison) add(right string, before, after bool) {
	switch {
	case before && !after:
		c.lost = append(c.lost, right)
	case after && !before:
		c.gained = append(c.gained, right)
	}
}

func (c *rightsComparison) compare(ident *domain.Identity, channels []domain.Channel) error {
	super := c.role == domain.RoleSuperAdmin
	c.implied = isStoredAdmin(ident) || (!ident.External && slices.Contains(c.perms, permManageRoles))
	wasSuper := super || c.old.IsSuperAdmin(c.was.Person)
	c.add("sign in", super || c.old.HasAnyAccess(c.was.Person) || c.h.bootstrap.MatchesStored(ident),
		c.new.HasAnyAccess(c.is.Person) || c.h.bootstrap.MatchesStored(ident))
	if super && !c.new.ManagesSuperAdmins(c.is.Person) {
		c.databaseOnly = append(c.databaseOnly, domain.RoleSuperAdmin)
	}
	if c.role == domain.RoleAdmin && !c.new.IsAdmin(c.is.Person) {
		c.databaseOnly = append(c.databaseOnly, domain.RoleAdmin)
	}

	for i := range policy.Capabilities {
		what := &policy.Capabilities[i]
		if policy.InOtherSection(what.Name) {
			continue
		}
		after := c.new.Holds(c.is, what.Name, nil)
		if what.ExplicitOnly { // no database role has it
			c.add(what.Name, c.old.Holds(c.was, what.Name, nil), after)
			continue
		}
		patterns := c.new.GrantedChannels(c.is, what.Name)
		names := what.Aliases
		if legacy := policy.LegacyPermission(what.Name); len(names) == 0 && legacy != "" {
			names = []string{legacy}
		}
		// The database roles give an admin what a super admin has, except policy:admin.
		inherent := super || (c.implied && !what.SuperAdminOnly())
		held := inherent && len(names) == 0
		one := func(label string, before bool) {
			held = held || before
			c.add(label, before, after)
			if before && after && patterns != nil {
				c.lost = append(c.lost, label+" outside channels "+strings.Join(patterns, ", "))
			}
		}
		if len(names) == 0 {
			one(what.Name, inherent)
		}
		for _, name := range names {
			label := what.Name
			if name != label {
				label += " (" + name + ")"
			}
			one(label, c.implied || slices.Contains(c.perms, name))
		}
		if what.Sensitive && held && !after {
			c.databaseOnly = append(c.databaseOnly, what.Name)
		}
	}

	section := func(name string, before, after bool) {
		c.add(name, before, after)
		if before && !after && policy.FindCapability(name).Sensitive {
			c.databaseOnly = append(c.databaseOnly, name)
		}
	}
	section(policy.CapWakeSubscribe, wasSuper || c.old.CanSubscribeWake(c.was.Person), c.new.CanSubscribeWake(c.is.Person))
	section(policy.CapPromptResolve, wasSuper || c.old.CanResolvePrompt(c.was.Person), c.new.CanResolvePrompt(c.is.Person))
	section(policy.CapWakeTrigger, c.old.CanTriggerWake(c.was.Person), c.new.CanTriggerWake(c.is.Person))
	c.add("see everyone in the directory", c.old.CanReadDirectory(c.was.Person), c.new.CanReadDirectory(c.is.Person))

	return c.compareChannels(ident, channels)
}

func (c *rightsComparison) compareChannels(ident *domain.Identity, channels []domain.Channel) error {
	var lostShare bool
	administers := c.new.Administers(c.is)
	wasAdmin, isAdmin := c.old.HoldsEverything(c.was.Person), c.new.HoldsEverything(c.is.Person)
	for i := range channels {
		ch := &channels[i]
		for _, action := range []string{"read", "write", "manage", "share"} {
			if (action == "read" || action == "write") && (ch.Audience == domain.AudienceTeam || ch.Audience == domain.AudienceMembers) {
				continue // no channel rule decides these
			}
			before := c.old.CanChannelAccess(c.was.Person, ch.UUID, ch.Name, ch.Public, action)
			after := c.new.CanChannelAccess(c.is.Person, ch.UUID, ch.Name, ch.Public, action)
			right := "sharkfin:channel:" + action + " on " + ch.Name
			c.add(right, before, after)
			lostShare = lostShare || action == "share" && before && !after
			// Of those who don't belong to a private channel, only admins and
			// super admins read it, whatever the rules give.
			if before && after && !ch.Public && action == "read" && wasAdmin != isAdmin {
				member, err := c.h.store.IsChannelMember(ch.ID, ident.ID)
				if err != nil {
					return fmt.Errorf("check membership: %w", err)
				}
				if !member {
					c.add(right+" as a non-member", wasAdmin, isAdmin)
				}
			}
		}
		if ch.Public || administers || !c.new.CanChannelRef(c.is.Person, ch.UUID, ch.Name, "manage") || !c.old.CanChannelRef(c.was.Person, ch.UUID, ch.Name, "manage") {
			continue
		}
		info := &policy.ChannelInfo{UUID: ch.UUID, Name: ch.Name}
		for i := range policy.Capabilities {
			what := &policy.Capabilities[i]
			if policy.ProtectedOnPrivateChannels(what.Name) && (c.implied || slices.Contains(c.perms, policy.LegacyPermission(what.Name))) && c.new.Holds(c.is, what.Name, info) {
				c.lost = append(c.lost, what.Name+" on the private channel "+ch.Name)
			}
		}
	}
	if lostShare {
		c.databaseOnly = append(c.databaseOnly, policy.CapChannelShare)
	}
	return nil
}

// --- GET /api/v1/admin/policy/activation ---

func (h *RESTHandler) handleGetPolicyActivation(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r, policy.CapPolicyAdmin) == nil {
		return
	}
	plan, err := h.planActivation()
	if err != nil {
		policyFailed(w, "compare rights", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, plan.report)
}

// --- POST /api/v1/admin/policy/activation ---

func (h *RESTHandler) handleActivatePolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	actor := h.requireManageRoles(w, r, policy.CapPolicyAdmin)
	if actor == nil {
		return
	}
	var req activatePolicyRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.BaseRevision == nil || req.ReportSHA256 == "" {
		http.Error(w, "base_revision and report_sha256 are required: get the report first", http.StatusBadRequest)
		return
	}
	if err := h.activatePolicy(actor, req); err != nil {
		policyFailed(w, "activate policy", err)
		return
	}
	h.writeActivation(w)
}

func (h *RESTHandler) writeActivation(w http.ResponseWriter) {
	revision := int64(0)
	if rev, err := h.store.GetLatestPolicyRevision(); err == nil && rev != nil {
		revision = rev.Version
	}
	writeJSON(w, http.StatusOK, map[string]any{"active": h.policy.Unified(), "revision": revision})
}

// requireSameSuperAdmins refuses an admin who isn't a super admin when switching
// between the rules of pol and the database roles would make or unmake one.
func (h *RESTHandler) requireSameSuperAdmins(actor *domain.Identity, pol *policy.Policy) error {
	if super, err := h.isPolicyAdmin(actor); err != nil || super {
		return err
	}
	refused := func(who string) error {
		return &policySaveError{http.StatusForbidden, "forbidden: only super_admin can do this: it would change whether " + who + " is a super admin"}
	}
	people, err := h.people(pol)
	if err != nil {
		return err
	}
	supers := map[string]bool{}
	for i := range people.list {
		ident := &people.list[i]
		who := targetPerson(*ident)
		who.Granted = people.scopes[ident.Username]
		boot := h.bootstrap.MatchesStored(ident)
		byRole := boot || pol.IsSuperAdmin(who) || (ident.Role == domain.RoleSuperAdmin && !ident.External)
		byRules := boot || pol.ManagesSuperAdmins(who)
		if byRole != byRules {
			return refused(ident.Username)
		}
		supers[ident.Username], supers[ident.AuthID] = byRole, byRole
	}
	// Rules may also name somebody who never signed in.
	for _, entry := range pol.SuperAdminPrincipals() {
		if !supers[entry] && !h.bootstrap.Matches(entry, entry) && !pol.IsSuperAdmin(policy.Person{Subject: entry, Username: entry}) {
			return refused(entry)
		}
	}
	return nil
}

func (h *RESTHandler) activatePolicy(actor *domain.Identity, req activatePolicyRequest) error {
	h.policyMu.Lock()
	defer h.policyMu.Unlock()
	conflict := func(format string, args ...any) error {
		return &policySaveError{http.StatusConflict, fmt.Sprintf(format, args...)}
	}
	plan, err := h.planActivation()
	if err != nil {
		return err
	}
	report := plan.report
	switch {
	case report.Blocked != "":
		return conflict("%s", report.Blocked)
	case *req.BaseRevision != report.Revision:
		return conflict("the policy has changed: base_revision is %d, the current revision is %d", *req.BaseRevision, report.Revision)
	case req.ReportSHA256 != report.ReportSHA256:
		return conflict("the report has changed since: review it again")
	case !req.AcceptDifferences && len(report.Differences)+len(report.DatabaseOnly) > 0:
		return conflict("activation changes the rights of %d identities, and %d have protected rights only through a database role: review the report and accept the differences", len(report.Differences), len(report.DatabaseOnly))
	}
	people, err := h.people(plan.pol)
	if err != nil {
		return err
	}
	people = people.under(plan.pol)
	super, err := h.isPolicyAdmin(actor)
	if err != nil {
		return err
	}
	if self := people.Subject(actor.Username); super && !plan.pol.Holds(self, policy.CapPolicyAdmin, nil) {
		return conflict("you would lose policy:admin: add yourself to groups.super_admin first")
	} else if !plan.pol.Administers(self) {
		return conflict("you would lose policy:delegate: add yourself to groups.admin first")
	}
	if err := h.requireSameSuperAdmins(actor, plan.pol); err != nil {
		return err
	}
	if results, passed := plan.pol.RunAssertions(people); !passed {
		for _, r := range results {
			if !r.Passed {
				return conflict("policy test %q would fail: %s %s allowed=%t", r.TestName, r.Principal, r.Permission, r.Allowed)
			}
		}
	}

	if len(report.ProposedRules) > 0 {
		_, err := h.store.SavePolicyRevisionAt(domain.NewPolicyRevision{
			PolicyJSON: string(plan.raw), UpdatedBy: actor.Username, Note: "add the rules of the database roles for activation", Latest: report.Revision,
		})
		if errors.Is(err, domain.ErrPolicyRevisionStale) {
			return conflict("%s", err)
		}
		if err != nil {
			return err
		}
		h.policy.SetPolicy(plan.pol, plan.raw)
	}
	if err := h.setUnified(true); err != nil {
		return err
	}
	h.applyRoles()
	log.Info("policy: activated; its rules now decide instead of the database roles", "by", actor.Username)
	return nil
}

func (h *RESTHandler) setUnified(on bool) error {
	if err := h.store.SetSetting(domain.SettingPolicyUnified, strconv.FormatBool(on)); err != nil {
		return fmt.Errorf("save setting: %w", err)
	}
	h.policy.SetUnified(on)
	return nil
}

// --- DELETE /api/v1/admin/policy/activation ---

// handleDeactivatePolicy lets the database roles decide again, the way back
// when activation went wrong. Roles that activation took away stay away.
func (h *RESTHandler) handleDeactivatePolicy(w http.ResponseWriter, r *http.Request) {
	actor := h.requireManageRoles(w, r, policy.CapPolicyAdmin)
	if actor == nil {
		return
	}
	h.policyMu.Lock()
	defer h.policyMu.Unlock()
	if !h.policy.Unified() {
		http.Error(w, "the policy is not active", http.StatusConflict)
		return
	}
	current, err := h.latestPolicy()
	if err == nil {
		err = h.requireSameSuperAdmins(actor, current.pol)
	}
	if err != nil {
		policyFailed(w, "deactivate policy", err)
		return
	}
	if err := h.setUnified(false); err != nil {
		policyFailed(w, "deactivate policy", err)
		return
	}
	if h.hub != nil {
		h.hub.broadcastCapabilities(authorizer{h.store, h.policy}, h.flow != nil)
	}
	log.Info("policy: deactivated; the database roles decide again", "by", actor.Username)
	h.writeActivation(w)
}
