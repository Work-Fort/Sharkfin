// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestSetChannelTeam(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	id, err := s.CreateChannel("ops", true, []string{aliceID}, "channel")
	require.NoError(t, err)
	subID, err := s.CreateSubChannel(id, "ops-sub", "sub", true, aliceID, nil)
	require.NoError(t, err)

	for _, team := range []string{"tm_1", "tm_2", ""} {
		require.NoError(t, s.SetChannelTeam(id, team))
		for _, chID := range []int64{id, subID} {
			ch, err := s.GetChannelByID(chID)
			require.NoError(t, err)
			require.Equal(t, team, ch.TeamID)
		}
		mine, err := s.ListChannelsForUser(aliceID)
		require.NoError(t, err)
		all, err := s.ListAllChannelsWithMembership(aliceID)
		require.NoError(t, err)
		for _, ch := range append(mine, all...) {
			if ch.ID == id || ch.ID == subID {
				require.Equal(t, team, ch.TeamID, ch.Name)
			}
		}
	}

	require.ErrorIs(t, s.SetChannelTeam(subID, "tm_1"), domain.ErrChannelNotFound, "sub-channels have no team of their own")
	require.ErrorIs(t, s.SetChannelTeam(id+1000, "tm_1"), domain.ErrChannelNotFound)
}
