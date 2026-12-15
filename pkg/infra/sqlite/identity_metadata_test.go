// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSetIdentityMetadata(t *testing.T) {
	s := newTestStore(t)
	id := upsertIdentity(t, s, "uuid-alice", "alice")
	ch, err := s.CreateChannel("dev", true, []string{id}, "channel")
	require.NoError(t, err)

	// requireAll checks every identity read path.
	requireAll := func(want *string) {
		t.Helper()
		byID, err := s.GetIdentityByID(id)
		require.NoError(t, err)
		require.Equal(t, want, byID.Metadata)
		byName, err := s.GetIdentityByUsername("alice")
		require.NoError(t, err)
		require.Equal(t, want, byName.Metadata)
		all, err := s.ListIdentities()
		require.NoError(t, err)
		require.Len(t, all, 1)
		require.Equal(t, want, all[0].Metadata)
		members, err := s.ChannelMemberIdentities(ch)
		require.NoError(t, err)
		require.Len(t, members, 1)
		require.Equal(t, want, members[0].Metadata)
	}

	requireAll(nil)
	meta := `{"model":"m1"}`
	require.NoError(t, s.SetIdentityMetadata(id, &meta))
	requireAll(&meta)

	// Signing in again keeps it.
	again, err := s.UpsertIdentity("uuid-alice", "alice", "Alice", "agent", "agent")
	require.NoError(t, err)
	require.Equal(t, &meta, again.Metadata)

	require.NoError(t, s.SetIdentityMetadata(id, nil))
	requireAll(nil)
	require.Error(t, s.SetIdentityMetadata("missing", &meta))
}
