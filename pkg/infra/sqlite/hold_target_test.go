// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestHoldTargetChannels(t *testing.T) { storetest.HoldTargetChannels(t, openIdentityStore) }

// TestHoldTargetMigrationFillsOldMessages upgrades a database at 050 with
// messages that already name a hold target, and one whose metadata is not JSON.
func TestHoldTargetMigrationFillsOldMessages(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "at050.db"))
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)

	before := fstest.MapFS{}
	files, err := fs.Glob(embedMigrations, "migrations/*.sql")
	require.NoError(t, err)
	for _, f := range files {
		name := strings.TrimPrefix(f, "migrations/")
		if name[:3] > "050" {
			continue
		}
		data, err := fs.ReadFile(embedMigrations, f)
		require.NoError(t, err)
		before[name] = &fstest.MapFile{Data: data}
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, before)
	require.NoError(t, err)
	_, err = provider.Up(context.Background())
	require.NoError(t, err)

	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'alice', 'Alice', 'agent')")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (1000, '6f1c1a52-6f0e-4c39-9d0b-0a4f3a1f7a01', 'old', 1, 'channel')")
	require.NoError(t, err)
	for i, metadata := range []any{
		`{"sender_metadata":{"hold_target":"worker:w1","label":"{x}"}}`,
		`{"hold_target":"worker:w1"}`,
		`not JSON "hold_target"`,
		nil,
	} {
		_, err = db.Exec("INSERT INTO messages (id, channel_id, seq, identity_id, body, metadata) VALUES (?1, 1000, ?1, 'i1', 'hi', ?2)", i+1, metadata)
		require.NoError(t, err)
	}

	require.NoError(t, runMigrations(db))

	rows, err := db.Query("SELECT id, hold_target FROM messages WHERE hold_target IS NOT NULL")
	require.NoError(t, err)
	defer rows.Close()
	got := map[int]string{}
	for rows.Next() {
		var id int
		var target string
		require.NoError(t, rows.Scan(&id, &target))
		got[id] = target
	}
	require.NoError(t, rows.Err())
	require.Equal(t, map[int]string{1: "worker:w1"}, got)
}
