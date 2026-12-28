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

// TestMigration059 adds the push tables to a database with an identity, and
// removes them again.
func TestMigration059(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	scratch := fmt.Sprintf("sf_mig059_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + scratch); err != nil {
		t.Skipf("cannot create scratch database: %v", err)
	}
	defer admin.Exec("DROP DATABASE IF EXISTS " + scratch + " WITH (FORCE)")
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + scratch
	db, err := sql.Open("pgx", u.String())
	require.NoError(t, err)
	defer db.Close()
	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectPostgres, db, sub)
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

// A message whose transaction started earlier can appear after a later one. A
// cursor must wait for it.
func TestNotificationHeadWaitsForEarlierTransactions(t *testing.T) {
	s := newTestStore(t)
	alice, bob := upsertTestIdentity(t, s, "alice"), upsertTestIdentity(t, s, "bob")
	ch, err := s.CreateChannel("design", true, []string{alice, bob}, "channel")
	require.NoError(t, err)
	first, _, err := s.SendMessage(ch, bob, "first", nil, nil, nil)
	require.NoError(t, err)
	// Earlier tests used up the IDs before it.
	_, err = s.db.Exec("UPDATE messages SET created_at = NOW() - INTERVAL '4 seconds'")
	require.NoError(t, err)

	tx, err := s.db.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	var slow int64
	require.NoError(t, tx.QueryRow("INSERT INTO messages (channel_id, identity_id, body, seq) VALUES ($1, $2, 'slow', 1000) RETURNING id", ch, bob).Scan(&slow))
	fast, _, err := s.SendMessage(ch, bob, "fast", nil, nil, nil)
	require.NoError(t, err)
	require.Greater(t, fast, slow)

	settled, latest, err := s.NotificationHead()
	require.NoError(t, err)
	require.Equal(t, fast, latest)
	require.Equal(t, first, settled)

	require.NoError(t, tx.Commit())
	settled, _, err = s.NotificationHead()
	require.NoError(t, err)
	require.Equal(t, fast, settled)

	// The gap of a rolled back insert doesn't hold readers up for long.
	_, err = s.db.Exec("DELETE FROM messages WHERE id = $1", slow)
	require.NoError(t, err)
	_, err = s.db.Exec("UPDATE messages SET created_at = NOW() - INTERVAL '4 seconds'")
	require.NoError(t, err)
	settled, _, err = s.NotificationHead()
	require.NoError(t, err)
	require.Equal(t, fast, settled)
}
