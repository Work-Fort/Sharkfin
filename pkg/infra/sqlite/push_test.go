// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

// TestMigration059 adds the push tables to a database with an identity, and
// removes them again.
func TestMigration059(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "m.db")+"?_pragma=foreign_keys(1)")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 58)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'sub-1', 'alice', 'Alice', 'user')")
	require.NoError(t, err)

	const insert = "INSERT INTO push_registrations (identity_id, registration_id, generation, transport, wake_token, endpoint_url, created_at) VALUES "
	for range 2 {
		_, err = provider.UpTo(t.Context(), 59)
		require.NoError(t, err)
		_, err = db.Exec(insert + "('i1', 'r1', 1, 'relay', 'token', NULL, CURRENT_TIMESTAMP)")
		require.NoError(t, err)
		for _, bad := range []string{
			"('i1', 'r2', 1, 'carrier-pigeon', 'token', NULL, CURRENT_TIMESTAMP)",
			"('i1', 'r2', 1, 'relay', NULL, 'https://up.example.com', CURRENT_TIMESTAMP)",
			"('i1', 'r2', 0, 'unifiedpush', 'token', NULL, CURRENT_TIMESTAMP)",
			"('nobody', 'r2', 1, 'relay', 'token', NULL, CURRENT_TIMESTAMP)",
		} {
			_, err = db.Exec(insert + bad)
			require.Error(t, err, bad)
		}
		_, err = db.Exec("INSERT INTO push_sender_key (singleton, key_id, seed, created_at) VALUES (2, 'k', 's', CURRENT_TIMESTAMP)")
		require.Error(t, err, "there is one key")
		_, err = provider.DownTo(t.Context(), 58)
		require.NoError(t, err)
		for _, table := range []string{"push_registrations", "push_sender_key"} {
			_, err = db.Exec("SELECT 1 FROM " + table)
			require.Error(t, err)
		}
	}
	var name string
	require.NoError(t, db.QueryRow("SELECT username FROM identities WHERE id = 'i1'").Scan(&name))
	require.Equal(t, "alice", name)
}

func TestPush(t *testing.T) {
	storetest.Push(t, func(t *testing.T) domain.Store { return newTestStore(t) })
}
