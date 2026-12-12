// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestBootstrapSuperAdmins(t *testing.T) {
	subUUID := "550E8400-E29B-41D4-A716-446655440000"
	boot := ParseBootstrapSuperAdmins(" " + subUUID + ", sub:oidc-123 , mtls:ops-bot , alice ")
	require.NotNil(t, boot)
	require.True(t, boot.HasBareUsernames())

	// UUID entry matches subject case-insensitively and NEVER matches spoofed username.
	require.True(t, boot.Matches("550e8400-e29b-41d4-a716-446655440000", "anyone"))
	require.False(t, boot.Matches("uuid-attacker", subUUID))
	require.False(t, boot.Matches("uuid-attacker", "550e8400-e29b-41d4-a716-446655440000"))

	// Explicit sub: and mtls: entries match subject only.
	require.True(t, boot.Matches("oidc-123", "bob"))
	require.False(t, boot.Matches("other", "oidc-123"))
	require.True(t, boot.Matches("mtls:ops-bot", "ops-bot"))
	require.False(t, boot.Matches("other", "mtls:ops-bot"))

	// Bare username matches username.
	require.True(t, boot.Matches("uuid-alice", "alice"))
	require.False(t, boot.Matches("uuid-bob", "bob"))

	// Subject-only config has HasBareUsernames == false.
	subOnly := ParseBootstrapSuperAdmins(subUUID + ", sub:custom-sub, mtls:agent-1")
	require.NotNil(t, subOnly)
	require.False(t, subOnly.HasBareUsernames())

	// Empty config returns nil cleanly and is nil-safe.
	var empty *BootstrapSuperAdmins
	require.Nil(t, ParseBootstrapSuperAdmins(" , "))
	require.False(t, empty.Matches("any", "any"))
	require.False(t, empty.MatchesIdentity(Identity{ID: "any"}, &domain.Identity{AuthID: "any"}))
}
