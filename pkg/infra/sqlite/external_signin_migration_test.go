// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// TestMigration060 takes the sign-ins from sessions that prove them.
func TestMigration060(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 59)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO identities (id, auth_id, username, display_name, type) VALUES
		('i1', 'tester:sub-1', 'kevin', '', 'user'), ('i2', 'sub-2', 'kaz', '', 'user'),
		('i3', 'tester:new', 'rebound', '', 'user'), ('i4', 'tester:sub-4', 'old', '', 'user')`)
	require.NoError(t, err)
	for i, row := range [][3]string{
		{"i1", "https://a.example", "sub-1"}, {"i1", "https://a.example", "sub-1"}, {"i1", "https://b.example", "sub-1"},
		{"i2", "https://id.example", "sub-2"}, {"i3", "https://a.example", "sub-3"}, {"i4", "", ""},
	} {
		_, err = db.Exec(fmt.Sprintf(`INSERT INTO sessions (token_hash, identity_id, auth_method, oidc_issuer, oidc_subject, groups_json, expires_at)
			VALUES ('h%d', '%s', 'oidc', '%s', '%s', '[]', '2099-01-01 00:00:00')`, i, row[0], row[1], row[2]))
		require.NoError(t, err)
	}

	for range 2 {
		_, err = provider.UpTo(t.Context(), 60)
		require.NoError(t, err)
		got, err := (&Store{db: db}).ListExternalSignIns()
		require.NoError(t, err)
		require.Equal(t, []domain.ExternalSignIn{
			{IdentityID: "i1", AuthID: "tester:sub-1", Issuer: "https://a.example", Subject: "sub-1"},
			{IdentityID: "i1", AuthID: "tester:sub-1", Issuer: "https://b.example", Subject: "sub-1"},
		}, got)
		_, err = provider.DownTo(t.Context(), 59)
		require.NoError(t, err)
	}
}
