// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// DelegatedContext is what the check of a delegated admin's draft needs to know
// besides the two policies.
type DelegatedContext struct {
	// Admins are the known administrators of either tier, with the groups of
	// their current sign-ins.
	Admins []Person
	// People are all known people, with the groups of their current sign-ins
	// and the scopes of their API keys.
	People []Person
	// IsAdmin reports whether a name or subject belongs to an administrator.
	// It also covers those who never signed in.
	IsAdmin func(entry string) bool
	// Channel finds the channel a rule's name or UUID stands for.
	Channel func(ref string) (ChannelInfo, bool)
	// HandleTaken reports whether somebody holds or held a handle, or it is
	// reserved for a team or another name.
	HandleTaken func(handle string) bool
	// TeamsKnown reports whether team members can be looked up now.
	TeamsKnown bool
}

// lockedGroups are the groups whose members are administrators.
var lockedGroups = []string{domain.RoleSuperAdmin, domain.RoleAdmin}

// modeledKeys are the document keys that CheckDelegated compares part by part.
// A change to any other key needs a super admin.
var modeledKeys = []string{"groups", sectionChannels, sectionHandles, sectionDMs, "autocomplete", keyRules, keyTests}

type delegatedCheck struct {
	DelegatedContext
	before, after *Policy
}

// CheckDelegated reports why a delegated admin may not replace the policy
// before, with the document beforeRaw, by after: nil when every change is a
// routine one. The rules are those of "Delegated replace" in Proto's
// docs/policy-v1.md, and only what was approved as routine passes.
func CheckDelegated(before *Policy, beforeRaw []byte, after *Policy, afterRaw []byte, ctx DelegatedContext) error {
	if before == nil {
		return fmt.Errorf("only super_admin can save the first policy")
	}
	c := &delegatedCheck{DelegatedContext: ctx, before: before, after: after}
	for _, check := range []func() error{c.groups, c.rules, c.tests, c.channels, c.handles, c.dms, c.autocomplete} {
		if err := check(); err != nil {
			return err
		}
	}
	return checkOtherKeys(beforeRaw, afterRaw)
}

func memberSet(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return slices.Compact(out)
}

// applies reports whether any entry names an administrator under p: directly,
// by a pattern, or through a group or team. Groups that the policy doesn't
// define come from sign-ins, so they may contain one.
func (c *delegatedCheck) applies(p *Policy, entries []string) string {
	for _, entry := range entries {
		switch {
		case entry == "*":
			return entry
		case strings.HasPrefix(entry, groupPrefix):
			name := strings.TrimPrefix(entry, groupPrefix)
			members, defined := p.Groups[name]
			if !defined || slices.Contains(lockedGroups, name) || c.applies(p, directMembers(members)) != "" {
				return entry
			}
		case strings.HasPrefix(entry, teamPrefix):
			if !c.TeamsKnown || p.teams == nil {
				return entry
			}
		case c.IsAdmin != nil && c.IsAdmin(entry):
			return entry
		}
		for _, admin := range c.Admins {
			if p.matchesPrincipal([]string{entry}, admin, p.ordinaryGroups(admin)) ||
				(!admin.External && matchedGlob([]string{entry}, admin.Username) != "") {
				return entry
			}
		}
	}
	return ""
}

func (c *delegatedCheck) groups() error {
	names := memberSet(slices.Concat(slices.Collect(maps.Keys(c.before.Groups)), slices.Collect(maps.Keys(c.after.Groups))))
	for _, name := range lockedGroups {
		if !slices.Equal(memberSet(c.before.Groups[name]), memberSet(c.after.Groups[name])) {
			return fmt.Errorf("only super_admin can modify groups.%s", name)
		}
	}
	for _, name := range names {
		old, hadOld := c.before.Groups[name]
		now, hasNow := c.after.Groups[name]
		oldSet, newSet := memberSet(old), memberSet(now)
		if hadOld == hasNow && slices.Equal(oldSet, newSet) {
			continue
		}
		for _, side := range []struct {
			p       *Policy
			members []string
		}{{c.before, old}, {c.after, now}} {
			if who := c.applies(side.p, directMembers(side.members)); who != "" {
				return fmt.Errorf("only super_admin can modify groups.%s: it applies to an administrator (%s)", name, who)
			}
			if c.signedInAdminHas(name) {
				return fmt.Errorf("only super_admin can modify groups.%s: an administrator has it through sign-in", name)
			}
			if why := c.carries(side.p, groupPrefix+name); why != "" {
				return fmt.Errorf("only super_admin can modify groups.%s: %s", name, why)
			}
		}
		for _, m := range slices.Concat(oldSet, newSet) {
			if strings.Contains(m, "*") && slices.Contains(oldSet, m) != slices.Contains(newSet, m) {
				return fmt.Errorf("only super_admin can add or remove the wildcard member %q of groups.%s", m, name)
			}
		}
	}
	return nil
}

func (c *delegatedCheck) signedInAdminHas(group string) bool {
	return slices.ContainsFunc(c.Admins, func(p Person) bool { return slices.Contains(p.TokenGroups, group) })
}

// carries returns why membership in a group gives more than routine rights.
func (c *delegatedCheck) carries(p *Policy, who string) string {
	for _, r := range p.Rules {
		if !slices.Contains(r.Principals, who) {
			continue
		}
		for _, g := range r.Capabilities {
			if mayGrantProtected(g.Permission) {
				return fmt.Sprintf("rule %q gives it the protected capability %s", r.ID, g.Permission)
			}
		}
	}
	for _, capability := range []string{CapWakeSubscribe, CapWakeTrigger, CapPromptResolve} {
		if _, list := p.namedList(capability); slices.Contains(list, who) {
			return "it holds the protected capability " + capability
		}
	}
	if slices.Contains(p.StrictSenders, who) {
		return fmt.Sprintf("%q names it", keyStrictSenders)
	}
	if p.Prompts != nil {
		if slices.Contains(p.Prompts.Untargeted, who) {
			return "prompts.untargeted names it"
		}
		if slices.ContainsFunc(p.Prompts.Ask, func(r DMRule) bool { return slices.Contains(r.From, who) || slices.Contains(r.To, who) }) {
			return "prompts.ask names it"
		}
	}
	for _, r := range p.DMs {
		if !slices.Contains(r.From, who) && !slices.Contains(r.To, who) {
			continue
		}
		if s := c.strictIn(p, r.From); s != "" {
			return fmt.Sprintf("a dms rule for a strict sender (%s) names it", s)
		}
	}
	if slices.Contains(slices.Concat(p.PublicAlways.list("read"), p.PublicAlways.list("write")), who) {
		return fmt.Sprintf("it has access to every public channel through %q", keyPublicAlways)
	}
	for _, r := range p.Channels {
		if slices.Contains(r.Share, who) {
			return fmt.Sprintf("it holds the protected capability %s on %q", CapChannelShare, r.Channel)
		}
		named := !strings.ContainsAny(r.Channel, "*?[\\")
		if slices.Contains(r.Manage, who) && !named {
			return fmt.Sprintf("it manages the channels %q", r.Channel)
		}
		if r.Channel == "*" || !slices.Contains(slices.Concat(r.Read, r.Write, r.Manage), who) {
			continue
		}
		if ch, ok := c.channel(r.Channel); !named || !ok || !ch.Public {
			return fmt.Sprintf("it has access to %q, which is not a named public channel", r.Channel)
		}
	}
	for _, r := range p.Handles {
		if slices.Contains(r.Claim, who) && !strings.ContainsAny(r.Handle, "*?[\\") {
			return fmt.Sprintf("the handle %q is reserved for it", r.Handle)
		}
	}
	return ""
}

func (c *delegatedCheck) rules() error {
	if sameJSON(nonNilRules(c.before.Rules), nonNilRules(c.after.Rules)) {
		return nil
	}
	if err := c.protectedGrants(); err != nil {
		return err
	}
	return fmt.Errorf("only super_admin can change the %q rules", keyRules)
}

func (c *delegatedCheck) protectedGrants() error {
	old := map[string]bool{}
	for _, r := range c.before.Rules {
		b, _ := json.Marshal(r)
		old[string(b)] = true
	}
	for _, r := range c.after.Rules {
		if b, _ := json.Marshal(r); old[string(b)] {
			continue
		}
		for _, g := range r.Capabilities {
			if mayGrantProtected(g.Permission) {
				return fmt.Errorf("only super_admin can grant the protected capability %s (rule %q)", g.Permission, r.ID)
			}
		}
	}
	return nil
}

func nonNilRules(r []Rule) []Rule {
	if r == nil {
		return []Rule{}
	}
	return r
}

func (c *delegatedCheck) tests() error {
	left := slices.Clone(c.after.Tests)
	for _, t := range c.before.Tests {
		i := slices.IndexFunc(left, func(o AssertionTest) bool { return sameJSON(o, t) })
		if i < 0 {
			return fmt.Errorf("only super_admin can change or remove the test %q", t.Name)
		}
		left = slices.Delete(left, i, i+1)
	}
	return nil
}

// diffEntries returns the entries that only one of the lists has, and whether
// the common ones are still in the same order.
func diffEntries[T any](before, after []T) (removed, added []T, sameOrder bool) {
	key := func(v T) string { b, _ := json.Marshal(v); return string(b) }
	count := map[string]int{}
	for _, v := range after {
		count[key(v)]++
	}
	var keptBefore, keptAfter []string
	for _, v := range before {
		if k := key(v); count[k] > 0 {
			count[k]--
			keptBefore = append(keptBefore, k)
		} else {
			removed = append(removed, v)
		}
	}
	count = map[string]int{}
	for _, k := range keptBefore {
		count[k]++
	}
	for _, v := range after {
		if k := key(v); count[k] > 0 {
			count[k]--
			keptAfter = append(keptAfter, k)
		} else {
			added = append(added, v)
		}
	}
	return removed, added, slices.Equal(keptBefore, keptAfter)
}

// channel finds the channel an exact rule pattern matches. A former name
// doesn't count, because rules match current ones.
func (c *delegatedCheck) channel(pattern string) (ChannelInfo, bool) {
	ch, ok := c.Channel(pattern)
	return ch, ok && ruleMatchesChannel(pattern, ch.UUID, ch.Name)
}

func wildcardIn(entries []string) string {
	for _, e := range entries {
		if strings.ContainsAny(e, "*?[") {
			return e
		}
	}
	return ""
}

func (c *delegatedCheck) channels() error {
	removed, added, _ := diffEntries(c.before.Channels, c.after.Channels)
	check := func(p *Policy, r ChannelRule, isNew bool) error {
		where := fmt.Sprintf("the rule for channel %q", r.Channel)
		if strings.ContainsAny(r.Channel, "*?[\\") {
			return fmt.Errorf("only super_admin can change %s: it is a pattern", where)
		}
		if len(r.Share) > 0 {
			return fmt.Errorf("only super_admin can change %s: it gives the protected capability %s", where, CapChannelShare)
		}
		ch, ok := c.channel(r.Channel)
		if ok && !ch.Public {
			return fmt.Errorf("only super_admin can change %s: the channel is private", where)
		}
		if !ok && isNew {
			return fmt.Errorf("only super_admin can change %s: there is no such public channel", where)
		}
		who := slices.Concat(r.Read, r.Write, r.Manage)
		if w := wildcardIn(who); w != "" {
			return fmt.Errorf("only super_admin can change %s: it names everyone matching %q", where, w)
		}
		if w := c.applies(p, who); w != "" {
			return fmt.Errorf("only super_admin can change %s: it applies to an administrator (%s)", where, w)
		}
		// Without a rule of its own, the public default opens the channel to
		// everyone it names, administrators included.
		if ok && !isNew && c.before.HasExplicitChannelRule(ch.UUID, ch.Name) && !c.after.HasExplicitChannelRule(ch.UUID, ch.Name) {
			return fmt.Errorf("only super_admin can remove the last rule for channel %q: that opens it to everyone with public access", r.Channel)
		}
		return nil
	}
	for _, r := range removed {
		if err := check(c.before, r, false); err != nil {
			return err
		}
	}
	for _, r := range added {
		if err := check(c.after, r, true); err != nil {
			return err
		}
	}
	return nil
}

func (c *delegatedCheck) handles() error {
	removed, added, sameOrder := diffEntries(c.before.Handles, c.after.Handles)
	if len(removed) > 0 {
		return fmt.Errorf("only super_admin can change the rule for handle %q: the handle is reserved by it", removed[0].Handle)
	}
	if !sameOrder {
		return fmt.Errorf("only super_admin can reorder the handles rules: the first match decides")
	}
	for _, r := range added {
		where := fmt.Sprintf("the rule for handle %q", r.Handle)
		if strings.ContainsAny(r.Handle, "*?[\\") {
			return fmt.Errorf("only super_admin can add %s: it is a pattern", where)
		}
		if c.HandleTaken(r.Handle) {
			return fmt.Errorf("only super_admin can add %s: the handle is held or reserved", where)
		}
		for _, old := range c.before.Handles {
			if old.reserves(r.Handle) {
				return fmt.Errorf("only super_admin can add %s: the rule for %q reserves it", where, old.Handle)
			}
		}
		if w := wildcardIn(r.Claim); w != "" {
			return fmt.Errorf("only super_admin can add %s: it names everyone matching %q", where, w)
		}
		if w := c.applies(c.after, r.Claim); w != "" {
			return fmt.Errorf("only super_admin can add %s: it applies to an administrator (%s)", where, w)
		}
	}
	return nil
}

// strictIn returns the entry of a dms rule's from that names a strict sender
// under p, or that might: a team, or a group that the policy doesn't define.
func (c *delegatedCheck) strictIn(p *Policy, from []string) string {
	if len(p.StrictSenders) == 0 {
		return ""
	}
	var strict []string
	for _, s := range p.StrictSenders {
		name, isGroup := strings.CutPrefix(s, groupPrefix)
		if !isGroup {
			strict = append(strict, s)
			continue
		}
		members, defined := p.Groups[name]
		if !defined { // only sign-ins tell who has it, so it could be anyone
			strict = append(strict, "*")
		}
		strict = append(strict, directMembers(members)...)
	}
	for _, entry := range from {
		names := []string{entry}
		if name, ok := strings.CutPrefix(entry, groupPrefix); ok {
			members, defined := p.Groups[name]
			if !defined || slices.Contains(p.StrictSenders, entry) {
				return entry
			}
			names = directMembers(members)
		}
		for _, name := range names {
			if strings.HasPrefix(name, teamPrefix) ||
				slices.ContainsFunc(strict, func(s string) bool { return principalsOverlap(name, s) }) {
				return entry
			}
		}
		// The same person may be named by subject in one place and by username
		// in the other, or be strict through a sign-in or an API key.
		for _, who := range c.People {
			if p.matchesPrincipal([]string{entry}, who, p.ordinaryGroups(who)) && p.IsStrictSender(who) {
				return entry
			}
		}
	}
	return ""
}

// directMembers returns the members that count: groups don't nest.
func directMembers(members []string) []string {
	return slices.DeleteFunc(slices.Clone(members), func(m string) bool { return strings.HasPrefix(m, groupPrefix) })
}

// principalsOverlap reports whether two entries, each "*", a name or a
// prefix-"*", can name the same person.
func principalsOverlap(a, b string) bool {
	prefixA, wildA := strings.CutSuffix(a, "*")
	prefixB, wildB := strings.CutSuffix(b, "*")
	return a == b || (wildA && strings.HasPrefix(prefixB, prefixA)) || (wildB && strings.HasPrefix(prefixA, prefixB))
}

func (c *delegatedCheck) dms() error {
	removed, added, _ := diffEntries(c.before.DMs, c.after.DMs)
	if (c.before.DMs == nil) != (c.after.DMs == nil) {
		return fmt.Errorf("only super_admin can add or remove the whole dms section: it changes who everyone may message")
	}
	check := func(p *Policy, r DMRule) error {
		for _, side := range []*Policy{c.before, c.after} {
			if s := c.strictIn(side, r.From); s != "" {
				return fmt.Errorf("only super_admin can change a dms rule for a strict sender (%s)", s)
			}
		}
		who := slices.Concat(r.From, r.To)
		if w := wildcardIn(who); w != "" {
			return fmt.Errorf("only super_admin can change a dms rule that names everyone matching %q", w)
		}
		if w := c.applies(p, who); w != "" {
			return fmt.Errorf("only super_admin can change a dms rule that applies to an administrator (%s)", w)
		}
		return nil
	}
	for _, r := range removed {
		if err := check(c.before, r); err != nil {
			return err
		}
	}
	for _, r := range added {
		if err := check(c.after, r); err != nil {
			return err
		}
	}
	return nil
}

func (c *delegatedCheck) autocomplete() error {
	if c.before.HideHandleHolders() != c.after.HideHandleHolders() {
		return fmt.Errorf("only super_admin can change autocomplete.hide_handle_holders")
	}
	return nil // autocomplete.hide is cosmetic
}

// checkOtherKeys refuses changes to every key the checks above don't cover:
// public_channels, public_channels_always, directory, prompts, strict_senders, wake, and those of other services.
func checkOtherKeys(beforeRaw, afterRaw []byte) error {
	read := func(raw []byte) (map[string]any, error) {
		out := map[string]any{}
		if len(bytes.TrimSpace(raw)) == 0 {
			return out, nil
		}
		std, err := hujson.Standardize(slices.Clone(raw))
		if err != nil {
			return nil, fmt.Errorf("standardize hujson: %w", err)
		}
		dec := json.NewDecoder(bytes.NewReader(std))
		dec.UseNumber()
		if err := dec.Decode(&out); err != nil {
			return nil, fmt.Errorf("decode policy: %w", err)
		}
		return out, nil
	}
	before, err := read(beforeRaw)
	if err != nil {
		return err
	}
	after, err := read(afterRaw)
	if err != nil {
		return err
	}
	for _, key := range memberSet(slices.Concat(slices.Collect(maps.Keys(before)), slices.Collect(maps.Keys(after)))) {
		if !slices.Contains(modeledKeys, key) && !reflect.DeepEqual(before[key], after[key]) {
			return fmt.Errorf("only super_admin can change %q", key)
		}
	}
	return nil
}

// CheckProtectedGrants reports the protected capability that a rule of after,
// but none of before, gives. Unlike CheckDelegated it also reads documents that
// aren't valid, so that no spelling of such a grant looks like a mere mistake.
func CheckProtectedGrants(before, after *Policy) error {
	return (&delegatedCheck{before: before, after: after}).protectedGrants()
}
