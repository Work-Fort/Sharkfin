// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"slices"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// audienceAllows decides reading and writing in a channel that has an audience
// of its own. It replaces the policy's channel rules, so a provisioned channel
// needs none, and no rule can let others in:
//
//   - team: whoever is in the Hive team now. Without a usable team list nobody is.
//   - members: the callers' membership checks decide, as for every private
//     channel.
//   - fort: never callers of an additional OIDC issuer. For the others it
//     leaves the decision to the policy, like for any public channel.
//
// Admins and super admins read every channel. A policy that denies everyone still does.
func audienceAllows(polRel *policy.Reloader, caller auth.Identity, access domain.ChannelAccess, action string) (allowed, decided bool) {
	if access.Audience == "" || (action != "read" && action != "write") {
		return false, false
	}
	pol := polRel.Current()
	if pol.DeniesAll() {
		return false, true
	}
	admin := !caller.External && slices.ContainsFunc(caller.Granted, func(g string) bool { return g == domain.RoleSuperAdmin || g == domain.RoleAdmin })
	if pol != nil {
		admin = pol.HoldsEverything(caller.Principal())
	}
	switch access.Audience {
	case domain.AudienceMembers:
		return true, true
	case domain.AudienceTeam:
		return polRel.InTeamID(access.TeamID, caller.Principal()) || (admin && action == "read"), true
	case domain.AudienceFort:
		if caller.External {
			return false, true
		}
		return false, false
	}
	return false, true // an audience of a newer version
}
