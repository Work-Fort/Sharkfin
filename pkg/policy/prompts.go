// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"strings"
)

// PromptRule controls who may resolve (lock) open questions asked by other
// identities via the a2ui-resolve API, and who may send question and A2UI cards.
//
// Resolvers and Untargeted entries are exact subjects or usernames, a single
// trailing-"*" username prefix, "group:<name>" or "team:<slug>"; a bare "*" and
// "type:<kind>" are not allowed. In each list nil means that it is missing and
// [] that it is empty.
type PromptRule struct {
	Resolvers []string `json:"resolvers,omitempty"`
	// Ask lets the From principals name the To principals in a card's "for".
	Ask []DMRule `json:"ask,omitempty"`
	// Untargeted names the strict senders that may send cards without "for".
	Untargeted []string `json:"untargeted,omitempty"`
}

func (r *PromptRule) validate() error {
	if err := checkNamedPrincipals("prompts.resolvers", r.Resolvers); err != nil {
		return err
	}
	return checkNamedPrincipals("prompts.untargeted", r.Untargeted)
}

func checkNamedPrincipals(list string, entries []string) error {
	for i, entry := range entries {
		where := fmt.Sprintf("%s entry %d", list, i)
		if strings.TrimSpace(entry) == "" {
			return fmt.Errorf("%s: must not be empty", where)
		}
		if strings.ContainsAny(entry, " \t\r\n") {
			return fmt.Errorf("%s (%q): must not contain whitespace", where, entry)
		}
		if entry == "*" {
			return fmt.Errorf("%s: bare \"*\" is not allowed; name principals explicitly", where)
		}
		if strings.HasPrefix(entry, typePrefix) {
			return fmt.Errorf("%s (%q): type:<kind> is not allowed in %s", where, entry, list)
		}
		if err := checkTeamEntry(where, entry); err != nil {
			return err
		}
		if strings.HasPrefix(entry, teamPrefix) {
			continue
		}
		if name, ok := strings.CutPrefix(entry, groupPrefix); ok {
			if name == "" || strings.ContainsAny(name, "*?[") {
				return fmt.Errorf("%s (%q): want group:<name> without wildcards", where, entry)
			}
			continue
		}
		if strings.ContainsAny(entry, "?[") {
			return fmt.Errorf("%s (%q): invalid principal: only a single trailing \"*\" is allowed", where, entry)
		}
		if strings.Contains(entry, "*") {
			if _, ok := principalPrefix(entry); !ok {
				return fmt.Errorf("%s (%q): invalid principal: only a single trailing \"*\" after a non-empty prefix is allowed", where, entry)
			}
		}
	}
	return nil
}

// CanResolvePrompt reports whether the caller may resolve questions asked by
// other identities: an admin, a super admin or a prompts.resolvers principal. It fails
// closed on a nil policy, and login-token groups don't count.
func (p *Policy) CanResolvePrompt(caller Person) bool {
	if p == nil {
		return false
	}
	if p.HoldsEverything(caller) {
		return true
	}
	if p.Prompts == nil || len(p.Prompts.Resolvers) == 0 {
		return false
	}
	return p.matchesPrincipal(p.Prompts.Resolvers, caller, p.protectedGroups(caller))
}

// CanAsk reports whether from may name to in the "for" of a question or A2UI
// card. Strict senders need a prompts.ask rule: neither a shared team nor a dms
// rule is enough. The others may ask teammates, whom the dms rules or their
// default let them message, and whom a prompts.ask rule adds. The limits on
// direct messages of agents don't count here: a card in a direct message is
// checked against those as well.
func (p *Policy) CanAsk(from, to Person) bool {
	if p == nil || p.HoldsEverything(from) {
		return true
	}
	if p.Prompts != nil && p.matchesDirection(p.Prompts.Ask, from, to) {
		return true
	}
	return !p.IsStrictSender(from) && p.mayMessage(from, to)
}

// CanAskUntargeted reports whether from may send a question or A2UI card that
// names nobody in "for", so that anyone may answer. Only strict senders need
// prompts.untargeted for it.
func (p *Policy) CanAskUntargeted(from Person) bool {
	if !p.IsStrictSender(from) {
		return true
	}
	return p.Prompts != nil && p.matchesPrincipal(p.Prompts.Untargeted, from, p.ordinaryGroups(from))
}
