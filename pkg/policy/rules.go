// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Keys of the document that hold the rules and the assertion tests of the
// shared contract. Files shared between services may have a "tests" of their
// own, so Sharkfin's have its name.
const (
	keyRules = "sharkfin"
	keyTests = "sharkfin_tests"
)

// Rule gives principals capabilities that no other section of the document
// grants. Principals are those of channel rules, or "type:user|agent|service":
// callers whose groups or, without such a group, identity type make them one.
// Login-token groups and types never give a privileged capability, and a rule
// with one may not name a prefix, directly or as a member of a group.
type Rule struct {
	ID           string   `json:"id"`
	Description  string   `json:"description,omitempty"`
	Principals   []string `json:"principals"`
	Capabilities []Grant  `json:"capabilities"`
}

// Grant is a permission, limited to channels when it has a scope. In the
// document an unscoped one is just its name.
type Grant struct {
	Permission string
	Scope      map[string]string
}

type grantJSON struct {
	Permission string            `json:"permission"`
	Scope      map[string]string `json:"scope,omitempty"`
}

func (g Grant) MarshalJSON() ([]byte, error) {
	if len(g.Scope) == 0 {
		return json.Marshal(g.Permission)
	}
	return json.Marshal(grantJSON(g))
}

func (g *Grant) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		g.Scope = nil
		return json.Unmarshal(b, &g.Permission)
	}
	var v grantJSON
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return err
	}
	*g = Grant(v)
	return nil
}

// AssertionTest says what a principal must and must not be allowed to do.
type AssertionTest struct {
	Name      string            `json:"name"`
	Principal string            `json:"principal"`
	Resource  map[string]string `json:"resource,omitempty"`
	Allow     []string          `json:"allow,omitempty"`
	Deny      []string          `json:"deny,omitempty"`
}

// Subject is a caller together with its kind (user, agent or service).
type Subject struct {
	Person
	Kind string
}

// ChannelInfo is what decisions need to know of a channel.
type ChannelInfo struct {
	UUID, Name string
	Public     bool
	// Audience and AudienceTeamID are those of domain.Channel.
	Audience, AudienceTeamID string
}

// Severities of a ValidationIssue.
const (
	severityError   = "error"
	severityWarning = "warning"
)

// ValidationIssue is something wrong with a document or a draft of one.
type ValidationIssue struct {
	Severity, Code string
	Path           string // where in the document, "" for all of it
	Message        string
}

func issue(code, where, format string, args ...any) ValidationIssue {
	return ValidationIssue{Severity: severityError, Code: code, Path: where, Message: fmt.Sprintf(format, args...)}
}

func warning(code, where, format string, args ...any) ValidationIssue {
	i := issue(code, where, format, args...)
	i.Severity = severityWarning
	return i
}

// HasErrors reports whether any issue is more than a warning.
func HasErrors(issues []ValidationIssue) bool {
	return slices.ContainsFunc(issues, func(i ValidationIssue) bool { return i.Severity == severityError })
}

func firstError(issues []ValidationIssue) error {
	for _, i := range issues {
		if i.Severity == severityError {
			return fmt.Errorf("%s: %s", i.Path, i.Message)
		}
	}
	return nil
}

var reservedRulePrefixes = []string{sectionChannels + "/", sectionHandles + "/", sectionDMs + "/", sectionWake + "/", sectionPrompts + "/", "public_channels"}

// ruleIssues checks the rules and tests of the shared contract.
func (p *Policy) ruleIssues() []ValidationIssue {
	var out []ValidationIssue
	seen := map[string]bool{}
	for i, r := range p.Rules {
		where := fmt.Sprintf("%s[%d]", keyRules, i)
		switch {
		case strings.TrimSpace(r.ID) == "":
			out = append(out, issue("invalid_id", where+".id", "a rule needs an id"))
		case seen[r.ID]:
			out = append(out, issue("invalid_id", where+".id", "the id %q is used twice", r.ID))
		case slices.ContainsFunc(reservedRulePrefixes, func(s string) bool { return strings.HasPrefix(r.ID, s) }):
			out = append(out, issue("invalid_id", where+".id", "the id %q is reserved for another section", r.ID))
		}
		seen[r.ID] = true
		if len(r.Principals) == 0 {
			out = append(out, issue("empty_principals", where+".principals", "a rule needs principals"))
		}
		broad := "" // the first entry that doesn't name who it is for
		for _, entry := range r.Principals {
			if err := checkRulePrincipal(where, entry); err != nil {
				out = append(out, issue("invalid_pattern", where+".principals", "%s", err))
			}
			if name, ok := strings.CutPrefix(entry, groupPrefix); ok {
				if _, defined := p.Groups[name]; !defined {
					out = append(out, warning("unknown_group", where+".principals", "group %q has no members here; it matches sign-in groups only", name))
				}
			}
			if broad == "" {
				broad = p.broadEntry(entry)
			}
		}
		if len(r.Capabilities) == 0 {
			out = append(out, issue("unknown_permission", where+".capabilities", "a rule needs capabilities"))
		}
		for j, g := range r.Capabilities {
			at := fmt.Sprintf("%s.capabilities[%d]", where, j)
			found := grantIssues(at, g)
			out = append(out, found...)
			if !HasErrors(found) && broad != "" && mayGrantSensitive(g.Permission) {
				out = append(out, issue("privileged_principal", at, "rule %q: %s is privileged: name who gets it, not %s", r.ID, g.Permission, broad))
			}
		}
	}
	names := map[string]bool{}
	for i, t := range p.Tests {
		where := fmt.Sprintf("%s[%d]", keyTests, i)
		if strings.TrimSpace(t.Name) == "" || names[t.Name] {
			out = append(out, issue("invalid_test", where+".name", "a test needs a name of its own"))
		}
		names[t.Name] = true
		if t.Principal == "" || strings.ContainsAny(t.Principal, "*:") && !strings.HasPrefix(t.Principal, "mtls:") {
			out = append(out, issue("invalid_test", where+".principal", "a test needs one user or agent name"))
		}
		if len(t.Allow)+len(t.Deny) == 0 {
			out = append(out, issue("invalid_test", where, "a test needs allow or deny"))
		}
		for _, perm := range slices.Concat(t.Allow, t.Deny) {
			if FindCapability(perm) == nil {
				out = append(out, issue("unknown_permission", where, "unknown permission %q", perm))
			}
		}
		for key := range t.Resource {
			if !slices.Contains([]string{ScopeChannel, ScopeHandle, ScopeTo, ScopeTeam}, key) {
				out = append(out, issue("unknown_scope_key", where+".resource", "unknown scope key %q", key))
			}
		}
	}
	return out
}

// broadEntry describes an entry that leaves open who it is for: "*", a type, a
// prefix, or a group with a prefix among its members. Whoever may create
// accounts could choose a name that a prefix matches, so rules with a
// privileged capability refuse all of them. It returns "" for other entries.
func (p *Policy) broadEntry(entry string) string {
	if name, ok := strings.CutPrefix(entry, groupPrefix); ok {
		for _, m := range p.Groups[name] {
			if strings.Contains(m, "*") {
				return fmt.Sprintf("%q, which has the member %q", entry, m)
			}
		}
		return ""
	}
	if strings.Contains(entry, "*") || strings.HasPrefix(entry, typePrefix) {
		return fmt.Sprintf("%q", entry)
	}
	return ""
}

func checkRulePrincipal(where, entry string) error {
	if strings.TrimSpace(entry) == "" || strings.ContainsAny(entry, " \t\r\n") {
		return fmt.Errorf("%s: invalid principal %q", where, entry)
	}
	if kind, ok := strings.CutPrefix(entry, typePrefix); ok {
		if domain.ValidateIdentityType(kind) != nil {
			return fmt.Errorf("%s: invalid principal %q: want type:user, type:agent or type:service", where, entry)
		}
		return nil
	}
	if err := checkTeamEntry(where, entry); err != nil {
		return err
	}
	if entry == "*" || !strings.Contains(entry, "*") {
		return nil
	}
	if _, ok := principalPrefix(entry); !ok || strings.HasPrefix(entry, groupPrefix) {
		return fmt.Errorf("%s: invalid principal %q: only \"*\" or a single trailing \"*\" is allowed", where, entry)
	}
	return nil
}

func grantIssues(at string, g Grant) []ValidationIssue {
	c := FindCapability(g.Permission)
	if c == nil {
		if g.Permission == "*" {
			if len(g.Scope) > 0 {
				return []ValidationIssue{issue("privileged_scoped", at, "\"*\" can't have a scope")}
			}
			return nil
		}
		if _, _, action, ok := splitPermission(g.Permission); ok && strings.Contains(g.Permission, "*") && !strings.Contains(action, "*") {
			if !slices.ContainsFunc(Capabilities, func(c Capability) bool { return grantMatches(g.Permission, &c) }) {
				return []ValidationIssue{issue("unknown_permission", at, "%q matches no permission", g.Permission)}
			}
			if len(g.Scope) > 0 {
				return []ValidationIssue{issue("unknown_scope_key", at, "a wildcard can't have a scope here")}
			}
			return nil
		}
		if strings.Contains(g.Permission, "*") {
			return []ValidationIssue{issue("invalid_pattern", at, "%q: a wildcard may stand for the service or the resource, not the action", g.Permission)}
		}
		return []ValidationIssue{issue("unknown_permission", at, "unknown permission %q", g.Permission)}
	}
	var out []ValidationIssue
	if c.Name != g.Permission {
		out = append(out, warning("alias", at, "%s is an alias of %s", g.Permission, c.Name))
	}
	if c.section != "" {
		return append(out, issue("wrong_section", at, "%s is granted in the %q section", c.Name, c.section))
	}
	for key, value := range g.Scope {
		switch {
		case c.ScopeKey == "" && c.Sensitive:
			out = append(out, issue("privileged_scoped", at, "%s is privileged and can't have a scope", c.Name))
		case key != c.ScopeKey:
			out = append(out, issue("unknown_scope_key", at, "%s has no scope key %q", c.Name, key))
		case c.Name == CapChannelRead:
			out = append(out, issue("wrong_section", at, "which channels one may read is set in the %q section", sectionChannels))
		case key == ScopeTeam:
			if value == "" || strings.ContainsAny(value, "*?[]\\ \t\r\n") {
				out = append(out, issue("invalid_pattern", at, "invalid team %q: want the ID of one team", value))
			}
		default:
			if _, err := path.Match(value, "probe"); err != nil || value == "" {
				out = append(out, issue("invalid_pattern", at, "invalid channel pattern %q", value))
			}
		}
	}
	return out
}

// WithRules returns a copy of p with other rules.
func (p *Policy) WithRules(rules []Rule) *Policy {
	cp := *p
	cp.Rules = rules
	return &cp
}

// matchedPrincipal returns the first entry that names the subject, or "".
// kinds says whether "type:" entries count.
func (p *Policy) matchedPrincipal(entries []string, s Subject, groups map[string]struct{}, kinds bool) string {
	for _, entry := range entries {
		if kind, ok := strings.CutPrefix(entry, typePrefix); ok {
			if kinds && s.Kind != "" && kind == s.Kind {
				return entry
			}
			continue
		}
		if p.matchesPrincipal([]string{entry}, s.Person, groups) {
			return entry
		}
	}
	return ""
}

// ruleSources returns the rules that give the subject a capability: on a
// channel, or on any when anywhere is set. With neither, scoped grants don't
// count.
func (p *Policy) ruleSources(s Subject, c *Capability, ch *ChannelInfo, anywhere bool) []GrantSource {
	if p == nil {
		return nil
	}
	groups := p.ordinaryGroups(s.Person)
	if c.Sensitive {
		groups = p.protectedGroups(s.Person)
	}
	var out []GrantSource
	if c.Default && !p.denyAll && !p.names(c) {
		out = append(out, ruleSource(ruleIDDefault, "*", c, nil))
	}
	for _, r := range p.Rules {
		who := p.matchedPrincipal(r.Principals, s, groups, !c.Sensitive)
		if who == "" || (who == "*" && c.Sensitive) {
			continue
		}
		for _, g := range r.Capabilities {
			if !grantMatches(g.Permission, c) {
				continue
			}
			if pattern, scoped := g.Scope[ScopeChannel]; scoped && !anywhere && pattern != "*" &&
				(ch == nil || !ruleMatchesChannel(pattern, ch.UUID, ch.Name)) {
				continue
			}
			out = append(out, GrantSource{Kind: "rule", Rule: r.ID, MatchedPrincipal: who, Grant: g})
		}
	}
	return out
}

// names reports whether a rule grants a capability by its name. A wildcard
// doesn't count.
func (p *Policy) names(c *Capability) bool {
	return slices.ContainsFunc(p.Rules, func(r Rule) bool {
		return slices.ContainsFunc(r.Capabilities, func(g Grant) bool { return FindCapability(g.Permission) == c })
	})
}

// Holds reports whether the subject has a capability that the "sharkfin"
// section grants: on ch, or anywhere when ch is nil. It does not look at the
// other sections, so channel:read here still needs a readable channel.
func (p *Policy) Holds(s Subject, capability string, ch *ChannelInfo) bool {
	c := FindCapability(capability)
	if p == nil || c == nil || (c.Internal && s.External) {
		return false
	}
	if _, ok := p.holdsImplicitly(s.Person, c); ok {
		return true
	}
	return len(p.ruleSources(s, c, ch, ch == nil)) > 0
}

// HoldsInTeam is Holds for a capability that can be limited to one team.
func (p *Policy) HoldsInTeam(s Subject, capability, teamID string) bool {
	c := FindCapability(capability)
	if p == nil || c == nil || (c.Internal && s.External) {
		return false
	}
	if _, ok := p.holdsImplicitly(s.Person, c); ok {
		return true
	}
	return len(inTeam(p.ruleSources(s, c, nil, false), teamID)) > 0
}

// inTeam leaves out the grants that are for another team.
func inTeam(sources []GrantSource, teamID string) []GrantSource {
	return slices.DeleteFunc(sources, func(s GrantSource) bool {
		scope, limited := s.Grant.Scope[ScopeTeam]
		return limited && (teamID == "" || scope != teamID)
	})
}

// IsAdmin reports whether the subject is an administrator of either tier.
func (p *Policy) IsAdmin(who Person) bool {
	if p == nil {
		return false
	}
	if _, ok := p.protectedGroups(who)[domain.RoleAdmin]; ok {
		return true
	}
	s := Subject{Person: who}
	return p.Administers(s)
}

// Administers reports whether the subject may administer the server, as a super
// admin or as an admin.
func (p *Policy) Administers(s Subject) bool {
	return p.Holds(s, CapPolicyDelegate, nil) || p.Holds(s, CapPolicyAdmin, nil)
}

// holdsImplicitly reports whether an administrative group gives the capability,
// and which.
func (p *Policy) holdsImplicitly(who Person, c *Capability) (group string, ok bool) {
	switch {
	case c.ExplicitOnly:
		return "", false
	case p.IsSuperAdmin(who):
		return domain.RoleSuperAdmin, true
	}
	return domain.RoleAdmin, !c.SuperAdminOnly() && p.HoldsEverything(who)
}

// RolePermissions are the database permissions of one role, and who holds a
// custom one.
type RolePermissions struct {
	Role        string
	Permissions []string
	Holders     []string
}

// RulesFromRoles returns the rules that give everyone what the database roles
// give them. The admin role becomes a rule for the policy's admin group.
// Privileged permissions of other roles are left out, because only a named
// principal may hold those; the activation report lists who has them.
func RulesFromRoles(roles []RolePermissions) []Rule {
	principals := map[string][]string{
		domain.RoleAdmin: {groupPrefix + domain.RoleAdmin},
		domain.RoleUser:  {typePrefix + domain.IdentityTypeUser},
		domain.RoleAgent: {typePrefix + domain.IdentityTypeAgent},
		domain.RoleBot:   {typePrefix + domain.IdentityTypeService},
	}
	var out []Rule
	for _, role := range roles {
		if role.Role == domain.RoleSuperAdmin {
			continue // the group holds everything
		}
		who, builtIn := principals[role.Role]
		if !builtIn {
			who = slices.Clone(role.Holders)
		}
		r := Rule{ID: "role-" + role.Role, Description: "From the database role " + role.Role, Principals: who}
		for i := range Capabilities {
			c := &Capabilities[i]
			if c.section != "" || (c.Sensitive && role.Role != domain.RoleAdmin) || !slices.Contains(role.Permissions, LegacyPermission(c.Name)) {
				continue
			}
			r.Capabilities = append(r.Capabilities, Grant{Permission: c.Name})
		}
		if len(who) > 0 && len(r.Capabilities) > 0 {
			out = append(out, r)
		}
	}
	return out
}

// LegacyPermission returns the database permission that decides about a
// capability until the policy is activated, or "" when the super_admin role or
// another section does.
func LegacyPermission(capability string) string {
	c := FindCapability(capability)
	switch {
	case c == nil:
		return ""
	case c.Name == CapPresenceRead:
		return "user_list"
	case c.Name == CapEmojiUpload:
		return "emoji:use"
	case len(c.Aliases) == 0:
		return ""
	}
	return c.Aliases[0]
}

// InOtherSection reports whether a capability is granted by a section of the
// document other than "sharkfin".
func InOtherSection(capability string) bool {
	c := FindCapability(capability)
	return c != nil && c.section != ""
}

// GrantedChannels returns the channel patterns that a capability from the
// "sharkfin" section is limited to for the subject, or nil when it isn't.
func (p *Policy) GrantedChannels(s Subject, capability string) []string {
	c := FindCapability(capability)
	if p == nil || c == nil {
		return nil
	}
	if _, ok := p.holdsImplicitly(s.Person, c); ok {
		return nil
	}
	var out []string
	for _, src := range p.ruleSources(s, c, nil, true) {
		pattern := src.Grant.Scope[ScopeChannel]
		if pattern == "" || pattern == "*" {
			return nil
		}
		out = append(out, pattern)
	}
	return out
}
