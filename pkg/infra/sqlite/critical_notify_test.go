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

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

// TestCriticalNotifyMigration migrates a database at 049 with a member, and back.
func TestCriticalNotifyMigration(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "at049.db"))
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)

	// The released migrations: everything up to 049.
	released := fstest.MapFS{}
	files, err := fs.Glob(embedMigrations, "migrations/*.sql")
	require.NoError(t, err)
	for _, f := range files {
		name := strings.TrimPrefix(f, "migrations/")
		if name[:3] > "049" {
			continue
		}
		data, err := fs.ReadFile(embedMigrations, f)
		require.NoError(t, err)
		released[name] = &fstest.MapFile{Data: data}
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, released)
	require.NoError(t, err)
	_, err = provider.Up(context.Background())
	require.NoError(t, err)
	version, err := provider.GetDBVersion(context.Background())
	require.NoError(t, err)
	require.EqualValues(t, 49, version)

	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'alice', 'Alice', 'user')")
	require.NoError(t, err)

	_, err = db.Exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (900, 'u900', 'ops', TRUE, 'channel')")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO channel_members (channel_id, identity_id, notify_level) VALUES (900, 'i1', 'mentions')")
	require.NoError(t, err)

	require.NoError(t, runMigrations(db))
	var level string
	var critical bool
	require.NoError(t, db.QueryRow("SELECT notify_level, notify_critical FROM channel_members WHERE channel_id = 900").Scan(&level, &critical))
	require.Equal(t, "mentions", level)
	require.False(t, critical, "nobody is opted in")

	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err = goose.NewProvider(goose.DialectSQLite3, db, sub, goose.WithGoMigrations(backfillReferences))
	require.NoError(t, err)
	_, err = provider.DownTo(context.Background(), 49)
	require.NoError(t, err)
	require.Error(t, db.QueryRow("SELECT notify_critical FROM channel_members").Scan(&critical))
	require.NoError(t, db.QueryRow("SELECT notify_level FROM channel_members WHERE channel_id = 900").Scan(&level))
	require.Equal(t, "mentions", level)
}

func TestCriticalNotify(t *testing.T) {
	storetest.CriticalNotify(t, func(t *testing.T) domain.Store { return newTestStore(t) })
}
