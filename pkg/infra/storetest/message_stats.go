// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// MessageStats checks the counts behind the statistics page. open returns an
// empty store.
func MessageStats(t *testing.T, open func(t *testing.T) domain.Store) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		require.NoError(t, err)
		return v
	}
	since := at("2026-12-10T06:00:00Z")

	t.Run("empty", func(t *testing.T) {
		s := open(t)
		n, err := s.CountMessages(time.Time{}, time.Time{})
		require.NoError(t, err)
		require.Zero(t, n)
		buckets, err := s.MessageBuckets(since)
		require.NoError(t, err)
		require.Empty(t, buckets)
		channels, err := s.CountMessagesByChannel(since)
		require.NoError(t, err)
		require.Empty(t, channels)
	})

	t.Run("known messages", func(t *testing.T) {
		s := open(t).(domain.BackupStore)
		person, err := s.UpsertIdentity("sub-p", "person", "Person", "user", "user")
		require.NoError(t, err)
		agent, err := s.UpsertIdentity("sub-a", "agent", "Agent", "agent", "agent")
		require.NoError(t, err)
		open1, err := s.CreateChannel("open", true, []string{person.ID, agent.ID}, "channel")
		require.NoError(t, err)
		secret, err := s.CreateChannel("secret", false, []string{agent.ID}, "channel")
		require.NoError(t, err)
		dmName, _, err := s.OpenDM(person.ID, agent.ID, "agent")
		require.NoError(t, err)
		dm, err := s.GetChannelByName(dmName)
		require.NoError(t, err)

		for _, m := range []struct {
			channel int64
			from    string
			at      string
		}{
			{open1, person.ID, "2026-12-10T05:59:59Z"}, // just before the range
			{open1, person.ID, "2026-12-10T06:00:00Z"},
			{open1, agent.ID, "2026-12-10T06:14:59Z"},
			{open1, agent.ID, "2026-12-10T00:14:59-06:00"}, // the same moment, other zone
			{secret, agent.ID, "2026-12-10T06:15:00Z"},
			{dm.ID, person.ID, "2026-12-11T23:59:59Z"},
		} {
			_, err := s.ImportMessage(m.channel, m.from, "x", nil, nil, at(m.at), 0, false)
			require.NoError(t, err)
		}

		count := func(from, to time.Time) int64 {
			n, err := s.CountMessages(from, to)
			require.NoError(t, err)
			return n
		}
		require.EqualValues(t, 6, count(time.Time{}, time.Time{}))
		require.EqualValues(t, 1, count(time.Time{}, since))
		require.EqualValues(t, 5, count(since, time.Time{}))
		require.EqualValues(t, 3, count(since, at("2026-12-10T06:15:00Z")), "from is included, to is not")

		buckets, err := s.MessageBuckets(since)
		require.NoError(t, err)
		got := map[string]int64{}
		for _, b := range buckets {
			got[b.Start.UTC().Format(time.RFC3339)+" "+b.SenderType] += b.Count
		}
		require.Equal(t, map[string]int64{
			"2026-12-10T06:00:00Z user":  1,
			"2026-12-10T06:00:00Z agent": 2,
			"2026-12-10T06:15:00Z agent": 1,
			"2026-12-11T23:45:00Z user":  1,
		}, got)

		channels, err := s.CountMessagesByChannel(since)
		require.NoError(t, err)
		require.Equal(t, map[int64]int64{open1: 3, secret: 1}, channels, "direct messages are never listed")

		// A message stored by the server itself, with the database's own clock.
		before := time.Now().Add(-time.Minute)
		_, _, err = s.SendMessage(open1, person.ID, "now", nil, nil, nil)
		require.NoError(t, err)
		require.EqualValues(t, 1, count(before, time.Time{}))
		buckets, err = s.MessageBuckets(before)
		require.NoError(t, err)
		require.Len(t, buckets, 1)
		require.WithinDuration(t, time.Now(), buckets[0].Start, 16*time.Minute)
	})
}
