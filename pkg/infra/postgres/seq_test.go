// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestSendMessageAllocatesPerChannelSeq(t *testing.T) {
	s := newTestStore(t)
	alice := upsertTestIdentity(t, s, "alice")
	bob := upsertTestIdentity(t, s, "bob")
	ch1, err := s.CreateChannel("one", true, []string{alice}, "channel")
	require.NoError(t, err)
	ch2, err := s.CreateChannel("two", true, []string{alice}, "channel")
	require.NoError(t, err)
	dmName, _, err := s.OpenDM(alice, bob, "bob")
	require.NoError(t, err)
	dm, err := s.GetChannelByName(dmName)
	require.NoError(t, err)

	type sent struct{ ch, seq int64 }
	var out []sent
	for _, ch := range []int64{ch1, ch2, ch1, dm.ID, ch1, dm.ID} {
		_, seq, err := s.SendMessage(ch, alice, "hi", nil, nil, nil)
		require.NoError(t, err)
		out = append(out, sent{ch, seq})
	}
	require.Equal(t, []sent{{ch1, 1}, {ch2, 1}, {ch1, 2}, {dm.ID, 1}, {ch1, 3}, {dm.ID, 2}}, out)

	msgs, err := s.GetMessages(ch1, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 3)
	for i, m := range msgs {
		require.Equal(t, int64(i+1), m.Seq)
	}

	m, err := s.GetMessageBySeq(ch1, 2)
	require.NoError(t, err)
	require.Equal(t, int64(2), m.Seq)
	require.Equal(t, msgs[1].ID, m.ID)
	_, err = s.GetMessageBySeq(ch1, 99)
	require.ErrorIs(t, err, domain.ErrMessageNotFound)
	_, err = s.GetMessageBySeq(ch2, 2)
	require.ErrorIs(t, err, domain.ErrMessageNotFound)
}

func TestSendMessageSeqConcurrentUnique(t *testing.T) {
	s := newTestStore(t)
	alice := upsertTestIdentity(t, s, "alice")
	ch, err := s.CreateChannel("busy", true, []string{alice}, "channel")
	require.NoError(t, err)

	const n = 40
	var wg sync.WaitGroup
	seqs := make(chan int64, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, seq, err := s.SendMessage(ch, alice, "x", nil, nil, nil)
			if err != nil {
				t.Errorf("send: %v", err)
				return
			}
			seqs <- seq
		}()
	}
	wg.Wait()
	close(seqs)
	seen := map[int64]bool{}
	for seq := range seqs {
		require.False(t, seen[seq], "duplicate seq %d", seq)
		seen[seq] = true
	}
	require.Len(t, seen, n)
	for i := int64(1); i <= n; i++ {
		require.True(t, seen[i], "missing seq %d", i)
	}
}

func TestGetMessagesBySeq(t *testing.T) {
	s := newTestStore(t)
	alice := upsertTestIdentity(t, s, "alice")
	other, err := s.CreateChannel("other", true, []string{alice}, "channel")
	require.NoError(t, err)
	ch, err := s.CreateChannel("dev", true, []string{alice}, "channel")
	require.NoError(t, err)
	var parent int64
	for i := 1; i <= 6; i++ {
		// Interleave another channel so global ids and seqs diverge.
		_, _, err := s.SendMessage(other, alice, "noise", nil, nil, nil)
		require.NoError(t, err)
		var thread *int64
		if i > 4 {
			thread = &parent
		}
		id, _, err := s.SendMessage(ch, alice, "m", thread, nil, nil)
		require.NoError(t, err)
		if i == 1 {
			parent = id
		}
	}
	seqsOf := func(ms []domain.Message) []int64 {
		var out []int64
		for _, m := range ms {
			out = append(out, m.Seq)
		}
		return out
	}
	before := int64(4)
	ms, err := s.GetMessagesBySeq(ch, &before, nil, 2, nil)
	require.NoError(t, err)
	require.Equal(t, []int64{2, 3}, seqsOf(ms))
	after := int64(4)
	ms, err = s.GetMessagesBySeq(ch, nil, &after, 10, nil)
	require.NoError(t, err)
	require.Equal(t, []int64{5, 6}, seqsOf(ms))
	ms, err = s.GetMessagesBySeq(ch, nil, nil, 3, nil)
	require.NoError(t, err)
	require.Equal(t, []int64{4, 5, 6}, seqsOf(ms))
	zero := int64(0)
	ms, err = s.GetMessagesBySeq(ch, nil, &zero, 10, &parent)
	require.NoError(t, err)
	require.Equal(t, []int64{5, 6}, seqsOf(ms))
}

func TestImportMessageSeq(t *testing.T) {
	s := newTestStore(t)
	alice := upsertTestIdentity(t, s, "alice")
	ch, err := s.CreateChannel("dev", true, []string{alice}, "channel")
	require.NoError(t, err)
	ts := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// Preserved seq (with a gap) advances last_seq.
	_, err = s.ImportMessage(ch, alice, "a", nil, nil, ts, 3, false)
	require.NoError(t, err)
	// Legacy (seq 0) allocates the next number.
	_, err = s.ImportMessage(ch, alice, "b", nil, nil, ts, 0, false)
	require.NoError(t, err)
	_, seq, err := s.SendMessage(ch, alice, "c", nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, int64(5), seq)

	m, err := s.GetMessageBySeq(ch, 3)
	require.NoError(t, err)
	require.Equal(t, "a", m.Body)
	m, err = s.GetMessageBySeq(ch, 4)
	require.NoError(t, err)
	require.Equal(t, "b", m.Body)
}

func TestSeqCutoverHelpers(t *testing.T) {
	s := newTestStore(t)
	alice := upsertTestIdentity(t, s, "alice")
	ch, err := s.CreateChannel("dev", true, []string{alice}, "channel")
	require.NoError(t, err)
	id1, _, err := s.SendMessage(ch, alice, "first", nil, nil, nil)
	require.NoError(t, err)
	id2, _, err := s.SendMessage(ch, alice, "second", nil, nil, nil)
	require.NoError(t, err)

	all, err := s.ExportSeqMap(nil)
	require.NoError(t, err)
	require.Equal(t, []domain.SeqMapEntry{{Channel: "dev", ID: id1, Seq: 1}, {Channel: "dev", ID: id2, Seq: 2}}, all)
	capped, err := s.ExportSeqMap(&id1)
	require.NoError(t, err)
	require.Len(t, capped, 1)

	bodies, err := s.ListMessagesUpToID(id1)
	require.NoError(t, err)
	require.Equal(t, []domain.MessageBody{{ID: id1, Body: "first"}}, bodies)

	require.NoError(t, s.UpdateMessageBodies(map[int64]string{id2: "rewritten"}))
	m, err := s.GetMessageByID(id2)
	require.NoError(t, err)
	require.Equal(t, "rewritten", m.Body)
}
