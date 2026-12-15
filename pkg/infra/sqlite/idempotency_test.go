// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestSendMessageOnce(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")
	bob := upsertIdentity(t, s, "uuid-bob", "bob")
	dev, err := s.CreateChannel("dev", true, []string{alice, bob}, "channel")
	require.NoError(t, err)
	ops, err := s.CreateChannel("ops", true, []string{alice, bob}, "channel")
	require.NoError(t, err)

	key := "evt-1"
	msg := domain.NewMessage{
		ChannelID: dev, IdentityID: alice, Body: "first @bob", IdempotencyKey: &key, MentionsExplicit: true,
	}
	first, err := s.SendMessageOnce(msg)
	require.NoError(t, err)
	require.False(t, first.Duplicate)

	// A repeat returns the original, even with other content, and burns no seq.
	repeat := msg
	repeat.Body = "second"
	repeat.MentionIdentityIDs = []string{bob}
	again, err := s.SendMessageOnce(repeat)
	require.NoError(t, err)
	require.Equal(t, domain.SendResult{ID: first.ID, Seq: first.Seq, Duplicate: true}, again)

	stored, err := s.GetMessageByID(first.ID)
	require.NoError(t, err)
	require.Equal(t, "first @bob", stored.Body)
	require.True(t, stored.MentionsExplicit)
	require.Empty(t, stored.Mentions)

	// The key is scoped to the sender, across channels.
	other := msg
	other.IdentityID = bob
	bobs, err := s.SendMessageOnce(other)
	require.NoError(t, err)
	require.False(t, bobs.Duplicate)
	require.Equal(t, first.Seq+1, bobs.Seq)

	elsewhere := msg
	elsewhere.ChannelID = ops
	_, err = s.SendMessageOnce(elsewhere)
	require.ErrorIs(t, err, domain.ErrIdempotencyKeyConflict)

	// Sends without a key never deduplicate.
	for range 2 {
		_, _, err = s.SendMessage(ops, alice, "plain", nil, nil, nil)
		require.NoError(t, err)
	}
	msgs, err := s.GetMessages(ops, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 2)
	require.False(t, msgs[0].MentionsExplicit)
}

func TestSendMessageOnceConcurrent(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")
	dev, err := s.CreateChannel("dev", true, []string{alice}, "channel")
	require.NoError(t, err)
	ops, err := s.CreateChannel("ops", true, []string{alice}, "channel")
	require.NoError(t, err)

	send := func(key string, channels ...int64) ([]domain.SendResult, []error) {
		const n = 16
		results, errs := make([]domain.SendResult, n), make([]error, n)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				<-start
				results[i], errs[i] = s.SendMessageOnce(domain.NewMessage{
					ChannelID: channels[i%len(channels)], IdentityID: alice, Body: "go", IdempotencyKey: &key,
				})
			})
		}
		close(start)
		wg.Wait()
		return results, errs
	}

	results, errs := send("same", dev)
	stored := 0
	for i, r := range results {
		require.NoError(t, errs[i])
		require.Equal(t, results[0].ID, r.ID)
		if !r.Duplicate {
			stored++
		}
	}
	require.Equal(t, 1, stored)
	msgs, err := s.GetMessages(dev, nil, nil, 50, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)

	// Racing in two channels, one wins and the other channel gets a conflict.
	results, errs = send("split", dev, ops)
	stored = 0
	for i, r := range results {
		if errs[i] != nil {
			require.ErrorIs(t, errs[i], domain.ErrIdempotencyKeyConflict)
		} else if !r.Duplicate {
			stored++
		}
	}
	require.Equal(t, 1, stored)
}
