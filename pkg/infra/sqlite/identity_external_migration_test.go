// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

// TestMigration057 adds the column and marks nobody: the daemon does that.
func TestMigration057(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 56)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'tester:sub-1', 't-kevin', 'Kevin', 'user'), ('i2', 'sub-1', 'kazw', 'Kaz', 'user'), ('i3', 'TESTER:foo', 'foo', 'Foo', 'user')")
	require.NoError(t, err)

	for range 2 {
		_, err = provider.UpTo(t.Context(), 57)
		require.NoError(t, err)
		for _, id := range []string{"i1", "i2", "i3"} {
			var external bool
			require.NoError(t, db.QueryRow("SELECT external FROM identities WHERE id = '"+id+"'").Scan(&external))
			require.False(t, external, id)
		}
		_, err = provider.DownTo(t.Context(), 56)
		require.NoError(t, err)
		_, err = db.Exec("SELECT external FROM identities")
		require.Error(t, err, "the column is gone")
	}
	_, err = provider.UpTo(t.Context(), 57)
	require.NoError(t, err)
}
