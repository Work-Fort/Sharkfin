// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Reasons why a decision is a refusal.
const (
	deniedNoGrant       = "no_grant"
	deniedNotMember     = "not_channel_member"
	deniedTeamUnknown   = "team_membership_unknown"
	deniedNeedsAdmin    = "policy_admin_required"
	ruleIDPublicDefault = "public_channels"
	ruleIDDefault       = "default"
)

// Resolver tells decisions about the people and channels a policy only names.
type Resolver interface {
	// Subject returns what is known of a user or agent name.
	Subject(name string) Subject
	// Channel finds a channel by name or UUID.
	Channel(ref string) (ChannelInfo, bool)
	// IsMember reports whether name is a member of a channel.
	IsMember(ch ChannelInfo, name string) bool
}

// EvalDecision says whether a principal has a permission, and why.
type EvalDecision struct {
	Principal, Permission string
	Allowed               bool
	Sources               []GrantSource // every grant that allows it
	DeniedReason          string        // set when it isn't allowed
}

// GrantSource is a grant that allows something, and where it comes from.
type GrantSource struct {
	Kind             string // "rule", "audience", "super_admin" or "admin"
	Rule             string // the ID of the rule, for that kind
	MatchedPrincipal string // the entry that names the principal
	Grant            Grant
}

// AssertionResult is the outcome of one permission of an AssertionTest.
type AssertionResult struct {
	TestIndex            int
	TestName, Principal  string
	Resource             map[string]string
	Permission           string
	WantAllowed, Allowed bool
	Passed               bool
	Sources              []GrantSource
}

// Decide answers whether a subject has a capability on a resource, with every
// grant that allows it. anywhere asks for any resource instead.
func (p *Policy) Decide(s Subject, c *Capability, resource map[string]string, anywhere bool, res Resolver) *EvalDecision {
	d := &EvalDecision{Principal: s.Username, Permission: c.Name}
	allow := func(sources []GrantSource, denied string) *EvalDecision {
		if len(sources) > 0 {
			d.Allowed, d.Sources = true, sources
		} else {
			d.DeniedReason = denied
			if p.teams == nil && denied == deniedNoGrant && len(p.TeamRefs()) > 0 && p.teamGrants(c) {
				d.DeniedReason = deniedTeamUnknown
			}
		}
		return d
	}

	if c.Internal && s.External {
		return allow(nil, deniedNoGrant)
	}
	var ch *ChannelInfo
	if ref := strings.TrimPrefix(resource[ScopeChannel], "#"); ref != "" && c.ScopeKey == ScopeChannel {
		found, ok := res.Channel(ref)
		if !ok {
			found = ChannelInfo{Name: ref}
			if IsUUID(ref) {
				found = ChannelInfo{UUID: ref}
			}
		}
		ch = &found
	}
	if ch != nil && (c.Name == CapChannelRead || c.Name == CapChannelWrite) {
		if sources, denied, decided := p.audienceSources(s, c, *ch, res); decided {
			return allow(sources, denied)
		}
	}
	// Membership comes on top of every grant. Only an admin or a super admin reads
	// private channels without it, and joins them to write.
	needsMember := c.Name == CapChannelWrite || (c.Name == CapChannelRead && !p.HoldsEverything(s.Person))
	if ch != nil && !ch.Public && needsMember && !res.IsMember(*ch, s.Username) {
		d.DeniedReason = deniedNotMember
		return d
	}
	if sources := p.implicitSources(s.Person, c); len(sources) > 0 {
		return allow(sources, "")
	}

	switch c.section {
	case sectionChannels:
		return allow(p.channelSources(s, c, ch, anywhere), deniedNoGrant)
	case sectionHandles:
		return allow(p.handleSources(s, strings.TrimPrefix(resource[ScopeHandle], "@"), anywhere), deniedNoGrant)
	case sectionDMs:
		return allow(p.dmSources(s, resource[ScopeTo], anywhere, res), deniedNoGrant)
	case sectionWake, sectionPrompts:
		return allow(p.namedSources(s, c), deniedNoGrant)
	}

	sources := p.ruleSources(s, c, ch, anywhere)
	if !anywhere {
		sources = inTeam(sources, resource[ScopeTeam])
	}
	if len(sources) == 0 {
		return allow(nil, deniedNoGrant)
	}
	if c.Name == CapChannelRead {
		// The rule only allows reading at all; the channel decides where.
		return allow(p.channelSources(s, c, ch, anywhere), deniedNoGrant)
	}
	if ch != nil {
		if len(p.channelSources(s, FindCapability(CapChannelManage), ch, false)) == 0 {
			return allow(nil, deniedNoGrant)
		}
		if !ch.Public && ProtectedOnPrivateChannels(c.Name) && !p.Administers(s) {
			return allow(nil, deniedNeedsAdmin)
		}
	}
	return allow(sources, "")
}

// audienceSources decides reading and writing in a channel that has an audience
// of its own, which replaces the channel rules. A fort-wide channel is left to
// the rules for public channels.
func (p *Policy) audienceSources(s Subject, c *Capability, ch ChannelInfo, res Resolver) (sources []GrantSource, denied string, decided bool) {
	source := func(who string) []GrantSource {
		return []GrantSource{{
			Kind: "audience", MatchedPrincipal: who, Grant: Grant{Permission: c.Name, Scope: map[string]string{ScopeChannel: ch.Name}},
		}}
	}
	if ch.Audience != domain.AudienceTeam && ch.Audience != domain.AudienceMembers {
		return nil, "", false
	}
	if admin := p.implicitSources(s.Person, c); len(admin) > 0 && c.Name == CapChannelRead {
		if admin[0].Kind == "rule" {
			return admin, "", true
		}
		return source(admin[0].MatchedPrincipal), "", true
	}
	if ch.Audience == domain.AudienceTeam {
		if inTeamID(p.teams, ch.AudienceTeamID, s.Person) {
			return source(teamPrefix + ch.AudienceTeamID), "", true
		}
		return nil, deniedNoGrant, true
	}
	if res.IsMember(ch, s.Username) {
		return source(s.Username), "", true
	}
	return nil, deniedNotMember, true
}

// ProtectedOnPrivateChannels reports whether a capability needs an admin (see
// Administers) as well when the channel is private.
func ProtectedOnPrivateChannels(capability string) bool {
	return capability == CapChannelVisibility || capability == CapChannelTeam || capability == CapChannelDefault
}

// groupSource is the grant that an administrative group has without a rule.
func groupSource(group string) GrantSource {
	return GrantSource{Kind: group, MatchedPrincipal: groupPrefix + group, Grant: Grant{Permission: "*"}}
}

func ruleSource(id, who string, c *Capability, scope map[string]string) GrantSource {
	return GrantSource{Kind: "rule", Rule: id, MatchedPrincipal: who, Grant: Grant{Permission: c.Name, Scope: scope}}
}

func (p *Policy) channelSources(s Subject, c *Capability, ch *ChannelInfo, anywhere bool) []GrantSource {
	_, _, action, _ := splitPermission(c.Name)
	groups := p.protectedGroups(s.Person)
	if action == "read" || action == "write" {
		groups = p.ordinaryGroups(s.Person)
	}
	var out []GrantSource
	for i, id := range p.channelRuleIDs() {
		r := p.Channels[i]
		if !anywhere && r.Channel != "*" && (ch == nil || !ruleMatchesChannel(r.Channel, ch.UUID, ch.Name)) {
			continue
		}
		scope := map[string]string{ScopeChannel: r.Channel}
		if who := p.matchedPrincipal(r.principals(action), s, groups, false); who != "" {
			out = append(out, ruleSource(id+"/"+action, who, c, scope))
		}
	}
	if (action != "read" && action != "write") || (ch == nil && !anywhere) || (ch != nil && !ch.Public) {
		return out
	}
	if who := p.matchedPrincipal(p.PublicAlways.list(action), s, groups, false); who != "" {
		out = append(out, ruleSource(keyPublicAlways, who, c, nil))
	}
	if ch != nil && p.HasExplicitChannelRule(ch.UUID, ch.Name) {
		return out
	}
	principals := defaultPublicChannelGroups
	if p.PublicChannels != nil {
		principals = p.PublicChannels.Read
		if action == "write" {
			principals = p.PublicChannels.Write
		}
	}
	if who := p.matchedPrincipal(principals, s, groups, false); who != "" {
		out = append(out, ruleSource(ruleIDPublicDefault, who, c, nil))
	}
	return out
}

func (p *Policy) handleSources(s Subject, handle string, anywhere bool) []GrantSource {
	if s.External {
		return nil
	}
	c := FindCapability(CapHandleClaim)
	var out []GrantSource
	claims := func(r HandleRule) string {
		if who := p.matchedPrincipal(r.Claim, s, p.ordinaryGroups(s.Person), false); who != "" {
			return who
		}
		return matchedGlob(r.Claim, s.Username)
	}
	for i, id := range p.handleRuleIDs() {
		r := p.Handles[i]
		if !anywhere {
			if ok, err := path.Match(r.Handle, handle); handle == "" || err != nil || !ok {
				continue
			}
		}
		if who := claims(r); who != "" {
			out = append(out, ruleSource(id+"/claim", who, c, map[string]string{ScopeHandle: r.Handle}))
		}
		if !anywhere {
			return out // the first rule that matches decides
		}
	}
	if handle != "" && p.CanClaimHandle(s.Person, handle) {
		out = append(out, ruleSource(ruleIDDefault, DefaultHandleClaimPattern(handle), c, map[string]string{ScopeHandle: handle}))
	}
	return out
}

func matchedGlob(entries []string, username string) string {
	for _, entry := range entries {
		if strings.HasPrefix(entry, groupPrefix) || strings.HasPrefix(entry, teamPrefix) || !strings.ContainsAny(entry, "*?[") {
			continue
		}
		if ok, err := path.Match(entry, username); err == nil && ok {
			return entry
		}
	}
	return ""
}

func (p *Policy) dmSources(s Subject, to string, anywhere bool, res Resolver) []GrantSource {
	var target Subject
	if to != "" {
		target = res.Subject(to)
	}
	if s.isAgent() && effectiveType(target.Type) != domain.IdentityTypeService {
		return p.agentDMSources(s, to, anywhere, res)
	}
	if to != "" && !p.CanMessage(s.Person, target.Person) {
		return nil
	}
	var out []GrantSource
	if to != "" || anywhere {
		out = p.dmRuleSources(s, target, anywhere)
	} else {
		for _, src := range p.dmRuleSources(s, target, true) {
			if src.Grant.Scope[ScopeTo] == "*" {
				out = append(out, src)
			}
		}
	}
	// The default, which includes being teammates, isn't there for strict senders.
	if len(out) == 0 && !p.IsStrictSender(s.Person) && (to != "" || (p.DMs == nil && p.hasOwnGrant(s.Person))) {
		out = append(out, ruleSource(ruleIDDefault, s.Username, FindCapability(CapDMSend), nil))
	}
	return out
}

// dmRuleSources returns the dms rules that lead from s to target, or to anyone.
func (p *Policy) dmRuleSources(s, target Subject, anyone bool) []GrantSource {
	var out []GrantSource
	from := p.ordinaryGroups(s.Person)
	for i, r := range p.DMs {
		who := p.matchedPrincipal(r.From, s, from, false)
		if who == "" {
			continue
		}
		for _, entry := range r.To {
			if anyone || p.matchedPrincipal([]string{entry}, target, p.protectedGroups(target.identity()), false) != "" {
				out = append(out, ruleSource(fmt.Sprintf("%s/%d", sectionDMs, i), who, FindCapability(CapDMSend), map[string]string{ScopeTo: entry}))
			}
		}
	}
	return out
}

// namedSources covers wake and prompts, whose lists each give one capability.
func (p *Policy) namedSources(s Subject, c *Capability) []GrantSource {
	id, entries := p.namedList(c.Name)
	if who := p.matchedPrincipal(entries, s, p.protectedGroups(s.Person), false); who != "" {
		return []GrantSource{ruleSource(id, who, c, nil)}
	}
	return nil
}

func (p *Policy) namedList(capability string) (id string, entries []string) {
	switch capability {
	case CapWakeSubscribe:
		if p.Wake != nil {
			entries = p.Wake.Subscribers
		}
		return sectionWake + "/subscribers", entries
	case CapWakeTrigger:
		if p.Wake != nil {
			entries = p.Wake.Callers
		}
		return sectionWake + "/callers", entries
	default:
		if p.Prompts != nil {
			entries = p.Prompts.Resolvers
		}
		return sectionPrompts + "/resolvers", entries
	}
}

// teamGrants reports whether any rule gives the capability to a team.
func (p *Policy) teamGrants(c *Capability) bool { return len(p.TeamsGranted(c)) > 0 }

// givesCapability reports whether a grant gives c: by itself, or by making an
// administrator.
func (p *Policy) givesCapability(g Grant, c *Capability) bool {
	if grantMatches(g.Permission, c) {
		return true
	}
	if c.ExplicitOnly || p.rulesPending {
		return false
	}
	return grantMatches(g.Permission, FindCapability(CapPolicyAdmin)) ||
		(!c.SuperAdminOnly() && grantMatches(g.Permission, FindCapability(CapPolicyDelegate)))
}

// TeamsGranted returns the "team:<slug>" principals of rules that give c, also
// by making the team administrators.
func (p *Policy) TeamsGranted(c *Capability) []string {
	var out []string
	for _, r := range p.sharedRules() {
		if !slices.ContainsFunc(r.Capabilities, func(g Grant) bool { return p.givesCapability(g, c) }) {
			continue
		}
		for _, who := range r.Principals {
			if strings.HasPrefix(who, teamPrefix) && !slices.Contains(out, who) {
				out = append(out, who)
			}
		}
	}
	slices.Sort(out)
	return out
}

// RunAssertions runs the document's own tests.
func (p *Policy) RunAssertions(res Resolver) (results []AssertionResult, passed bool) {
	passed = true
	for i, t := range p.Tests {
		s := res.Subject(t.Principal)
		run := func(perms []string, want bool) {
			for _, perm := range perms {
				c := FindCapability(perm)
				if c == nil {
					passed = false
					continue
				}
				d := p.Decide(s, c, t.Resource, false, res)
				r := AssertionResult{
					TestIndex: i, TestName: t.Name, Principal: t.Principal, Resource: t.Resource, Permission: c.Name,
					WantAllowed: want, Allowed: d.Allowed, Passed: d.Allowed == want, Sources: d.Sources,
				}
				passed = passed && r.Passed
				results = append(results, r)
			}
		}
		run(t.Allow, true)
		run(t.Deny, false)
	}
	return results, passed
}
