// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// CheckDelegated reports why an admin who isn't a super admin may not replace
// the policy before by after, or nil. Who is a super admin is the only thing
// they can't change: the members of groups.super_admin, the rules that give
// sharkfin:policy:admin, and the members of the groups that those rules name. before is
// nil for the first policy. after needn't be valid, so that no spelling of such
// a change looks like a mere mistake.
func CheckDelegated(before, after *Policy) error {
	if before == nil {
		before = &Policy{}
	}
	old, now := before.superAdminRules(), after.superAdminRules()
	for _, change := range [][2][]Rule{{now, old}, {old, now}} {
		left := encoded(change[1])
		for _, r := range change[0] {
			i := slices.Index(left, encoded([]Rule{r})[0])
			if i < 0 {
				return fmt.Errorf("only super_admin can add, change or remove a rule that gives %s (rule %q)", CapPolicyAdmin, r.ID)
			}
			left = slices.Delete(left, i, i+1)
		}
	}
	for _, name := range superAdminGroups(slices.Concat(old, now)) {
		if slices.Equal(memberSet(before.Groups[name]), memberSet(after.Groups[name])) {
			continue
		}
		if name == domain.RoleSuperAdmin {
			return fmt.Errorf("only super_admin can modify groups.%s", name)
		}
		return fmt.Errorf("only super_admin can modify groups.%s: a rule gives it %s", name, CapPolicyAdmin)
	}
	return nil
}

// superAdminRules returns the rules that make super admins, or that could be
// read so.
func (p *Policy) superAdminRules() []Rule {
	c := FindCapability(CapPolicyAdmin)
	var out []Rule
	for _, r := range p.Rules {
		if slices.ContainsFunc(r.Capabilities, func(g Grant) bool { return covers(g.Permission, c) }) {
			out = append(out, r)
		}
	}
	return out
}

// superAdminGroups returns the groups whose members the rules make super
// admins, and super_admin itself.
func superAdminGroups(rules []Rule) []string {
	out := map[string]bool{domain.RoleSuperAdmin: true}
	for _, r := range rules {
		for _, who := range r.Principals {
			if name, ok := strings.CutPrefix(who, groupPrefix); ok {
				out[name] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(out))
}

// SuperAdminPrincipals returns everyone whom a rule makes a super admin, with
// the members of its groups in place of those. Groups without members here stay.
func (p *Policy) SuperAdminPrincipals() []string {
	var out []string
	for _, r := range p.superAdminRules() {
		for _, who := range r.Principals {
			name, isGroup := strings.CutPrefix(who, groupPrefix)
			switch {
			case name == domain.RoleSuperAdmin && isGroup:
			case isGroup && len(p.Groups[name]) > 0:
				out = append(out, p.Groups[name]...)
			default:
				out = append(out, who)
			}
		}
	}
	return memberSet(out)
}

func encoded(rules []Rule) []string {
	out := make([]string, len(rules))
	for i, r := range rules {
		b, _ := json.Marshal(r)
		out[i] = string(b)
	}
	return out
}

func memberSet(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return slices.Compact(out)
}
