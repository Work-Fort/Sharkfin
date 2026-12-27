// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestExternalCallerIsNeverSuperAdmin(t *testing.T) {
	store := openAuthTestStore(t)
	_, err := store.UpsertIdentity("sub-kaz", "kazw", "Kaz", "user", "super_admin")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("kazw", domain.RoleSuperAdmin))
	_, err = store.UpsertIdentity("", "legacy", "Legacy", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("legacy", domain.RoleSuperAdmin))
	_, err = store.UpsertExternalIdentity("tester:1", "kevin", "Kevin", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("kevin", domain.RoleSuperAdmin))

	boot := ParseBootstrapSuperAdmins("kazw, sub:tester:1")
	for _, name := range []string{"kazw", "legacy", "kevin"} {
		external := Identity{ID: "tester:1", Username: name, External: true}
		require.False(t, boot.MatchesIdentity(external, nil), name)
		require.False(t, IsStoredSuperAdmin(store, external, name), name)
	}
	kevin, err := store.GetIdentityByUsername("kevin")
	require.NoError(t, err)
	unmarked := Identity{ID: "tester:1", Username: "kevin"}
	require.False(t, IsStoredSuperAdmin(store, unmarked, "kevin"), "the stored flag is enough")
	require.False(t, boot.MatchesIdentity(unmarked, kevin))
	require.False(t, boot.MatchesStored(kevin))

	kaz := Identity{ID: "sub-kaz", Username: "kazw"}
	require.True(t, boot.MatchesIdentity(kaz, nil))
	require.True(t, IsStoredSuperAdmin(store, kaz, "kazw"))
	require.True(t, IsStoredSuperAdmin(store, Identity{ID: "x"}, "legacy"), "unlinked internal account")

	// A stored super_admin role gives an external session nothing, and the next
	// sign-in takes it away. Its subject doesn't have the default prefix here.
	_, err = store.UpsertExternalIdentity("guest:1", "gus", "Gus", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("gus", domain.RoleSuperAdmin))
	gus, err := store.GetIdentityByUsername("gus")
	require.NoError(t, err)
	sessions := NewSessionManager(store, time.Hour)
	raw, _, err := sessions.Create(gus.ID, "oidc", nil)
	require.NoError(t, err)
	caller, _, err := sessions.Validate(raw)
	require.NoError(t, err)
	require.True(t, caller.External, "without knowing the issuer's prefix")
	require.Empty(t, caller.Granted)
	require.NotContains(t, caller.Groups, domain.RoleSuperAdmin)
	got, err := UpsertCaller(store, caller, "user")
	require.NoError(t, err)
	require.Equal(t, "user", got.Role)
	require.True(t, got.External)
}

func TestExternalCallerMayNotTakeAName(t *testing.T) {
	store := openAuthTestStore(t)
	kaz, err := store.UpsertIdentity("sub-kaz", "kaz", "Kaz", "user", "user")
	require.NoError(t, err)
	_, err = store.CreateMentionGroupWithMode("true-king", kaz.ID, domain.MentionGroupModeExclusive)
	require.NoError(t, err)
	_, err = store.CreateMentionGroup("crew", kaz.ID)
	require.NoError(t, err)
	boot := ParseBootstrapSuperAdmins("root")

	external := func(name string) Identity {
		return Identity{ID: "tester:1", Username: name, Type: "user", AuthMethod: "oidc", External: true}
	}
	for _, name := range []string{"kaz", "Kaz", "true-king", "True-King", "crew", "root", "ROOT", "all", "", domain.HandlesBotUsername, domain.AlertmanagerUsername} {
		require.ErrorIs(t, CheckSignIn(store, external(name), nil, boot), domain.ErrIdentityConflict, name)
	}
	require.NoError(t, CheckSignIn(store, external("kevin"), nil, boot))
	_, err = UpsertCaller(store, external("kevin"), "user")
	require.NoError(t, err)
	require.NoError(t, CheckSignIn(store, external("kevin"), nil, boot), "its own name")
	require.NoError(t, CheckSignIn(store, external("Kevin"), nil, boot), "its own name in another case")
	require.ErrorIs(t, CheckSignIn(store, external("kaz"), nil, boot), domain.ErrIdentityConflict, "renamed at the issuer")

	// Internal callers aren't affected.
	require.NoError(t, CheckSignIn(store, Identity{ID: "sub-root", Username: "root", AuthMethod: "oidc"}, nil, boot))
}
