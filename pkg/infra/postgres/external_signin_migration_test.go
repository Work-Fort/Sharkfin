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

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// TestMigration060 takes the sign-ins from sessions that prove them.
func TestMigration060(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig060_%d", time.Now().UnixNano())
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
