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

// TestMigration055 leaves older sessions without an OIDC issuer and subject.
func TestMigration055(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 54)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'tester:sub-1', 't-alice', 'Alice', 'user')")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO sessions (token_hash, identity_id, auth_method, issuer, person, groups_json, expires_at) VALUES ('h1', 'i1', 'oidc', 'https://id.example', TRUE, '[]', '2099-01-01 00:00:00')")
	require.NoError(t, err)

	for range 2 {
		_, err = provider.UpTo(t.Context(), 55)
		require.NoError(t, err)
		var issuer, subject string
		require.NoError(t, db.QueryRow("SELECT oidc_issuer, oidc_subject FROM sessions WHERE token_hash = 'h1'").Scan(&issuer, &subject))
		require.Empty(t, issuer+subject, "nothing is guessed")
		_, err = provider.DownTo(t.Context(), 54)
		require.NoError(t, err)
	}
}
