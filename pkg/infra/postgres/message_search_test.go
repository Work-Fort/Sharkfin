// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"
)

func searchStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("SHARKFIN_DB")
	if !strings.HasPrefix(dsn, "postgres") {
		t.Skip("SHARKFIN_DB is not a Postgres DSN")
	}
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("message_search_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		admin.Close()
	})
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	s, err := Open(u.String())
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

// The index may only preselect too much: a letter in a body must be cut like its
// lowercase in a query, and what is in no word must separate words.
func TestSearchVectorCutsLikeSearchTokens(t *testing.T) {
	s := searchStore(t)
	var bodies, queries []string
	check := func() {
		t.Helper()
		rows, err := s.db.Query(`SELECT b, q FROM unnest($1::text[], $2::text[]) AS c(b, q)
			WHERE NOT tsvector_to_array(message_search_vector(q)) <@ tsvector_to_array(message_search_vector(b))`, bodies, queries)
		require.NoError(t, err)
		defer rows.Close()
		for rows.Next() {
			var b, q string
			require.NoError(t, rows.Scan(&b, &q))
			t.Errorf("a search for %+q leaves out %+q", q, b)
		}
		require.NoError(t, rows.Err())
		bodies, queries = nil, nil
	}
	for r := rune(1); r <= 0x323AF; r++ {
		if r >= 0xD800 && r < 0xE000 {
			continue
		}
		body := []rune(norm.NFC.String("ab" + string(r) + "cd"))
		if len(body) == 5 && unicode.In(body[2], unicode.L, unicode.M, unicode.N) {
			// Caseless letters of the big scripts are all alike.
			if lower := unicode.ToLower(body[2]); lower != body[2] || r < 0x3400 || r%97 == 0 {
				bodies, queries = append(bodies, "ab"+string(r)+"cd"), append(queries, "ab"+string(lower)+"cd")
			}
		} else if len(body) == 5 && (r < 0x3400 || r%97 == 0) {
			bodies, queries = append(bodies, "ab"+string(r)+"cd"), append(queries, "ab cd")
		}
		if len(bodies) == 5000 {
			check()
		}
	}
	check()
}

func TestSearchIndexIsMadeOnceAndUsed(t *testing.T) {
	s := searchStore(t)
	ctx := context.Background()
	_, err := s.db.Exec(`INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('a', 'sub-a', 'alice', '', 'user')`)
	require.NoError(t, err)
	_, err = s.db.Exec(`INSERT INTO messages (seq, channel_id, identity_id, body) SELECT n, (SELECT id FROM channels LIMIT 1), 'a', 'word' || n || ' https://example.com/needle' || n FROM generate_series(1, 5000) n`)
	require.NoError(t, err)

	// What an attempt that was cut off leaves.
	_, err = s.db.Exec("CREATE INDEX idx_messages_search ON messages USING gin (message_search_vector(body))")
	require.NoError(t, err)
	_, err = s.db.Exec("UPDATE pg_index SET indisvalid = FALSE WHERE indexrelid = to_regclass('idx_messages_search')")
	require.NoError(t, err)
	for range 2 {
		more, err := s.IndexMessages(ctx)
		require.NoError(t, err)
		require.False(t, more)
		ready, _, err := s.searchIndex(ctx, s.db)
		require.NoError(t, err)
		require.True(t, ready)
	}
	_, err = s.db.Exec("ANALYZE messages")
	require.NoError(t, err)
	rows, err := s.db.Query(`EXPLAIN SELECT m.id FROM messages m WHERE message_search_vector(m.body) @@ '(''needle17'') | ''searchall'''::tsquery ORDER BY m.created_at DESC, m.id DESC LIMIT 26`)
	require.NoError(t, err)
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		plan.WriteString(line + "\n")
	}
	require.Contains(t, plan.String(), "idx_messages_search")
}

func TestSearchVectorNeverFails(t *testing.T) {
	s := searchStore(t)
	for name, body := range map[string]string{
		"empty": "", "distinct": distinctWords(200_000), "distinct below the limit": distinctWords(83_000), "one word": strings.Repeat("a", 900_000), "encoded": strings.Repeat("я ", 160_000), "short words": strings.Repeat("a b c ", 80_000),
	} {
		var n int
		require.NoError(t, s.db.QueryRow("SELECT length(message_search_vector($1))", body).Scan(&n), name)
	}
}

func distinctWords(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%05x ", i)
	}
	return b.String()
}
