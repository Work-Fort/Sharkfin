// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestChannelStars(t *testing.T) {
	s := newTestStore(t)
	upsert := func(name string) string {
		ident, err := s.UpsertIdentity("uuid-"+name, name, name, "user", "user")
		require.NoError(t, err)
		return ident.ID
	}
	alice, bob := upsert("alice"), upsert("bob")
	starred := func(identityID string) []string {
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
	chID, err := s.CreateChannel("ops", true, []string{bob}, "channel")
	require.NoError(t, err)

	require.NoError(t, s.SetChannelStarred(chID, alice, true))
	require.NoError(t, s.SetChannelStarred(chID, alice, true))
	require.Equal(t, []string{"ops"}, starred(alice))
	require.Empty(t, starred(bob))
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
	require.Equal(t, []string{"operations"}, starred(alice))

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

	require.NoError(t, s.SetChannelStarred(chID, alice, false))
	require.Empty(t, starred(alice))

	count := func() (n int) {
		require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM channel_stars").Scan(&n))
		return n
	}
	require.NoError(t, s.SetChannelStarred(chID, alice, true))
	_, err = s.db.Exec("DELETE FROM channel_members WHERE channel_id = $1", chID)
	require.NoError(t, err)
	_, err = s.db.Exec("DELETE FROM channels WHERE id = $1", chID)
	require.NoError(t, err)
	require.Equal(t, 1, count(), "star cascades with its channel")
	require.NoError(t, s.WipeAll())
	require.Zero(t, count())
}
