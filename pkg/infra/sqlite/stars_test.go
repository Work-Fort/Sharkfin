// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func starredNames(t *testing.T, s *Store, identityID string) []string {
	t.Helper()
	var names []string
	all, err := s.ListAllChannelsWithMembership(identityID)
	require.NoError(t, err)
	for _, ch := range all {
		if ch.Starred {
			names = append(names, ch.Name)
		}
	}
	return names
}

func TestChannelStars(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")
	bob := upsertIdentity(t, s, "uuid-bob", "bob")
	chID, err := s.CreateChannel("ops", true, []string{bob}, "channel")
	require.NoError(t, err)

	// Starring is idempotent and never joins the channel.
	require.NoError(t, s.SetChannelStarred(chID, alice, true))
	require.NoError(t, s.SetChannelStarred(chID, alice, true))
	require.Equal(t, []string{"ops"}, starredNames(t, s, alice))
	require.Empty(t, starredNames(t, s, bob))
	isStarred, err := s.IsChannelStarred(chID, alice)
	require.NoError(t, err)
	require.True(t, isStarred)
	isStarred, err = s.IsChannelStarred(chID, bob)
	require.NoError(t, err)
	require.False(t, isStarred)
	member, err := s.IsChannelMember(chID, alice)
	require.NoError(t, err)
	require.False(t, member)

	visible, err := s.ListChannelsForUser(alice)
	require.NoError(t, err)
	for _, ch := range visible {
		require.Equal(t, ch.ID == chID, ch.Starred, ch.Name)
	}

	require.NoError(t, s.RenameChannel(chID, "operations"))
	require.Equal(t, []string{"operations"}, starredNames(t, s, alice))

	require.NoError(t, s.SetChannelStarred(chID, alice, false))
	require.NoError(t, s.SetChannelStarred(chID, alice, false))
	require.Empty(t, starredNames(t, s, alice))
}

func TestChannelStarsDMAndCleanup(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")
	bob := upsertIdentity(t, s, "uuid-bob", "bob")
	name, _, err := s.OpenDM(alice, bob, "bob")
	require.NoError(t, err)
	dm, err := s.GetChannelByName(name)
	require.NoError(t, err)

	require.NoError(t, s.SetChannelStarred(dm.ID, alice, true))
	mine, err := s.ListDMsForUser(alice)
	require.NoError(t, err)
	require.Equal(t, []domain.DMInfo{{ChannelID: dm.ID, ChannelUUID: dm.UUID, ChannelName: name, OtherUsername: "bob", Starred: true, NotifyLevel: domain.NotifyAll}}, mine)
	theirs, err := s.ListDMsForUser(bob)
	require.NoError(t, err)
	require.False(t, theirs[0].Starred)

	count := func() (n int) {
		require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM channel_stars").Scan(&n))
		return n
	}
	chID, err := s.CreateChannel("temp", true, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, s.SetChannelStarred(chID, alice, true))
	require.Equal(t, 2, count())
	_, err = s.db.Exec("DELETE FROM channels WHERE id = ?", chID)
	require.NoError(t, err)
	require.Equal(t, 1, count(), "star cascades with its channel")

	require.NoError(t, s.WipeAll())
	require.Zero(t, count())
}
