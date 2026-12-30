// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// MessageReferenceEdits checks what an edit does to the links that a message has.
// open returns an empty store.
func MessageReferenceEdits(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	ann, err := s.UpsertIdentity("sub-a", "ann", "Ann", "user", "user")
	require.NoError(t, err)
	uuids, ids := map[string]string{}, map[string]int64{}
	for _, name := range []string{"one", "two", "notes"} {
		id, err := s.CreateChannel(name, true, nil, "channel")
		require.NoError(t, err)
		ch, err := s.GetChannelByID(id)
		require.NoError(t, err)
		ids[name], uuids[ch.UUID] = id, name
	}
	send := func(channel, body string) int64 {
		id, _, err := s.SendMessage(ids[channel], ann.ID, body, nil, nil, nil)
		require.NoError(t, err)
		return id
	}
	for range 2 {
		send("one", "target")
		send("two", "target")
	}
	links := func() []string {
		refs, err := s.ListStoredReferences()
		require.NoError(t, err)
		out := []string{}
		for _, r := range refs {
			out = append(out, fmt.Sprintf("%s#%d", uuids[r.TargetChannelUUID], r.TargetSeq))
		}
		return out
	}
	edit := func(id int64, body string) { require.NoError(t, s.UpdateMessageBodies(map[int64]string{id: body})) }

	// Itself, a message that doesn't exist and a channel that doesn't.
	id := send("notes", "#notes#1 #one#3 #nowhere#1")
	require.Empty(t, links())
	edit(id, "#one#1 #ONE/2 #two#1")
	require.Equal(t, []string{"one#1", "two#1"}, links())

	// Two links to the same number, of which one goes.
	edit(id, "#two#1")
	require.Equal(t, []string{"two#1"}, links())

	// After a rename the text still means the old channel, by its alias.
	_, err = s.RenameChannelFamily(ids["two"], "renamed", nil)
	require.NoError(t, err)
	edit(id, "still #two#1, and #renamed#2")
	require.Equal(t, []string{"two#1", "two#2"}, links())
	edit(id, "`#two#1`")
	require.Empty(t, links())

	// A message that doesn't exist is no error.
	edit(id+100, "#one#1")
	require.Empty(t, links())
}

// MessageReferencesMigration upgrades a database at 064 with messages in it. rebind
// adapts a query with ? to the database.
func MessageReferencesMigration(t *testing.T, db *sql.DB, rebind func(string) string, migrate func() error) {
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.Exec(rebind(query), args...)
		require.NoError(t, err)
	}
	exec("UPDATE goose_db_version SET tstamp = '2026-01-05 00:00:00' WHERE version_id = 29")
	exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'ann', 'Ann', 'user')")
	const keptUUID = "6f1c1a52-6f0e-4c39-9d0b-0a4f3a1f7a01"
	for _, c := range []struct {
		id         int
		uuid, name string
	}{{1001, keptUUID, "kept"}, {1002, "6f1c1a52-6f0e-4c39-9d0b-0a4f3a1f7a02", "new-name"}} {
		exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (?, ?, ?, TRUE, 'channel')", c.id, c.uuid, c.name)
	}
	exec("INSERT INTO channel_aliases (alias, channel_id, created_at) VALUES ('old-name', 1002, '2026-01-10 00:00:00')")
	for i, m := range []struct {
		channel, seq int
		at, body     string
	}{
		{1001, 1, "2026-01-01 00:00:00", "target"},
		{1002, 1, "2026-01-01 00:00:00", "target"},
		{1001, 2, "2026-01-04 00:00:00", "N is a global ID: #kept#1"},
		{1001, 3, "2026-01-06 00:00:00", "#kept#1, `#kept#2`, #kept#4 and #nowhere#1"},
		{1001, 4, "2026-01-07 00:00:00", "#old-name#1 #" + keptUUID + "#3"},
		{1001, 5, "2026-01-08 00:00:00", "whose name was it then? #new-name#1"},
		{1001, 6, "2026-01-11 00:00:00", "#new-name/1 #old-name/1"},
		{1002, 2, "2026-01-12 00:00:00", "itself #new-name#2"},
	} {
		exec("INSERT INTO messages (id, channel_id, seq, identity_id, body, created_at) VALUES (?, ?, ?, 'i1', ?, ?)", i+1, m.channel, m.seq, m.body, m.at)
	}
	// More than a batch.
	for i := range 520 {
		exec("INSERT INTO messages (id, channel_id, seq, identity_id, body, created_at) VALUES (?, 1002, ?, 'i1', ?, '2026-01-13 00:00:00')", i+9, i+3, "#x")
	}
	exec("INSERT INTO messages (id, channel_id, seq, identity_id, body, created_at) VALUES (600, 1002, 600, 'i1', '#kept#6', '2026-01-14 00:00:00')")

	require.NoError(t, migrate())

	rows, err := db.Query("SELECT source_message_id, target_channel_id, target_seq FROM message_references ORDER BY 1, 2, 3")
	require.NoError(t, err)
	defer rows.Close()
	var got [][3]int
	for rows.Next() {
		var r [3]int
		require.NoError(t, rows.Scan(&r[0], &r[1], &r[2]))
		got = append(got, r)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, [][3]int{{4, 1001, 1}, {5, 1001, 3}, {5, 1002, 1}, {7, 1002, 1}, {600, 1001, 6}}, got)
}
