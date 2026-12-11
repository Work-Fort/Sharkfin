// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"strings"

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
// access if a policy reloader is active, upserts the local identity, syncs
// the resolved RBAC role, and auto-joins any configured public channels.
func provisionCaller(ctx context.Context, store domain.Store, polRel *policy.Reloader, autoJoin ...string) (auth.Identity, *domain.Identity, error) {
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

	channels := autoJoin
	if len(channels) == 0 {
		channels = []string{"general"}
	}
	seen := make(map[string]bool, len(channels))
	for _, rawSpec := range channels {
		name, level := parseAutoJoinSpec(rawSpec)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if ch, chErr := store.GetChannelByName(name); chErr == nil && ch.Public && checkPolicyChannel(polRel, caller, ch.Name, "read") {
			if isMember, mErr := store.IsChannelMember(ch.ID, localIdent.ID); mErr == nil && !isMember {
				if addErr := store.SetChannelNotifyLevel(ch.ID, localIdent.ID, level); addErr != nil {
					log.Warn("identity: failed to auto-join channel", "user", localIdent.Username, "channel", ch.Name, "level", level, "err", addErr)
				}
			}
		}
	}

	return caller, localIdent, nil
}

// parseAutoJoinSpec parses "channel" or "channel:level" into (channelName, level).
// Bare entries default to domain.NotifyAll; invalid levels log a warning and fall back to domain.NotifyAll.
func parseAutoJoinSpec(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	left, right, hasColon := strings.Cut(trimmed, ":")
	name := strings.TrimSpace(left)
	if name == "" {
		return "", ""
	}
	level := domain.NotifyAll
	if hasColon {
		cand := strings.ToLower(strings.TrimSpace(right))
		if domain.ValidNotifyLevel(cand) {
			level = cand
		} else {
			log.Warn("auto-join: invalid notify level, defaulting to all", "channel", name, "level", right)
		}
	}
	return name, level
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
