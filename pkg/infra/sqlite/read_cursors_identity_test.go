// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestListReadCursorsByIdentity(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertIdentity(t, s, "uuid-alice", "alice")
	bobID := upsertIdentity(t, s, "uuid-bob", "bob")

	pubID, err := s.CreateChannel("lrc-pub", true, []string{aliceID, bobID}, "channel")
	require.NoError(t, err)
	privID, err := s.CreateChannel("lrc-priv", false, []string{aliceID, bobID}, "channel")
	require.NoError(t, err)
	emptyID, err := s.CreateChannel("lrc-empty", true, []string{aliceID, bobID}, "channel")
	require.NoError(t, err)

	m1, _, err := s.SendMessage(pubID, aliceID, "one", nil, nil, nil)
	require.NoError(t, err)
	m2, _, err := s.SendMessage(privID, aliceID, "two", nil, nil, nil)
	require.NoError(t, err)

	got, err := s.ListReadCursorsByIdentity(bobID)
	require.NoError(t, err)
	require.Empty(t, got)

	require.NoError(t, s.MarkRead(bobID, pubID, &m1))
	require.NoError(t, s.MarkRead(bobID, privID, &m2))
	require.NoError(t, s.MarkRead(bobID, emptyID, nil)) // no messages: cursor stays 0
	require.NoError(t, s.MarkRead(aliceID, pubID, &m1))

	got, err = s.ListReadCursorsByIdentity(bobID)
	require.NoError(t, err)
	require.Len(t, got, 2)
	pub, err := s.GetChannelByID(pubID)
	require.NoError(t, err)
	require.Equal(t, pubID, got[0].ChannelID)
	require.Equal(t, pub.UUID, got[0].ChannelUUID)
	require.Equal(t, "lrc-pub", got[0].ChannelName)
	require.True(t, got[0].ChannelAccess.Public)
	require.Equal(t, "channel", got[0].ChannelType)
	require.Equal(t, m1, got[0].LastReadMessageID)
	require.Equal(t, privID, got[1].ChannelID)
	require.False(t, got[1].ChannelAccess.Public)
	require.Equal(t, m2, got[1].LastReadMessageID)
}
