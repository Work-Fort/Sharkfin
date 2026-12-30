// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIndexMessagesFollowsChanges(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	exec := func(query string) {
		t.Helper()
		_, err := s.db.Exec(query)
		require.NoError(t, err)
	}
	count := func(query string) (n int) {
		t.Helper()
		require.NoError(t, s.db.QueryRow(query).Scan(&n))
		return n
	}
	index := func() (batches int) {
		t.Helper()
		for more := true; more; batches++ {
			more, err = s.IndexMessages(context.Background())
			require.NoError(t, err)
		}
		require.Zero(t, count("SELECT COUNT(*) FROM message_search_pending"))
		return batches
	}
	exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('a', 'sub-a', 'alice', '', 'user')")
	exec("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 450) INSERT INTO messages (id, seq, channel_id, identity_id, body) SELECT i, i, (SELECT id FROM channels LIMIT 1), 'a', 'First CAFE\u0301' FROM n")
	require.Equal(t, 3, index(), "in batches")
	require.Equal(t, 450, count(`SELECT COUNT(*) FROM message_search WHERE message_search MATCH '"café" "first"'`))

	exec("UPDATE messages SET body = 'second' WHERE id = 7")
	exec("DELETE FROM messages WHERE id = 8")
	require.Equal(t, 1, count("SELECT COUNT(*) FROM message_search_pending"))
	index()
	require.Equal(t, 448, count(`SELECT COUNT(*) FROM message_search WHERE message_search MATCH '"first"'`))
	require.Equal(t, 7, count(`SELECT rowid FROM message_search WHERE message_search MATCH '"second"'`))
	exec("UPDATE messages SET metadata = '{}' WHERE id = 9")
	require.Zero(t, count("SELECT COUNT(*) FROM message_search_pending"), "only the body is searched")
}
