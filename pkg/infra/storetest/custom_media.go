// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// CustomMedia checks the catalog of custom emojis and stickers and their use in
// messages and reactions.
func CustomMedia(t *testing.T, open func(t *testing.T) domain.Store) {
	type fixture struct {
		domain.Store
		alice, bob string
		channel    int64
	}
	setup := func(t *testing.T) fixture {
		s := open(t)
		alice, err := s.UpsertIdentity("sub-alice", "alice", "Alice", "user", "user")
		require.NoError(t, err)
		bob, err := s.UpsertIdentity("sub-bob", "bob", "Bob", "user", "user")
		require.NoError(t, err)
		ch, err := s.CreateChannel("custom-media", true, []string{alice.ID, bob.ID}, "channel")
		require.NoError(t, err)
		return fixture{s, alice.ID, bob.ID, ch}
	}
	asset := func(f fixture, kind, name string) *domain.CustomMedia {
		id := domain.NewCustomMediaID()
		return &domain.CustomMedia{ID: id, Kind: kind, Scope: domain.CustomMediaScopeFort, Name: name, AltText: "Alt " + name,
			Width: 8, Height: 8, Bytes: 9, SHA256: "x", ObjectKey: "custom-media/" + id, CreatedByID: f.alice}
	}
	create := func(t *testing.T, f fixture, kind, name string) *domain.CustomMedia {
		m := asset(f, kind, name)
		require.NoError(t, f.CreateCustomMedia(m))
		return m
	}
	send := func(f fixture, m *domain.CustomMedia, key *string) (domain.SendResult, error) {
		return f.SendMessageOnce(domain.NewMessage{ChannelID: f.channel, IdentityID: f.alice, Body: "hi :wave:", IdempotencyKey: key,
			EmojiSpans: []domain.CustomEmojiSpan{{Start: 3, End: 9, AssetID: m.ID, FallbackName: "forged"}}})
	}

	t.Run("names", func(t *testing.T) {
		f := setup(t)
		wave := create(t, f, domain.CustomMediaEmoji, "wave")
		require.ErrorIs(t, f.CreateCustomMedia(asset(f, domain.CustomMediaSticker, "wave")), domain.ErrCustomMediaName)
		other := create(t, f, domain.CustomMediaSticker, "other")
		name, alt := "wave", "New"
		_, _, err := f.UpdateCustomMedia(other.ID, &name, nil)
		require.ErrorIs(t, err, domain.ErrCustomMediaName)
		got, changed, err := f.UpdateCustomMedia(wave.ID, &name, &alt)
		require.NoError(t, err)
		require.True(t, changed)
		require.Equal(t, "New", got.AltText)
		_, changed, err = f.UpdateCustomMedia(wave.ID, &name, &alt)
		require.NoError(t, err)
		require.False(t, changed)

		got, changed, err = f.RetireCustomMedia(wave.ID, f.bob)
		require.NoError(t, err)
		require.True(t, changed)
		require.Equal(t, []string{"alice", "bob"}, []string{got.CreatedBy, got.RetiredBy})
		first := *got.RetiredAt
		got, changed, err = f.RetireCustomMedia(wave.ID, f.alice)
		require.NoError(t, err)
		require.False(t, changed)
		require.Equal(t, "bob", got.RetiredBy)
		require.True(t, first.Equal(*got.RetiredAt))
		_, _, err = f.UpdateCustomMedia(wave.ID, &name, nil)
		require.ErrorIs(t, err, domain.ErrCustomMediaRetired)
		again := create(t, f, domain.CustomMediaEmoji, "wave")

		_, err = f.GetCustomMedia("cm_none")
		require.ErrorIs(t, err, domain.ErrCustomMediaNotFound)
		_, _, err = f.RetireCustomMedia("cm_none", f.bob)
		require.ErrorIs(t, err, domain.ErrCustomMediaNotFound)

		ids := func(flt domain.CustomMediaFilter) []string {
			flt.Limit = max(flt.Limit, 1)
			list, err := f.ListCustomMedia(flt)
			require.NoError(t, err)
			out := []string{}
			for _, m := range list {
				out = append(out, m.ID)
			}
			return out
		}
		require.Equal(t, []string{again.ID, other.ID}, ids(domain.CustomMediaFilter{Limit: 9}))
		require.Equal(t, []string{again.ID, wave.ID}, ids(domain.CustomMediaFilter{Limit: 9, IncludeRetired: true, Kind: domain.CustomMediaEmoji}))
		require.Equal(t, []string{other.ID}, ids(domain.CustomMediaFilter{Limit: 9, Query: "ALT OTH"}))
		require.Empty(t, ids(domain.CustomMediaFilter{Limit: 9, Query: "w%e"}), "no wildcards")
		require.Equal(t, []string{other.ID}, ids(domain.CustomMediaFilter{Limit: 1, BeforeNum: again.Num}))
	})

	t.Run("quota", func(t *testing.T) {
		f := setup(t)
		l, err := f.GetCustomMediaLimits()
		require.NoError(t, err)
		require.Equal(t, domain.DefaultCustomMediaLimits, l)
		l.MaxAssets = 0
		require.Error(t, f.SetCustomMediaLimits(l))
		l.MaxAssets = 3
		require.NoError(t, f.SetCustomMediaLimits(l))
		t.Cleanup(func() { _ = f.SetCustomMediaLimits(domain.DefaultCustomMediaLimits) })
		errs := make([]error, 12)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() { errs[i] = f.CreateCustomMedia(asset(f, domain.CustomMediaEmoji, fmt.Sprintf("e%02d", i/2))) })
		}
		wg.Wait()
		stored := 0
		for _, err := range errs {
			if err == nil {
				stored++
				continue
			}
			var ce *domain.CustomMediaError
			require.ErrorAs(t, err, &ce)
		}
		require.Equal(t, 3, stored)
	})

	t.Run("messages", func(t *testing.T) {
		f := setup(t)
		wave := create(t, f, domain.CustomMediaEmoji, "wave")
		ship := create(t, f, domain.CustomMediaSticker, "ship")
		key := "k1"
		sent, err := send(f, wave, &key)
		require.NoError(t, err)
		_, err = f.SendMessageOnce(domain.NewMessage{ChannelID: f.channel, IdentityID: f.alice, Body: ":ship:", StickerID: ship.ID})
		require.NoError(t, err)
		_, err = f.SendMessageOnce(domain.NewMessage{ChannelID: f.channel, IdentityID: f.alice, Body: "x", StickerID: ship.ID})
		require.Error(t, err)
		_, err = send(f, ship, nil)
		require.Error(t, err)

		name := "hello"
		_, _, err = f.UpdateCustomMedia(wave.ID, &name, nil)
		require.NoError(t, err)
		_, _, err = f.RetireCustomMedia(wave.ID, f.alice)
		require.NoError(t, err)
		_, err = send(f, wave, nil)
		require.ErrorIs(t, err, domain.ErrCustomMediaRetired)
		again, err := send(f, wave, &key)
		require.NoError(t, err, "a repeat returns the stored message")
		require.Equal(t, sent.ID, again.ID)

		check := func(m domain.Message) {
			t.Helper()
			require.Len(t, m.EmojiSpans, 1)
			s := m.EmojiSpans[0]
			require.Equal(t, []any{3, 9, wave.ID, "wave", "hello", true}, []any{s.Start, s.End, s.AssetID, s.FallbackName, s.Media.Name, s.Media.Retired()})
		}
		msg, err := f.GetMessageByID(sent.ID)
		require.NoError(t, err)
		check(*msg)
		list, err := f.GetMessages(f.channel, nil, nil, 10, nil)
		require.NoError(t, err)
		require.Len(t, list, 2, "refused sends store nothing")
		check(list[0])
		require.Equal(t, ship.ID, list[1].Sticker.ID)
		require.NoError(t, f.SetChannelNotifyLevel(f.channel, f.bob, domain.NotifyAll))
		since, err := f.GetMessagesSince(f.bob, 0, 10)
		require.NoError(t, err)
		require.Len(t, since, 2)
		check(since[0].Message)
		bodies, err := f.ListMessagesUpToID(1 << 40)
		require.NoError(t, err)
		require.Len(t, bodies, 1, "a rewrite would shift the spans")
	})

	t.Run("reactions", func(t *testing.T) {
		f := setup(t)
		wave := create(t, f, domain.CustomMediaEmoji, "wave")
		id, _, err := f.SendMessage(f.channel, f.alice, "hi", nil, nil, nil)
		require.NoError(t, err)
		for _, want := range []bool{true, false} {
			changed, err := f.AddCustomReaction(id, f.bob, wave.ID)
			require.NoError(t, err)
			require.Equal(t, want, changed)
		}
		_, _, err = f.RetireCustomMedia(wave.ID, f.alice)
		require.NoError(t, err)
		_, err = f.AddCustomReaction(id, f.alice, wave.ID)
		require.ErrorIs(t, err, domain.ErrCustomMediaRetired)
		next := create(t, f, domain.CustomMediaEmoji, "wave")
		_, err = f.AddCustomReaction(id, f.alice, next.ID)
		require.NoError(t, err)
		groups, err := f.ListReactions(id)
		require.NoError(t, err)
		require.Len(t, groups, 2, "the same text, other assets")
		for i, m := range []*domain.CustomMedia{wave, next} {
			require.Equal(t, ":wave:", groups[i].Emoji)
			require.Equal(t, m.ID, groups[i].Custom.ID)
		}
		wakes, err := f.ListReactionWakes(f.alice, 0, false, 10)
		require.NoError(t, err)
		require.Len(t, wakes, 1)
		require.Equal(t, ":wave:", wakes[0].Emoji)
		require.True(t, wakes[0].Custom.Retired())
		removed, err := f.RemoveReaction(id, f.bob, wave.ID)
		require.NoError(t, err)
		require.True(t, removed)
	})

	t.Run("wipe", func(t *testing.T) {
		f := setup(t)
		_, err := send(f, create(t, f, domain.CustomMediaEmoji, "wave"), nil)
		require.NoError(t, err)
		require.NoError(t, f.Store.(domain.BackupStore).WipeAll())
	})
}
