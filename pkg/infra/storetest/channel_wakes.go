// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// ChannelWakes checks the opt-ins for channel wakes and the records of posts
// that woke an agent. open returns an empty store.
func ChannelWakes(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	identity := func(name, typ string) string {
		i, err := s.UpsertIdentity("sub-"+name, name, name, typ, "user")
		require.NoError(t, err)
		return i.ID
	}
	kaz, bot, peer := identity("kaz", "user"), identity("bot", "agent"), identity("peer", "agent")
	ch, err := s.CreateChannel("dev", true, []string{kaz, bot}, "channel")
	require.NoError(t, err)
	other, err := s.CreateChannel("ops", true, []string{kaz}, "channel")
	require.NoError(t, err)
	require.NoError(t, s.SetChannelNotifyLevel(ch, bot, domain.NotifyNone))
	send := func(channel int64) int64 {
		id, _, err := s.SendMessage(channel, kaz, "hello", nil, nil, nil)
		require.NoError(t, err)
		return id
	}
	now := time.Now()

	first, changed, err := s.SetChannelWake(ch, bot, now)
	require.NoError(t, err)
	require.True(t, changed)
	require.WithinDuration(t, now, first.CreatedAt, time.Millisecond)
	again, changed, err := s.SetChannelWake(ch, bot, now.Add(time.Hour))
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, first, again)
	_, _, err = s.SetChannelWake(ch, peer, now)
	require.NoError(t, err)
	list, err := s.ListChannelWakesOfChannel(ch)
	require.NoError(t, err)
	require.Len(t, list, 2)
	list, err = s.ListChannelWakesOfIdentity(bot)
	require.NoError(t, err)
	require.Equal(t, []domain.ChannelWakeOptIn{first}, list)
	notify, err := s.GetChannelNotify(ch, bot)
	require.NoError(t, err)
	require.Equal(t, domain.NotifyNone, notify.Level, "an opt-in is no watch")

	// Only an existing opt-in for the message's own channel is recorded.
	wake := domain.ChannelWake{IdentityID: bot, Username: "bot", Generation: first.Generation}
	quiet, woke, elsewhere := send(ch), send(ch), send(other)
	recorded, err := s.RecordChannelWakes(woke, []domain.ChannelWake{wake, {IdentityID: peer, Generation: first.Generation}}, now)
	require.NoError(t, err)
	require.Equal(t, []domain.ChannelWake{wake}, recorded)
	recorded, err = s.RecordChannelWakes(elsewhere, []domain.ChannelWake{wake}, now)
	require.NoError(t, err)
	require.Empty(t, recorded)

	watched := func(since int64, wakesOnly bool) (ids []int64) {
		msgs, err := s.GetWatchMessages(bot, since, math.MaxInt64, wakesOnly, 10)
		require.NoError(t, err)
		for _, m := range msgs {
			ids = append(ids, m.ID)
			require.Equal(t, m.ID == woke, m.ChannelWake)
		}
		return ids
	}
	require.Equal(t, []int64{woke}, watched(0, false), "muted, but it woke the agent")
	require.Empty(t, watched(woke, false))
	plain, err := s.GetMessagesSince(bot, 0, 10)
	require.NoError(t, err)
	require.Empty(t, plain, "other readers don't get it")
	require.NoError(t, s.SetChannelNotifyLevel(ch, bot, domain.NotifyAll))
	require.Equal(t, []int64{quiet, woke}, watched(0, false), "each once, in order")
	require.Equal(t, []int64{woke}, watched(0, true))

	// Opting out and in again doesn't bring back what the old opt-in recorded.
	has := func(id int64) bool {
		ok, err := s.HasChannelWakeDelivery(id, bot)
		require.NoError(t, err)
		return ok
	}
	require.True(t, has(woke))
	require.False(t, has(quiet))
	by, err := s.GetChannelWakeDelivery(woke, bot)
	require.NoError(t, err)
	require.Equal(t, &first, by)
	for _, none := range []struct {
		message  int64
		identity string
	}{{quiet, bot}, {elsewhere, bot}, {woke, peer}, {math.MaxInt64, bot}, {woke, "nobody"}} {
		by, err = s.GetChannelWakeDelivery(none.message, none.identity)
		require.NoError(t, err)
		require.Nil(t, by)
	}
	removed, err := s.RemoveChannelWake(ch, bot)
	require.NoError(t, err)
	require.True(t, removed)
	removed, err = s.RemoveChannelWake(ch, bot)
	require.NoError(t, err)
	require.False(t, removed)
	second, changed, err := s.SetChannelWake(ch, bot, now)
	require.NoError(t, err)
	require.True(t, changed)
	require.Greater(t, second.Generation, first.Generation)
	require.False(t, has(woke))
	recorded, err = s.RecordChannelWakes(woke, []domain.ChannelWake{wake}, now)
	require.NoError(t, err)
	require.Empty(t, recorded, "the opt-in it was decided by is gone")

	// Pruning removes only old records, in batches.
	wake.Generation = second.Generation
	old := []int64{send(ch), send(ch), send(ch)}
	for _, id := range old {
		_, err = s.RecordChannelWakes(id, []domain.ChannelWake{wake}, now.Add(-2*time.Hour))
		require.NoError(t, err)
	}
	fresh := send(ch)
	_, err = s.RecordChannelWakes(fresh, []domain.ChannelWake{wake}, now)
	require.NoError(t, err)
	for _, want := range []int64{2, 1, 0} {
		n, err := s.PruneChannelWakeDeliveries(now.Add(-time.Hour), 2)
		require.NoError(t, err)
		require.Equal(t, want, n)
	}
	require.False(t, has(old[0]))
	require.True(t, has(fresh))
	list, err = s.ListChannelWakesOfIdentity(bot)
	require.NoError(t, err)
	require.Equal(t, []domain.ChannelWakeOptIn{second}, list)
	_, err = s.GetMessageByID(old[0])
	require.NoError(t, err)
}
