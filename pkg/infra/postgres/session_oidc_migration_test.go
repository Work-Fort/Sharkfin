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

// TestMigration055 leaves older sessions without an OIDC issuer and subject.
func TestMigration055(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig055_%d", time.Now().UnixNano())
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
