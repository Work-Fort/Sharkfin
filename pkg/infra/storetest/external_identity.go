// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// ExternalIdentity checks that sign-ins store whether an account is external.
// open returns an empty store.
func ExternalIdentity(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	kevin, err := s.UpsertExternalIdentity("tester:1", "kevin", "Kevin", "user", "user")
	require.NoError(t, err)
	require.True(t, kevin.External)
	require.Equal(t, "user", kevin.Role, "not the first-user admin")
	kaz, err := s.UpsertIdentity("sub-kaz", "kaz", "Kaz", "user", "user")
	require.NoError(t, err)
	require.False(t, kaz.External)

	ch, err := s.CreateChannel("room", true, []string{kevin.ID, kaz.ID}, "channel")
	require.NoError(t, err)
	members, err := s.ChannelMemberIdentities(ch)
	require.NoError(t, err)
	all, err := s.ListIdentities()
	require.NoError(t, err)
	byName, err := s.GetIdentityByUsername("kevin")
	require.NoError(t, err)
	for _, list := range [][]domain.Identity{members, all, {*kaz, *byName}} {
		require.Len(t, list, 2)
		for _, i := range list {
			require.Equal(t, i.Username == "kevin", i.External, i.Username)
		}
	}

	_, err = s.UpsertExternalIdentity("tester:2", "kaz", "Kaz", "user", "user")
	require.ErrorIs(t, err, domain.ErrIdentityConflict)
	_, err = s.UpsertExternalIdentity("tester:1", "kaz", "Kaz", "user", "user")
	require.ErrorIs(t, err, domain.ErrIdentityConflict, "a rename is no way around it")

	renamed, err := s.UpsertExternalIdentity("tester:1", "kev", "Kevin", "user", "user")
	require.NoError(t, err)
	require.Equal(t, kevin.ID, renamed.ID)

	// The next sign-in decides, both ways.
	got, err := s.UpsertIdentity("tester:1", "kev", "Kevin", "user", "user")
	require.NoError(t, err)
	require.False(t, got.External)
	got, err = s.UpsertExternalIdentity("sub-kaz", "kaz", "Kaz", "user", "user")
	require.NoError(t, err)
	require.True(t, got.External)
}
