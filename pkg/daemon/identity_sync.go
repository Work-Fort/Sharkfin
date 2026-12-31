// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

var (
	errUnauthorized = errors.New("unauthorized")
	errForbidden    = errors.New("forbidden by policy")
)

// provisionCaller validates the caller identity from ctx, enforces policy-level
// access if a policy reloader is active, upserts the local identity, syncs
// the resolved RBAC role, enforces bootstrap super_admin guarantees, and
// joins a new identity to the default channels.
func provisionCaller(ctx context.Context, store domain.Store, polRel *policy.Reloader, bootstrap ...*auth.BootstrapSuperAdmins) (auth.Identity, *domain.Identity, error) {
	caller, ok := auth.IdentityFromContext(ctx)
	if !ok {
		return auth.Identity{}, nil, errUnauthorized
	}

	var boot *auth.BootstrapSuperAdmins
	if len(bootstrap) > 0 {
		boot = bootstrap[0]
	}

	// Everything below trusts the username, so refuse a clash first.
	if err := auth.CheckSignIn(store, caller, polRel, boot); err != nil {
		return auth.Identity{}, nil, err
	}

	isBootstrapSuper := boot.MatchesIdentity(caller, nil)

	pol := polRel.Current()
	if pol != nil && !isBootstrapSuper && !pol.HasAnyAccess(caller.Principal()) && (polRel.Unified() || !auth.IsStoredSuperAdmin(store, caller, caller.Username)) {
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

	role := domain.RoleForIdentityType(caller.Type)
	if isBootstrapSuper {
		role = domain.RoleSuperAdmin
	} else if pol != nil {
		role = pol.ResolvedRole(caller.Principal(), caller.Type)
	}

	localIdent, err := auth.UpsertCaller(store, caller, role)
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
	} else if pol != nil && (localIdent.Role != domain.RoleSuperAdmin || polRel.Unified()) && localIdent.Role != role {
		if err := store.SetUserRole(localIdent.Username, role); err != nil {
			log.Warn("policy: failed to sync role", "user", localIdent.Username, "role", role, "err", err)
		} else {
			localIdent.Role = role
		}
	}

	if localIdent.Role == domain.RoleSuperAdmin {
		caller = ensureSuperAdminGroups(caller)
	} else if pol == nil && isStoredAdmin(localIdent) {
		// With a policy, its groups say who is an admin.
		caller.Granted = append(slices.Clone(caller.Granted), domain.RoleAdmin)
	}

	joinDefaultChannels(store, polRel, caller, localIdent)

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
	case domain.SettingChannelWakeReplay:
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		d, err := time.ParseDuration(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid channel_wake_replay duration %q: %w", trimmed, err)
		}
		if d < time.Minute {
			return "", fmt.Errorf("channel_wake_replay must be at least 1m (got %s)", d)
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
	case domain.SettingMediaMaxUpload:
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		if _, err := media.ParseSize(trimmed); err != nil {
			return "", fmt.Errorf("media_max_upload: %w", err)
		}
		return trimmed, nil
	case domain.SettingPublicShareURL:
		return NormalizePublicShareURL(raw)
	case domain.SettingDefaultChannelsMigrated, domain.SettingPolicyUnified:
		return "", fmt.Errorf("setting %q is reserved", key)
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

// checkPolicyChannel verifies whether caller is allowed to perform action
// ("read", "write", "share", or "manage") on the channel identified by channelUUID and/or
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
	return pol.CanChannelRef(caller.Principal(), channelUUID, channelName, action)
}

// checkPolicyChannelAccess verifies whether caller is allowed to perform action
// ("read", "write", "share", or "manage") on a channel.
//
// The channel's audience, if it has one, decides about "read" and "write" first
// (see audienceAllows). Otherwise, when a policy is active:
//  1. If any policy rule grants (channelUUID, channelName, action), allow.
//  2. Otherwise, for any public channel on "read" or "write", allow the
//     principals in the policy's public_channels_always section.
//  3. Otherwise, for public channels on "read" or "write" with no channel-specific
//     (non-"*") policy rule, allow the principals in the policy's
//     public_channels section (by default the admin, human, agent-operations
//     and agent-build groups).
//  4. Otherwise deny (default-deny for private channels, "manage", and any
//     public channel governed by an explicit channel-specific policy rule).
//
// Without an active policy everything is allowed, unless one is required
// (--require-policy): then Current returns a policy that denies all.
func checkPolicyChannelAccess(polRel *policy.Reloader, caller auth.Identity, channelUUID, channelName string, access domain.ChannelAccess, action string) bool {
	if allowed, decided := audienceAllows(polRel, caller, access, action); decided {
		return allowed
	}
	if polRel == nil {
		return true
	}
	pol := polRel.Current()
	if pol == nil {
		return true
	}
	return pol.CanChannelAccess(caller.Principal(), channelUUID, channelName, access.Public, action)
}
