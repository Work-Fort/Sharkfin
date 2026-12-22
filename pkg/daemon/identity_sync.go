// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

var (
	errUnauthorized = errors.New("unauthorized")
	errForbidden    = errors.New("forbidden by policy")
)

const defaultAutoJoinSetting = "general:all"

// provisionCaller validates the caller identity from ctx, enforces policy-level
// access if a policy reloader is active, upserts the local identity, syncs
// the resolved RBAC role, enforces bootstrap super_admin guarantees, and
// auto-joins any server-configured public channels.
func provisionCaller(ctx context.Context, store domain.Store, polRel *policy.Reloader, bootstrap ...*auth.BootstrapSuperAdmins) (auth.Identity, *domain.Identity, error) {
	caller, ok := auth.IdentityFromContext(ctx)
	if !ok {
		return auth.Identity{}, nil, errUnauthorized
	}

	// Everything below trusts the username, so refuse a clash first.
	if err := auth.CheckSignIn(store, caller); err != nil {
		return auth.Identity{}, nil, err
	}

	var boot *auth.BootstrapSuperAdmins
	if len(bootstrap) > 0 {
		boot = bootstrap[0]
	}
	isBootstrapSuper := boot.Matches(caller.ID, caller.Username)

	pol := polRel.Current()
	if pol != nil && !isBootstrapSuper && !pol.HasAnyAccess(caller.ID, caller.Username, caller.Groups) && !auth.IsStoredSuperAdmin(store, caller.ID, caller.Username) {
		return auth.Identity{}, nil, errForbidden
	}

	if existing, lookupErr := store.GetIdentityByUsername(caller.Username); lookupErr == nil {
		if existing.IsDeactivated() {
			return auth.Identity{}, nil, errForbidden
		}
		// A certificate's type is only a default, so keep an admin-set service type.
		if caller.AuthMethod == auth.AuthMethodMTLS && existing.Type == domain.IdentityTypeService {
			caller.Type = existing.Type
		}
	}

	role := caller.Type
	if role == "" {
		role = domain.RoleUser
	}
	if isBootstrapSuper {
		role = domain.RoleSuperAdmin
	} else if pol != nil {
		role = pol.ResolvedRole(caller.ID, caller.Username, caller.Groups, caller.Type)
	}

	localIdent, err := store.UpsertIdentity(caller.ID, caller.Username, caller.DisplayName, caller.Type, role)
	if err != nil {
		return auth.Identity{}, nil, err
	}
	if localIdent.IsDeactivated() {
		return auth.Identity{}, nil, errForbidden
	}

	if isBootstrapSuper && localIdent.Role != domain.RoleSuperAdmin {
		if err := store.SetUserRole(localIdent.Username, domain.RoleSuperAdmin); err != nil {
			log.Warn("identity: promote bootstrap super_admin failed", "user", localIdent.Username, "err", err)
		} else {
			localIdent.Role = domain.RoleSuperAdmin
		}
	} else if pol != nil && localIdent.Role != domain.RoleSuperAdmin && localIdent.Role != role {
		if err := store.SetUserRole(localIdent.Username, role); err != nil {
			log.Warn("policy: failed to sync role", "user", localIdent.Username, "role", role, "err", err)
		} else {
			localIdent.Role = role
		}
	}

	if localIdent.Role == domain.RoleSuperAdmin {
		caller = ensureSuperAdminGroups(caller)
	}

	rawSetting, err := store.GetSetting(domain.SettingAutoJoinChannels)
	if err != nil {
		rawSetting = defaultAutoJoinSetting
	}
	seen := make(map[string]bool)
	for _, rawSpec := range strings.Split(rawSetting, ",") {
		name, level := parseAutoJoinSpec(rawSpec)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if ch, chErr := store.GetChannelByRef(name); chErr == nil && ch.Public && !ch.IsArchived() && checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Public, "read") {
			if isMember, mErr := store.IsChannelMember(ch.ID, localIdent.ID); mErr == nil && !isMember {
				if addErr := store.SetChannelNotifyLevel(ch.ID, localIdent.ID, level); addErr != nil {
					log.Warn("identity: failed to auto-join channel", "user", localIdent.Username, "channel", ch.Name, "level", level, "err", addErr)
				}
			}
		}
	}

	return caller, localIdent, nil
}

// validateAndNormalizeSetting validates and normalizes known server settings.
// Empty string clears runtime overrides so server startup flags act as fallback.
func validateAndNormalizeSetting(key, raw string) (string, error) {
	// Seeded OIDC settings decide which keys sign tokens, so only the seed
	// importer may write them. Media signing keys authorize every media URL;
	// only the daemon writes them.
	if strings.HasPrefix(key, domain.LocalOIDCSettingPrefix) || domain.IsSecretSetting(key) {
		return "", fmt.Errorf("setting %q is reserved", key)
	}
	switch key {
	case domain.SettingAutoJoinChannels:
		return validateAndNormalizeAutoJoinSetting(raw)
	case domain.SettingSessionTTL:
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		d, err := time.ParseDuration(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid session_ttl duration %q: %w", trimmed, err)
		}
		if d < time.Minute {
			return "", fmt.Errorf("session_ttl must be at least 1m (got %s)", d)
		}
		return d.String(), nil
	case domain.SettingPresenceTimeout:
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		d, err := time.ParseDuration(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid presence_timeout duration %q: %w", trimmed, err)
		}
		if d < 5*time.Second {
			return "", fmt.Errorf("presence_timeout must be at least 5s (got %s)", d)
		}
		return d.String(), nil
	case domain.SettingAlertmanagerChannel:
		trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "#")
		if trimmed == "" {
			return "", nil
		}
		if err := domain.ValidateChannelName(trimmed); err != nil {
			return "", err
		}
		if trimmed == "all" {
			return "", fmt.Errorf("channel name %q is reserved", trimmed)
		}
		return trimmed, nil
	default:
		return strings.TrimSpace(raw), nil
	}
}

// resolveDurationSetting reads key from store and returns it when it parses to
// a duration >= minVal; otherwise it returns fallback.
func resolveDurationSetting(store domain.Store, key string, fallback, minVal time.Duration) time.Duration {
	if store == nil {
		return fallback
	}
	raw, err := store.GetSetting(key)
	if err != nil {
		return fallback
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil || d < minVal {
		return fallback
	}
	return d
}

// validateAndNormalizeAutoJoinSetting parses and validates a comma-separated
// auto_join_channels value ("ch1:all,ch2:mentions"), returning canonical form.
// Empty string clears auto-join cleanly.
func validateAndNormalizeAutoJoinSetting(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	seen := make(map[string]bool)
	var normalized []string
	for _, part := range strings.Split(trimmed, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			continue
		}
		left, right, hasColon := strings.Cut(entry, ":")
		name := strings.TrimPrefix(strings.TrimSpace(left), "#")
		if name == "" || strings.ContainsAny(name, " \t\r\n") {
			return "", fmt.Errorf("invalid auto_join_channels channel name %q", left)
		}
		level := domain.NotifyAll
		if hasColon {
			cand := strings.ToLower(strings.TrimSpace(right))
			if !domain.ValidNotifyLevel(cand) {
				return "", fmt.Errorf("invalid auto_join_channels level %q for %q (want all, mentions, or none)", right, name)
			}
			level = cand
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		normalized = append(normalized, name+":"+level)
	}
	return strings.Join(normalized, ","), nil
}

// parseAutoJoinSpec parses "channel" or "channel:level" into (channelName, level).
// Bare entries default to domain.NotifyAll; invalid levels log a warning and fall back to domain.NotifyAll.
func parseAutoJoinSpec(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	left, right, hasColon := strings.Cut(trimmed, ":")
	name := strings.TrimPrefix(strings.TrimSpace(left), "#")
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
// ("read", "write", or "manage") on the channel identified by channelUUID and/or
// channelName under the active policy.
// When no policy reloader is configured, it returns true (legacy RBAC only).
func checkPolicyChannel(polRel *policy.Reloader, caller auth.Identity, channelUUID, channelName, action string) bool {
	if polRel == nil {
		return true
	}
	pol := polRel.Current()
	if pol == nil {
		return true
	}
	return pol.CanChannelRef(caller.ID, caller.Username, caller.Groups, channelUUID, channelName, action)
}

// checkPolicyChannelAccess verifies whether caller is allowed to perform action
// ("read", "write", or "manage") on a channel.
//
// When a policy is active:
//  1. If any policy rule grants (channelUUID, channelName, action), allow.
//  2. Otherwise, for public channels on "read" or "write" with no channel-specific
//     (non-"*") policy rule, allow the principals in the policy's
//     public_channels section (by default the admin, human, agent-operations
//     and agent-build groups).
//  3. Otherwise deny (default-deny for private channels, "manage", and any
//     public channel governed by an explicit channel-specific policy rule).
//
// Without an active policy everything is allowed, unless one is required
// (--require-policy): then Current returns a policy that denies all.
func checkPolicyChannelAccess(polRel *policy.Reloader, caller auth.Identity, channelUUID, channelName string, isPublic bool, action string) bool {
	if polRel == nil {
		return true
	}
	pol := polRel.Current()
	if pol == nil {
		return true
	}
	return pol.CanChannelAccess(caller.ID, caller.Username, caller.Groups, channelUUID, channelName, isPublic, action)
}
