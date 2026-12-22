// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestSetChannelPublic(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertIdentity(t, s, "uuid-alice", "alice")
	require.NoError(t, s.SetUserRole("alice", "user"))
	id, err := s.CreateChannel("ops", false, []string{aliceID}, "channel")
	require.NoError(t, err)

	for _, public := range []bool{true, false} {
		require.NoError(t, s.SetChannelPublic(id, public))
		ch, err := s.GetChannelByID(id)
		require.NoError(t, err)
		require.Equal(t, public, ch.Public)
	}
	require.ErrorIs(t, s.SetChannelPublic(id+1000, true), domain.ErrChannelNotFound)

	ok, err := s.HasPermission("alice", "change_channel_visibility")
	require.NoError(t, err)
	require.False(t, ok)
	for _, role := range []string{"admin", "super_admin"} {
		require.NoError(t, s.SetUserRole("alice", role))
		ok, err = s.HasPermission("alice", "change_channel_visibility")
		require.NoError(t, err)
		require.True(t, ok, role)
	}
}
