// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestProvisioning(t *testing.T) { storetest.Provisioning(t, openIdentityStore) }

// TestMigration054 upgrades a database with a channel, and goes back.
func TestMigration054(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 53)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (10, 'u-10', 'dev', TRUE, 'channel')")
	require.NoError(t, err)

	for range 2 {
		_, err = provider.UpTo(t.Context(), 54)
		require.NoError(t, err)
		var revision int
		var used bool
		var mode *string
		require.NoError(t, db.QueryRow("SELECT revision, ever_used, audience_mode FROM channels WHERE id = 10").Scan(&revision, &used, &mode))
		require.Equal(t, 1, revision)
		require.True(t, used, "nobody knows whether an older channel was used")
		require.Nil(t, mode)
		_, err = provider.DownTo(t.Context(), 53)
		require.NoError(t, err)
		_, err = db.Exec("UPDATE channels SET name = name || 'x' WHERE id = 10")
		require.NoError(t, err, "no trigger is left")
	}
}
