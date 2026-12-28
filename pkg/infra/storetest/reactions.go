// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// ReactionWakes checks the reaction log and the reaction wake modes. open
// returns an empty store.
func ReactionWakes(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	identity := func(name, typ string) string {
		i, err := s.UpsertIdentity("sub-"+name, name, name, typ, "user")
		require.NoError(t, err)
		return i.ID
	}
	kaz, bot, peer := identity("kaz", "user"), identity("bot", "agent"), identity("peer", "agent")
	ch, err := s.CreateChannel("dev", true, []string{kaz, bot, peer}, "channel")
	require.NoError(t, err)
	send := func(author string, meta *string) int64 {
		id, _, err := s.SendMessage(ch, author, "hello", nil, nil, meta)
		require.NoError(t, err)
		return id
	}
	meta := `{"reply_to":["proj"]}`
	mine, viaHandle, byPerson := send(bot, nil), send(peer, &meta), send(kaz, &meta)

	base, err := s.LatestReactionID()
	require.NoError(t, err)
	add := func(who string, msg int64, emoji string) int64 {
		changed, err := s.AddReaction(msg, who, emoji)
		require.NoError(t, err)
		require.True(t, changed)
		id, err := s.LatestReactionID()
		require.NoError(t, err)
		return id
	}
	list := func(since int64, withReplyTo bool, limit int) []int64 {
		rows, err := s.ListReactionWakes(bot, since, withReplyTo, limit)
		require.NoError(t, err)
		ids := []int64{}
		for _, r := range rows {
			ids = append(ids, r.ReactionID)
		}
		return ids
	}

	first := add(kaz, mine, "👍")
	require.Greater(t, first, base)
	add(peer, mine, "👍")
	other := add(kaz, viaHandle, "👍")
	add(kaz, byPerson, "👍")
	second := add(kaz, mine, "🎉")
	require.Equal(t, []int64{first, second}, list(base, false, 10))
	require.Equal(t, []int64{first, other, second}, list(base, true, 10))
	require.Equal(t, []int64{first}, list(base, true, 1))
	require.Equal(t, []int64{second}, list(first, false, 10))

	rows, err := s.ListReactionWakes(bot, other, true, 10)
	require.NoError(t, err)
	r := rows[0]
	require.False(t, r.CreatedAt.IsZero())
	require.Equal(t, domain.ReactionWake{
		ReactionID: second, Emoji: "🎉", From: "kaz", FromType: "user", CreatedAt: r.CreatedAt,
		ChannelID: ch, MessageID: mine, MessageSeq: 1, AuthorID: bot, Body: "hello",
	}, r)

	// IDs of removed reactions aren't used again.
	_, err = s.RemoveReaction(mine, kaz, "🎉")
	require.NoError(t, err)
	require.Equal(t, []int64{first}, list(base, false, 10))
	require.Greater(t, add(kaz, mine, "🎉"), second)

	// Reactions added at the same time all get their own ID.
	start, err := s.LatestReactionID()
	require.NoError(t, err)
	var wg sync.WaitGroup
	for range 10 {
		msg := send(bot, nil)
		wg.Go(func() {
			_, err := s.AddReaction(msg, kaz, "👀")
			require.NoError(t, err)
		})
	}
	wg.Wait()
	require.Len(t, list(start, false, 100), 10)

	// Modes.
	prefs, err := s.GetReactionWakePreferences(bot)
	require.NoError(t, err)
	require.Equal(t, domain.ReactionWakePreferences{Mode: domain.ReactionWakesOptedIn, Channels: map[int64]string{}}, prefs)
	require.NoError(t, s.SetReactionWakeMode(bot, domain.ReactionWakesAll))
	require.NoError(t, s.SetChannelReactionWakeMode(bot, ch, domain.ReactionWakesAll))
	require.NoError(t, s.SetChannelReactionWakeMode(bot, ch, domain.ReactionWakesNone))
	require.ErrorIs(t, s.SetReactionWakeMode(bot, "loud"), domain.ErrInvalidReactionWakeMode)
	require.ErrorIs(t, s.SetChannelReactionWakeMode(bot, ch, "loud"), domain.ErrInvalidReactionWakeMode)

	// Setting the notification modes keeps the reaction mode, and the reverse.
	modes := domain.NotificationPreferences{DesktopMode: "mentions", MobileMode: "none", DefaultChannelNotifyLevel: "mentions"}
	require.NoError(t, s.SetNotificationPreferences(bot, modes))
	prefs, err = s.GetReactionWakePreferences(bot)
	require.NoError(t, err)
	require.Equal(t, domain.ReactionWakesAll, prefs.Mode)
	require.Equal(t, domain.ReactionWakesNone, prefs.ModeFor(ch))
	require.Equal(t, domain.ReactionWakesAll, prefs.ModeFor(ch+1))
	require.NoError(t, s.SetReactionWakeMode(bot, domain.ReactionWakesNone))
	got, err := s.GetNotificationPreferences(bot)
	require.NoError(t, err)
	require.Equal(t, modes, got)

	require.NoError(t, s.SetChannelReactionWakeMode(bot, ch, ""))
	prefs, err = s.GetReactionWakePreferences(bot)
	require.NoError(t, err)
	require.Empty(t, prefs.Channels)
}
