// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

// TestMigration029BackfillsSeq migrates a scratch database to 028, inserts
// interleaved messages, applies 029 and checks the per-channel backfill.
// Skips when the test role cannot create databases.
func TestMigration029BackfillsSeq(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig029_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Skipf("cannot create scratch database: %v", err)
	}
	defer admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + name
	scratch := u.String()

	db, err := sql.Open("pgx", scratch)
	require.NoError(t, err)
	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectPostgres, db, sub)
	require.NoError(t, err)
	_, err = provider.UpTo(context.Background(), 28)
	require.NoError(t, err)

	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'alice', 'Alice', 'user')")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (10, $1, 'dev', TRUE, 'channel'), (20, $2, 'dm-x', FALSE, 'dm'), (30, $3, 'empty', TRUE, 'channel')",
		uuid.NewString(), uuid.NewString(), uuid.NewString())
	require.NoError(t, err)
	for _, ch := range []int{10, 20, 10, 10, 20} {
		_, err = db.Exec("INSERT INTO messages (channel_id, identity_id, body) VALUES ($1, 'i1', 'x')", ch)
		require.NoError(t, err)
	}
	_, err = provider.Up(context.Background())
	require.NoError(t, err)

	rows, err := db.Query("SELECT channel_id, seq FROM messages ORDER BY id")
	require.NoError(t, err)
	var got [][2]int64
	for rows.Next() {
		var r [2]int64
		require.NoError(t, rows.Scan(&r[0], &r[1]))
		got = append(got, r)
	}
	require.NoError(t, rows.Close())
	require.Equal(t, [][2]int64{{10, 1}, {20, 1}, {10, 2}, {10, 3}, {20, 2}}, got)

	for ch, want := range map[int64]int64{10: 3, 20: 2, 30: 0} {
		var n int64
		require.NoError(t, db.QueryRow("SELECT last_seq FROM channels WHERE id = $1", ch).Scan(&n))
		require.Equal(t, want, n, "channel %d", ch)
	}
	_, err = db.Exec("INSERT INTO messages (channel_id, seq, identity_id, body) VALUES (10, 3, 'i1', 'dup')")
	require.Error(t, err, "unique (channel_id, seq)")
	require.NoError(t, db.Close())
}
