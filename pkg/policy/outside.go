// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// OutsidePrefixes mark the callers of an additional OIDC issuer, such as
// outside testers. Each is put before the name the issuer gives. Username may be
// empty: then nothing about a username tells who is an outsider.
type OutsidePrefixes struct {
	Subject  string
	Username string
	Group    string
}

// DefaultOutsidePrefixes apply when an additional issuer sets none, and to
// policy checks when no additional issuer is configured.
var DefaultOutsidePrefixes = OutsidePrefixes{Subject: "tester:", Group: "tester:"}

func (o OutsidePrefixes) names(entry string) bool {
	if group, ok := strings.CutPrefix(entry, groupPrefix); ok {
		return strings.HasPrefix(group, o.Group)
	}
	if entry == "*" || strings.HasPrefix(entry, teamPrefix) {
		return false
	}
	if strings.HasPrefix(entry, o.Subject) {
		return true
	}
	if o.Username == "" {
		return false
	}
	// A short pattern such as "t*" takes in every "t-" username.
	if prefix, ok := principalPrefix(entry); ok && strings.HasPrefix(o.Username, prefix) {
		return true
	}
	return strings.HasPrefix(entry, o.Username)
}

// isOutsideSubject reports whether subject belongs to a caller of one of the
// issuers, or to one with the default prefix.
func isOutsideSubject(subject string, outside []OutsidePrefixes) bool {
	return strings.HasPrefix(subject, DefaultOutsidePrefixes.Subject) ||
		slices.ContainsFunc(outside, func(o OutsidePrefixes) bool { return o.Subject != "" && strings.HasPrefix(subject, o.Subject) })
}

// namesOutsider reports whether entry names callers of one of the issuers
// directly or by a username pattern, with the default prefixes when none is
// given.
func namesOutsider(entry string, outside []OutsidePrefixes) bool {
	if len(outside) == 0 {
		return DefaultOutsidePrefixes.names(entry)
	}
	return slices.ContainsFunc(outside, func(o OutsidePrefixes) bool { return o.names(entry) })
}

// CheckOutsiders refuses group names and groups, channels, public_channels and
// public_channels_always entries that name outside users directly: that counts as a grant of their own (see
// hasOwnGrant), which lifts their DM and directory limits. Naming them in dms,
// prompts or directory is the deliberate way to widen those, and naming them in
// strict_senders only restricts them.
func (p *Policy) CheckOutsiders(outside ...OutsidePrefixes) error {
	if _, found := p.withoutOutsiders(outside); len(found) > 0 {
		return fmt.Errorf("%s: outside users get channels only through team:<slug>; "+
			"naming them directly lifts their DM and directory limits", found[0])
	}
	return nil
}

// withoutOutsiders returns p without the entries that CheckOutsiders refuses,
// and those entries. The rules themselves stay, so a channel a rule governs does
// not fall back to the public default; a group goes only if its own name is
// refused. p is not changed.
func (p *Policy) withoutOutsiders(outside []OutsidePrefixes) (*Policy, []string) {
	if p == nil {
		return nil, nil
	}
	var found []string
	strip := func(entries []string) []string {
		return slices.DeleteFunc(slices.Clone(entries), func(entry string) bool {
			if !namesOutsider(entry, outside) {
				return false
			}
			found = append(found, entry)
			return true
		})
	}
	cp := *p
	cp.Groups = maps.Clone(p.Groups)
	for _, name := range slices.Sorted(maps.Keys(p.Groups)) {
		// Losing its outside members must not make them less restricted.
		if slices.Contains(p.StrictSenders, groupPrefix+name) {
			for _, m := range p.Groups[name] {
				if namesOutsider(m, outside) {
					cp.StrictSenders = append(slices.Clone(cp.StrictSenders), m)
				}
			}
		}
		// Outside users' login tokens carry groups of this name.
		if entry := groupPrefix + name; namesOutsider(entry, outside) {
			found = append(found, entry)
			delete(cp.Groups, name)
			continue
		}
		cp.Groups[name] = strip(p.Groups[name])
	}
	cp.Channels = slices.Clone(p.Channels)
	for i, r := range cp.Channels {
		cp.Channels[i].Read, cp.Channels[i].Write = strip(r.Read), strip(r.Write)
		cp.Channels[i].Share, cp.Channels[i].Manage = strip(r.Share), strip(r.Manage)
	}
	if r := p.PublicChannels; r != nil {
		cp.PublicChannels = &PublicChannelRule{Read: strip(r.Read), Write: strip(r.Write)}
	}
	if r := p.PublicAlways; r != nil {
		cp.PublicAlways = &PublicChannelRule{Read: strip(r.Read), Write: strip(r.Write)}
	}
	if len(found) == 0 {
		return p, nil
	}
	return &cp, found
}
