// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// TestMigration029BackfillsSeq migrates to 028, inserts interleaved messages
// in two channels (one a DM), then applies 029 and checks the backfill.
func TestMigration029BackfillsSeq(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seq.db")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	require.NoError(t, err)
	_, err = provider.UpTo(context.Background(), 28)
	require.NoError(t, err)

	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'alice', 'Alice', 'user')")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (10, ?, 'dev', 1, 'channel'), (20, ?, 'dm-x', 0, 'dm'), (30, ?, 'empty', 1, 'channel')",
		uuid.NewString(), uuid.NewString(), uuid.NewString())
	require.NoError(t, err)
	for _, ch := range []int{10, 20, 10, 10, 20} {
		_, err = db.Exec("INSERT INTO messages (channel_id, identity_id, body) VALUES (?, 'i1', 'x')", ch)
		require.NoError(t, err)
	}
	require.NoError(t, db.Close())

	s, err := Open(path)
	require.NoError(t, err)
	defer s.Close()

	rows, err := s.db.Query("SELECT id, channel_id, seq FROM messages ORDER BY id")
	require.NoError(t, err)
	var got [][3]int64
	for rows.Next() {
		var r [3]int64
		require.NoError(t, rows.Scan(&r[0], &r[1], &r[2]))
		got = append(got, r)
	}
	require.NoError(t, rows.Close())
	require.Equal(t, [][3]int64{{1, 10, 1}, {2, 20, 1}, {3, 10, 2}, {4, 10, 3}, {5, 20, 2}}, got)

	lastSeq := func(ch int64) int64 {
		var n int64
		require.NoError(t, s.db.QueryRow("SELECT last_seq FROM channels WHERE id = ?", ch).Scan(&n))
		return n
	}
	require.Equal(t, int64(3), lastSeq(10))
	require.Equal(t, int64(2), lastSeq(20))
	require.Equal(t, int64(0), lastSeq(30))

	// New sends continue each channel's sequence.
	id, seq, err := s.SendMessage(10, "i1", "next", nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, int64(6), id)
	require.Equal(t, int64(4), seq)

	// The unique index rejects duplicates.
	_, err = s.db.Exec("INSERT INTO messages (channel_id, seq, identity_id, body) VALUES (10, 4, 'i1', 'dup')")
	require.Error(t, err)
}

func TestSendMessageAllocatesPerChannelSeq(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "a", "alice")
	bob := upsertIdentity(t, s, "b", "bob")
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
	path := filepath.Join(t.TempDir(), "conc.db")
	s, err := Open(path)
	require.NoError(t, err)
	defer s.Close()
	alice := upsertIdentity(t, s, "a", "alice")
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
	alice := upsertIdentity(t, s, "a", "alice")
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
	alice := upsertIdentity(t, s, "a", "alice")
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
	alice := upsertIdentity(t, s, "a", "alice")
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
