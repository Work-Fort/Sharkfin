// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

// TestMigration057 adds the column and marks nobody: the daemon does that.
func TestMigration057(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig057_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Skipf("cannot create scratch database: %v", err)
	}
	defer admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + name
	db, err := sql.Open("pgx", u.String())
	require.NoError(t, err)
	defer db.Close()
	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectPostgres, db, sub)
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
