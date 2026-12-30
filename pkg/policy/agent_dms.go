// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	keyAgentDMs = "agent_dms"
	// anyAgent names every agent in agent_dms.
	anyAgent = typePrefix + domain.IdentityTypeAgent
)

func (w Person) isAgent() bool { return effectiveType(w.Type) == domain.IdentityTypeAgent }

// CanMessage reports whether from may open a direct message with to and write
// in it. It says nothing about the other direction. Their Type decides how:
//
//   - Agent to agent: only an agent_dms rule allows it (see agentMayMessageAgent).
//   - Agent to person: the person's rights decide (see agentMayMessagePerson).
//   - Everybody else: teammates, the dms rules or their default (see mayMessage).
func (p *Policy) CanMessage(from, to Person) bool {
	if from.isAgent() {
		switch effectiveType(to.Type) {
		case domain.IdentityTypeAgent:
			return p.agentMayMessageAgent(from, to)
		case domain.IdentityTypeUser:
			return p.agentMayMessagePerson(from, to)
		}
	}
	return p.mayMessage(from, to)
}

// agentMayMessageAgent needs a rule in agent_dms, which nothing else stands in
// for: not a shared team, a missing dms section, a dms rule or a missing
// policy. A strict sender needs its dms rule as well. A super admin always may.
// Login-token groups don't count, since the opt-in is the operator's.
func (p *Policy) agentMayMessageAgent(from, to Person) bool {
	if p == nil {
		return false
	}
	if p.IsSuperAdmin(from) {
		return true
	}
	if p.IsStrictSender(from) && !p.matchesDirection(p.DMs, from, to) {
		return false
	}
	return slices.ContainsFunc(p.AgentDMs, func(r DMRule) bool {
		return p.matchedAgent(r.From, from) != "" && p.matchedAgent(r.To, to.identity()) != ""
	})
}

// matchedAgent returns the entry of an agent_dms list that names an agent.
func (p *Policy) matchedAgent(entries []string, agent Person) string {
	return p.matchedPrincipal(entries, Subject{Person: agent, Kind: domain.IdentityTypeAgent}, p.protectedGroups(agent), true)
}

// agentMayMessagePerson lets an agent message the people who may message it,
// whoever starts. The agent's own rights don't count, except that a strict
// sender also needs its dms rule. A super admin always may.
func (p *Policy) agentMayMessagePerson(agent, person Person) bool {
	if p == nil || p.IsSuperAdmin(agent) {
		return true
	}
	if p.IsStrictSender(agent) && !p.matchesDirection(p.DMs, agent, person) {
		return false
	}
	return p.absentMayMessage(person.absent(), agent)
}

// absent returns the person as far as Sharkfin can tell without their sign-in:
// no login-token groups, and of the granted ones only super_admin, which it
// stores. The scopes of an API key belong to the key.
func (w Person) absent() Person {
	out := w.identity()
	if slices.Contains(w.Granted, domain.RoleSuperAdmin) {
		out.Granted = []string{domain.RoleSuperAdmin}
	}
	return out
}

// absentMayMessage is mayMessage for a person who isn't the caller, so whose
// login token isn't known. It is false when only the token could tell. A group
// in strict_senders may be one of the token's, and then only a dms rule that
// names the person in another way settles it.
func (p *Policy) absentMayMessage(person, to Person) bool {
	if p.mayBeStrict(person) {
		return p.matchesDirection(p.DMs, person, to)
	}
	return p.mayMessage(person, to)
}

func (p *Policy) mayBeStrict(person Person) bool {
	return p.IsStrictSender(person) || (!p.IsSuperAdmin(person) &&
		slices.ContainsFunc(p.StrictSenders, func(entry string) bool { return strings.HasPrefix(entry, groupPrefix) }))
}

// validateAgentDMs refuses "*", so that nobody opens direct messages between
// all agents by habit: "type:agent" says it.
func validateAgentDMs(rules []DMRule) error {
	for i, r := range rules {
		where := fmt.Sprintf("%s rule %d", keyAgentDMs, i)
		if len(r.From) == 0 || len(r.To) == 0 {
			return fmt.Errorf("%s: from and to are required", where)
		}
		who := slices.Concat(r.From, r.To)
		if slices.Contains(who, "*") {
			return fmt.Errorf("%s: \"*\" is not allowed; use %q for every agent", where, anyAgent)
		}
		who = slices.DeleteFunc(who, func(entry string) bool { return entry == anyAgent })
		if err := checkNamedPrincipals(where, who); err != nil {
			return err
		}
	}
	return nil
}

// dmRulesTo returns the dms rules that let people message the agent, and so the
// agent message them.
func (p *Policy) dmRulesTo(agent Subject) []GrantSource {
	var out []GrantSource
	groups := p.protectedGroups(agent.identity())
	for i, r := range p.DMs {
		who := p.matchedPrincipal(r.To, agent, groups, false)
		if who == "" {
			continue
		}
		for _, entry := range r.From {
			out = append(out, ruleSource(fmt.Sprintf("%s/%d", sectionDMs, i), who, FindCapability(CapDMSend), map[string]string{ScopeTo: entry}))
		}
	}
	return out
}

// agentDMSources explains CanMessage for an agent and another agent or a
// person. The sources for a person are those of the person's right. Without a
// name it gives the rules that may let the agent message somebody, if anywhere is set;
// no agent may message everyone.
func (p *Policy) agentDMSources(s Subject, to string, anywhere bool, res Resolver) []GrantSource {
	if to == "" && !anywhere {
		return nil
	}
	c := FindCapability(CapDMSend)
	var target Subject
	if to != "" {
		target = res.Subject(to)
		if !p.CanMessage(s.Person, target.Person) {
			return nil
		}
	}
	strict := p.IsStrictSender(s.Person)
	var own []GrantSource
	if strict || to == "" {
		own = p.dmRuleSources(s, target, to == "")
	}
	if strict && len(own) == 0 {
		return nil
	}
	out := own
	if to == "" || target.isAgent() {
		for i, r := range p.AgentDMs {
			from := p.matchedAgent(r.From, s.Person)
			if from == "" {
				continue
			}
			for _, entry := range r.To {
				if to == "" || p.matchedAgent([]string{entry}, target.identity()) != "" {
					out = append(out, ruleSource(fmt.Sprintf("%s/%d", keyAgentDMs, i), from, c, map[string]string{ScopeTo: entry}))
				}
			}
		}
	}
	if to == "" {
		if strict {
			return out
		}
		if p.DMs == nil {
			return append(out, ruleSource(ruleIDDefault, s.Username, c, nil))
		}
		return append(out, p.dmRulesTo(s)...)
	}
	if target.isAgent() {
		return out
	}
	person := Subject{Person: target.absent(), Kind: target.Kind}
	if p.IsSuperAdmin(person.Person) {
		return append(out, GrantSource{Kind: "super_admin", MatchedPrincipal: groupPrefix + domain.RoleSuperAdmin, Grant: Grant{Permission: "*"}})
	}
	if theirs := p.dmRuleSources(person, s, false); len(theirs) > 0 {
		return append(out, theirs...)
	}
	return append(out, ruleSource(ruleIDDefault, person.Username, c, nil))
}
