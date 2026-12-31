// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"slices"
	"strings"
)

// DMRule lets the From principals open and write in direct messages with, and
// address question cards to, the To principals. It gives the To principals
// nothing in return. Entries are principals as in channel rules ("*",
// "group:<name>", "team:<slug>", subject, username or prefix-"*"). For To
// entries only groups defined in the policy count, since login-token groups of
// other identities are not known.
//
// Members of the same Hive team may always message each other, except that
// strict senders (see IsStrictSender) need a rule for it. As an entry of
// prompts.ask, a rule covers cards only, and as one of agent_dms only direct
// messages between agents.
type DMRule struct {
	From []string `json:"from"`
	To   []string `json:"to"`
}

// DirectoryRule names who may see every user, agent, handle and mention group.
// Everyone else sees only identities they share a team or a channel with.
type DirectoryRule struct {
	Read []string `json:"read,omitempty"`
}

// Person identifies a caller or a target of a policy decision.
type Person struct {
	Subject  string
	Username string
	// Type is the identity type Sharkfin stores (user, agent or service), never
	// one that a request or a username suggests. Empty counts as a user.
	Type string
	// External marks people from an additional OIDC issuer. That issuer picks
	// their usernames, so only their namespaced subject and groups count.
	External bool
	// TokenGroups are the groups the caller's login token asserts. They never
	// give a protected right: a super_admin or admin role, share or manage on
	// a channel, wake or prompts.resolvers. Leave empty for targets.
	TokenGroups []string
	// Granted are groups Sharkfin itself vouches for: the scopes of an API key
	// and the super_admin group of a stored super admin. They count like
	// membership in the policy's groups. Never put token claims here.
	Granted []string
}

// GrantName returns the username as far as it can give the person any right. It
// is empty for external people, whose username may equal that of an internal
// user or agent. Every check of a rule or a team must use it, not Username.
func (w Person) GrantName() string {
	if w.External {
		return ""
	}
	return w.Username
}

// identity returns only who the person is, without the groups of a sign-in.
func (w Person) identity() Person {
	return Person{Subject: w.Subject, Username: w.Username, Type: w.Type, External: w.External}
}

// DenyAll returns a policy that grants nothing to anyone, not even to callers
// with groups in their login token. It stands in for a missing policy when one
// is required.
func DenyAll() *Policy {
	return &Policy{Groups: map[string][]string{}, denyAll: true}
}

// DeniesAll reports whether p is the DenyAll stand-in.
func (p *Policy) DeniesAll() bool { return p != nil && p.denyAll }

// IsStrictSender reports whether strict_senders names the person: then only an
// explicit rule lets them message somebody or send a card. Being teammates, the
// defaults for a missing section, and dms rules for cards don't count for them.
// Everybody else is unaffected by the section. Admins and super admins are never strict.
func (p *Policy) IsStrictSender(from Person) bool {
	return p != nil && !p.HoldsEverything(from) && len(p.StrictSenders) > 0 &&
		p.matchesPrincipal(p.StrictSenders, from, p.ordinaryGroups(from))
}

// mayMessage is CanMessage without the rules for agents, which are only about
// direct messages: cards in channels go by this (see CanAsk). Admins and super
// admins always may. Strict senders need a dms rule. Of the others, teammates always
// may, and otherwise the dms rules decide; without a dms section, everyone may
// except callers whose access comes only from a team or "*", unless the policy
// lets "*" read every channel (see hasOwnGrant).
func (p *Policy) mayMessage(from, to Person) bool {
	if p == nil || p.HoldsEverything(from) {
		return true
	}
	if !p.IsStrictSender(from) {
		if p.ShareTeam(from, to) {
			return true
		}
		if p.DMs == nil {
			return p.hasOwnGrant(from)
		}
	}
	return p.matchesDirection(p.DMs, from, to)
}

// matchesDirection reports whether a rule leads from one person to the other.
func (p *Policy) matchesDirection(rules []DMRule, from, to Person) bool {
	fromGroups := p.ordinaryGroups(from)
	toGroups := p.ordinaryGroups(to.identity())
	return slices.ContainsFunc(rules, func(r DMRule) bool {
		return p.matchesPrincipal(r.From, from, fromGroups) &&
			p.matchesPrincipal(r.To, to, toGroups)
	})
}

// CanReadDirectory reports whether the caller may see every identity. Without a
// directory section, everyone may except callers whose access comes only from a
// team or "*", unless the policy lets "*" read every channel (see hasOwnGrant).
func (p *Policy) CanReadDirectory(caller Person) bool {
	if p == nil || p.HoldsEverything(caller) {
		return true
	}
	if p.Directory == nil {
		return p.hasOwnGrant(caller)
	}
	return p.matchesPrincipal(p.Directory.Read, caller,
		p.ordinaryGroups(caller))
}

// ShareTeam reports whether both people are in the same Hive team.
func (p *Policy) ShareTeam(a, b Person) bool {
	return p != nil && p.teams != nil && p.teams.ShareTeam(a.Subject, a.GrantName(), b.Subject, b.GrantName())
}

// HasOwnGrant reports whether the caller is more than an outsider to the
// policy: an admin or super admin, or someone with access of its own (see hasOwnGrant).
// Without a policy everyone is.
func (p *Policy) HasOwnGrant(caller Person) bool {
	return p == nil || p.HoldsEverything(caller) || p.hasOwnGrant(caller)
}

// hasOwnGrant reports whether the caller has access of its own: a group the
// policy knows, or its name in a channel rule. It is false for callers that
// only get in through a "team:" or "*" entry, such as outside testers, and for
// login-token groups the policy never mentions.
//
// A policy that lets "*" read channel "*" is open to all, so it is true for
// everyone. "*" on a named channel, on a narrower pattern or in public_channels
// doesn't count: one shared channel must not show outside testers everyone.
func (p *Policy) hasOwnGrant(caller Person) bool {
	var principals []string
	for _, r := range p.Channels {
		if r.Channel == "*" && slices.Contains(r.Read, "*") {
			return true
		}
		principals = slices.Concat(principals, r.Read, r.Write, r.Share, r.Manage)
	}
	if p.PublicChannels != nil {
		principals = slices.Concat(principals, p.PublicChannels.Read, p.PublicChannels.Write)
	}
	principals = slices.Concat(principals, p.PublicAlways.list("read"), p.PublicAlways.list("write"))
	principals = slices.DeleteFunc(principals, func(entry string) bool {
		return entry == "*" || strings.HasPrefix(entry, teamPrefix)
	})
	principals = append(principals, defaultPublicChannelGroups...)
	for name := range p.Groups {
		principals = append(principals, groupPrefix+name)
	}
	return p.matchesPrincipal(principals, caller,
		p.ordinaryGroups(caller))
}

func validatePeople(p *Policy, check func(where string, principals []string) error) error {
	for i, r := range p.DMs {
		where := fmt.Sprintf("dms rule %d", i)
		if len(r.From) == 0 || len(r.To) == 0 {
			return fmt.Errorf("%s: from and to are required", where)
		}
		if err := check(where, slices.Concat(r.From, r.To)); err != nil {
			return err
		}
	}
	if err := validateAgentDMs(p.AgentDMs); err != nil {
		return err
	}
	if err := checkStrictList(keyStrictSenders, p.StrictSenders, check); err != nil {
		return err
	}
	for _, entry := range p.StrictSenders {
		if strings.HasPrefix(entry, teamPrefix) {
			return fmt.Errorf("%s: %q is not allowed: it would restrict nobody while team members can't be looked up; name the senders or a group", keyStrictSenders, entry)
		}
	}
	if p.Prompts != nil {
		for i, r := range p.Prompts.Ask {
			where := fmt.Sprintf("prompts.ask rule %d", i)
			if len(r.From) == 0 || len(r.To) == 0 {
				return fmt.Errorf("%s: from and to are required", where)
			}
			if err := checkStrictList(where, slices.Concat(r.From, r.To), check); err != nil {
				return err
			}
		}
	}
	if p.Directory != nil {
		return check("directory", p.Directory.Read)
	}
	return nil
}

// checkStrictList is check that also refuses entries that match nobody. In
// strict_senders such a mistake would leave somebody unrestricted.
func checkStrictList(where string, principals []string, check func(where string, principals []string) error) error {
	for _, entry := range principals {
		if strings.TrimSpace(entry) == "" || strings.ContainsAny(entry, " \t\r\n") || entry == groupPrefix || strings.HasPrefix(entry, typePrefix) {
			return fmt.Errorf("%s: invalid principal %q", where, entry)
		}
	}
	return check(where, principals)
}
