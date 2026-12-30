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
	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestCustomMedia(t *testing.T) {
	storetest.CustomMedia(t, func(t *testing.T) domain.Store { return newTestStore(t) })
}

// TestMigration056 goes back to 055, which removes the catalog and custom
// reactions and leaves the others, and upgrades from 055 again.
func TestMigration056(t *testing.T) {
	_ = newTestStore(t) // skips without Postgres
	admin, err := sql.Open("pgx", os.Getenv("SHARKFIN_DB"))
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig056_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Skipf("cannot create scratch database: %v", err)
	}
	defer admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
	u, err := url.Parse(os.Getenv("SHARKFIN_DB"))
	require.NoError(t, err)
	u.Path = "/" + name
	s, err := Open(u.String())
	require.NoError(t, err)
	defer s.Close()
	alice, err := s.UpsertIdentity("sub-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	ch, err := s.CreateChannel("migrating-down", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	m := &domain.CustomMedia{ID: "cm_1", Kind: domain.CustomMediaEmoji, Scope: domain.CustomMediaScopeFort, Name: "wave", AltText: "x", CreatedByID: alice.ID}
	require.NoError(t, s.CreateCustomMedia(m))
	id, _, err := s.SendMessage(ch, alice.ID, "hi", nil, nil, nil)
	require.NoError(t, err)
	_, err = s.AddCustomReaction(id, alice.ID, m.ID)
	require.NoError(t, err)
	_, err = s.AddReaction(id, alice.ID, "👍")
	require.NoError(t, err)

	files, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectPostgres, s.db, files, goose.WithGoMigrations(backfillReferences))
	require.NoError(t, err)
	for range 2 {
		_, err = provider.DownTo(t.Context(), 55)
		require.NoError(t, err)
		_, err = s.db.Exec("SELECT 1 FROM custom_media")
		require.Error(t, err, "the catalog is gone")
		var n int
		require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM message_reactions").Scan(&n))
		require.Equal(t, 1, n)
		require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM role_permissions WHERE permission IN ('emoji:use', 'emoji:manage')").Scan(&n))
		require.Zero(t, n)
		// 055 stays applied.
		_, err = s.db.Exec("DELETE FROM sessions")
		require.NoError(t, err)
		_, err = s.db.Exec("INSERT INTO sessions (token_hash, identity_id, auth_method, issuer, person, groups_json, expires_at, oidc_issuer, oidc_subject) VALUES ('h1', $1, 'oidc', 'https://id.example', TRUE, '[]', '2099-01-01 00:00:00', 'https://id.example/', 'raw-sub')", alice.ID)
		require.NoError(t, err)

		_, err = provider.UpTo(t.Context(), 56)
		require.NoError(t, err)
		var issuer, subject string
		require.NoError(t, s.db.QueryRow("SELECT oidc_issuer, oidc_subject FROM sessions WHERE token_hash = 'h1'").Scan(&issuer, &subject))
		require.Equal(t, "https://id.example/", issuer)
		require.Equal(t, "raw-sub", subject)
		require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM message_reactions WHERE emoji = '👍' AND custom_emoji_id IS NULL").Scan(&n))
		require.Equal(t, 1, n)
		require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM roles WHERE name NOT IN (SELECT role FROM role_permissions WHERE permission = 'emoji:use')").Scan(&n))
		require.Zero(t, n, "every role may use custom emojis")
		l, err := s.GetCustomMediaLimits()
		require.NoError(t, err)
		require.Equal(t, domain.DefaultCustomMediaLimits, l)
	}
}
