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

// TestMigration057 marks the accounts with the default outside prefix external.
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
	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'tester:sub-1', 't-kevin', 'Kevin', 'user'), ('i2', 'sub-1', 'kazw', 'Kaz', 'user')")
	require.NoError(t, err)

	for range 2 {
		_, err = provider.UpTo(t.Context(), 57)
		require.NoError(t, err)
		for id, want := range map[string]bool{"i1": true, "i2": false} {
			var external bool
			require.NoError(t, db.QueryRow("SELECT external FROM identities WHERE id = '"+id+"'").Scan(&external))
			require.Equal(t, want, external, id)
		}
		_, err = provider.DownTo(t.Context(), 56)
		require.NoError(t, err)
		_, err = db.Exec("SELECT external FROM identities")
		require.Error(t, err, "the column is gone")
	}
	_, err = provider.UpTo(t.Context(), 57)
	require.NoError(t, err)
}
