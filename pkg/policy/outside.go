// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"slices"
	"strings"
)

// OutsidePrefixes mark the callers of an additional OIDC issuer, such as
// outside testers. Each is put before the name the issuer gives.
type OutsidePrefixes struct {
	Subject  string
	Username string
	Group    string
}

// DefaultOutsidePrefixes apply when an additional issuer sets none, and to
// policy checks when no additional issuer is configured.
var DefaultOutsidePrefixes = OutsidePrefixes{Subject: "tester:", Username: "t-", Group: "tester:"}

func (o OutsidePrefixes) names(entry string) bool {
	if group, ok := strings.CutPrefix(entry, groupPrefix); ok {
		return strings.HasPrefix(group, o.Group)
	}
	if entry == "*" || strings.HasPrefix(entry, teamPrefix) {
		return false
	}
	return strings.HasPrefix(entry, o.Subject) || strings.HasPrefix(entry, o.Username)
}

// namesOutsider reports whether entry names callers of one of the issuers
// directly, with the default prefixes when none is given.
func namesOutsider(entry string, outside []OutsidePrefixes) bool {
	if len(outside) == 0 {
		return DefaultOutsidePrefixes.names(entry)
	}
	return slices.ContainsFunc(outside, func(o OutsidePrefixes) bool { return o.names(entry) })
}

// CheckOutsiders refuses channel and public_channels rules that name outside
// users directly: that counts as a grant of their own (see hasOwnGrant), which
// lifts their DM and directory limits. Naming them in dms or directory is the
// deliberate way to widen those.
func (p *Policy) CheckOutsiders(outside ...OutsidePrefixes) error {
	if _, found := p.withoutOutsiders(outside); len(found) > 0 {
		return fmt.Errorf("%s: outside users get channels only through team:<slug>; "+
			"naming them directly lifts their DM and directory limits", found[0])
	}
	return nil
}

// withoutOutsiders returns p without the entries that CheckOutsiders refuses,
// and those entries. The rules themselves stay, so a channel they govern does
// not fall back to the public default. p is not changed.
func (p *Policy) withoutOutsiders(outside []OutsidePrefixes) (*Policy, []string) {
	if p == nil {
		return nil, nil
	}
	var found []string
	strip := func(entries []string) []string {
		var kept []string
		for _, entry := range entries {
			if namesOutsider(entry, outside) {
				found = append(found, entry)
			} else {
				kept = append(kept, entry)
			}
		}
		return kept
	}
	cp := *p
	cp.Channels = slices.Clone(p.Channels)
	for i, r := range cp.Channels {
		cp.Channels[i].Read, cp.Channels[i].Write, cp.Channels[i].Manage = strip(r.Read), strip(r.Write), strip(r.Manage)
	}
	if r := p.PublicChannels; r != nil {
		cp.PublicChannels = &PublicChannelRule{Read: strip(r.Read), Write: strip(r.Write)}
	}
	if len(found) == 0 {
		return p, nil
	}
	return &cp, found
}
