// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func seedImportFixture() domain.SeedImport {
	return domain.SeedImport{
		PolicyJSON: "{}",
		UpdatedBy:  "local-seed",
		Channels:   []string{"general", "lobby"},
		Identities: []domain.SeedIdentity{
			{AuthID: "human-sub", Username: "jane", DisplayName: "Jane", Type: "user", Role: domain.RoleSuperAdmin, ClaimAuthID: true},
			{AuthID: "key:onboarding", Username: "onboarding", DisplayName: "Onboarding", Type: "agent", Role: domain.RoleAdmin},
			{AuthID: "key:builder", Username: "builder", DisplayName: "Builder", Type: "agent", Role: domain.RoleAgent},
		},
	}
}

func TestImportSeedJoinsSeededIdentitiesToChannels(t *testing.T) {
	s := newTestStore(t)
	outsider := upsertIdentity(t, s, "auth-outsider", "outsider")

	require.NoError(t, s.ImportSeed(seedImportFixture()))

	for _, name := range []string{"general", "lobby"} {
		ch, err := s.GetChannelByName(name)
		require.NoError(t, err, name)
		require.True(t, ch.Public, name)
		require.Equal(t, "channel", ch.Type, name)
		members, err := s.ChannelMemberUsernames(ch.ID)
		require.NoError(t, err, name)
		require.ElementsMatch(t, []string{"jane", "onboarding", "builder"}, members, name)
		isMember, err := s.IsChannelMember(ch.ID, outsider)
		require.NoError(t, err)
		require.False(t, isMember, "only seeded identities join %s", name)
	}

	// Initialized: a member who later leaves is never re-added.
	general, err := s.GetChannelByName("general")
	require.NoError(t, err)
	builder, err := s.GetIdentityByUsername("builder")
	require.NoError(t, err)
	_, err = s.db.Exec("DELETE FROM channel_members WHERE channel_id = $1 AND identity_id = $2", general.ID, builder.ID)
	require.NoError(t, err)
	require.ErrorIs(t, s.ImportSeed(seedImportFixture()), domain.ErrSeedAlreadyInitialized)
	isMember, err := s.IsChannelMember(general.ID, builder.ID)
	require.NoError(t, err)
	require.False(t, isMember)
}

func TestImportSeedChannelsAreAtomic(t *testing.T) {
	s := newTestStore(t)
	hubID, err := s.CreateChannel("hub", true, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, s.AddChannelAlias(hubID, "old-hub"))

	imp := seedImportFixture()
	imp.Channels = []string{"lobby", "old-hub"}
	require.Error(t, s.ImportSeed(imp))

	_, err = s.GetChannelByName("lobby")
	require.Error(t, err, "lobby must be rolled back")
	_, err = s.GetIdentityByUsername("jane")
	require.Error(t, err)
	rev, err := s.GetLatestPolicyRevision()
	require.NoError(t, err)
	require.Nil(t, rev)
}
