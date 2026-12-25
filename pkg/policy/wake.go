// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// WakeRule controls the outbound offline_mention wake event stream
// (GET /api/v1/wake/events).
//
// Subscribers and Callers entries are exact subjects or usernames, a single
// trailing-"*" username prefix, "group:<name>" or "team:<slug>"; a bare "*" is
// not allowed. Targets additionally accept "type:user|agent|service" and "*".
type WakeRule struct {
	// Subscribers may connect to the wake stream (super_admin always may).
	Subscribers []string `json:"subscribers,omitempty"`
	// Callers are the senders whose direct @mentions or DMs to an offline
	// identity emit wake events. Empty means no wake events at all.
	Callers []string `json:"callers,omitempty"`
	// Targets restricts which offline identities may be woken. Empty means
	// every active identity.
	Targets []string `json:"targets,omitempty"`
}

func (r *WakeRule) validate() error {
	check := func(field string, entries []string, allowTargets bool) error {
		for i, entry := range entries {
			where := fmt.Sprintf("wake.%s entry %d", field, i)
			if strings.TrimSpace(entry) == "" {
				return fmt.Errorf("%s: must not be empty", where)
			}
			if strings.ContainsAny(entry, " \t\r\n") {
				return fmt.Errorf("%s (%q): must not contain whitespace", where, entry)
			}
			if entry == "*" {
				if allowTargets {
					continue
				}
				return fmt.Errorf("%s: bare \"*\" is not allowed; name principals explicitly", where)
			}
			if kind, ok := strings.CutPrefix(entry, typePrefix); ok {
				if !allowTargets {
					return fmt.Errorf("%s (%q): type:<kind> is only allowed in wake.targets", where, entry)
				}
				if err := domain.ValidateIdentityType(kind); err != nil {
					return fmt.Errorf("%s (%q): want type:user, type:agent or type:service", where, entry)
				}
				continue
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
	if err := check("subscribers", r.Subscribers, false); err != nil {
		return err
	}
	if err := check("callers", r.Callers, false); err != nil {
		return err
	}
	return check("targets", r.Targets, true)
}

// ordinaryGroups returns every group of the caller, including those its login
// token asserts. Use it only for rights that aren't protected.
func (p *Policy) ordinaryGroups(caller Person) map[string]struct{} {
	return p.groupSet(caller, slices.Concat(caller.TokenGroups, caller.Granted))
}

// protectedGroups returns the caller's groups that count for protected rights:
// those the policy puts the caller in and those Sharkfin granted. Whoever runs
// the identity provider must not be able to hand out these rights, so
// login-token groups are left out.
func (p *Policy) protectedGroups(caller Person) map[string]struct{} {
	return p.groupSet(caller, caller.Granted)
}

func (p *Policy) groupSet(caller Person, extra []string) map[string]struct{} {
	groups := p.EffectiveGroups(caller.Subject, caller.Username, extra)
	set := make(map[string]struct{}, len(groups))
	for _, g := range groups {
		set[g] = struct{}{}
	}
	return set
}

// CanSubscribeWake reports whether the caller may connect to the wake event
// stream: super_admin or a wake.subscribers principal. Login-token groups don't
// count.
func (p *Policy) CanSubscribeWake(caller Person) bool {
	if p == nil {
		return false
	}
	if p.IsSuperAdmin(caller) {
		return true
	}
	if p.Wake == nil || len(p.Wake.Subscribers) == 0 {
		return false
	}
	return p.matchesPrincipal(p.Wake.Subscribers, caller.Subject, caller.Username, p.protectedGroups(caller))
}

// CanTriggerWake reports whether a message from the sender may emit wake
// events. It fails closed: without wake.callers nobody (not even super_admin)
// triggers wake events. Login-token groups don't count.
func (p *Policy) CanTriggerWake(caller Person) bool {
	if p == nil || p.Wake == nil || len(p.Wake.Callers) == 0 {
		return false
	}
	return p.matchesPrincipal(p.Wake.Callers, caller.Subject, caller.Username, p.protectedGroups(caller))
}

// CanWakeTarget reports whether an offline identity may be woken. Without a
// wake rule nobody is; with an empty wake.targets everybody is. Only groups
// defined in the policy count, since login-token groups of other identities
// are not known.
func (p *Policy) CanWakeTarget(subject, username, identityType string) bool {
	if p == nil || p.Wake == nil {
		return false
	}
	if len(p.Wake.Targets) == 0 {
		return true
	}
	var principals []string
	for _, entry := range p.Wake.Targets {
		if kind, ok := strings.CutPrefix(entry, typePrefix); ok {
			if kind == effectiveType(identityType) {
				return true
			}
			continue
		}
		principals = append(principals, entry)
	}
	return p.matchesPrincipal(principals, subject, username, p.protectedGroups(Person{Subject: subject, Username: username}))
}
