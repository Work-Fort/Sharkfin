// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

var (
	errUnauthorized = errors.New("unauthorized")
	errForbidden    = errors.New("forbidden by policy")
)

// provisionCaller validates the caller identity from ctx, enforces policy-level
// access if a policy reloader is active, upserts the local identity, and syncs
// the resolved RBAC role.
func provisionCaller(ctx context.Context, store domain.Store, polRel *policy.Reloader) (auth.Identity, *domain.Identity, error) {
	caller, ok := auth.IdentityFromContext(ctx)
	if !ok {
		return auth.Identity{}, nil, errUnauthorized
	}

	pol := polRel.Current()
	if pol != nil && !pol.HasAnyAccess(caller.ID, caller.Username, caller.Groups) {
		return auth.Identity{}, nil, errForbidden
	}

	role := caller.Type
	if role == "" {
		role = "user"
	}
	if pol != nil {
		role = pol.ResolvedRole(caller.ID, caller.Username, caller.Groups, caller.Type)
	}

	localIdent, err := store.UpsertIdentity(caller.ID, caller.Username, caller.DisplayName, caller.Type, role)
	if err != nil {
		return auth.Identity{}, nil, err
	}

	if pol != nil && localIdent.Role != role {
		if err := store.SetUserRole(localIdent.Username, role); err != nil {
			log.Warn("policy: failed to sync role", "user", localIdent.Username, "role", role, "err", err)
		} else {
			localIdent.Role = role
		}
	}

	if ch, chErr := store.GetChannelByName("general"); chErr == nil && ch.Public && checkPolicyChannel(polRel, caller, ch.Name, "read") {
		if isMember, mErr := store.IsChannelMember(ch.ID, localIdent.ID); mErr == nil && !isMember {
			if addErr := store.AddChannelMember(ch.ID, localIdent.ID); addErr != nil {
				log.Warn("identity: failed to auto-join general", "user", localIdent.Username, "err", addErr)
			}
		}
	}

	return caller, localIdent, nil
}

// checkPolicyChannel verifies whether caller is allowed to perform action
// ("read", "write", or "manage") on channelName under the active policy.
// When no policy reloader is configured, it returns true (legacy RBAC only).
func checkPolicyChannel(polRel *policy.Reloader, caller auth.Identity, channelName, action string) bool {
	if polRel == nil {
		return true
	}
	pol := polRel.Current()
	if pol == nil {
		return true
	}
	return pol.CanChannel(caller.ID, caller.Username, caller.Groups, channelName, action)
}
