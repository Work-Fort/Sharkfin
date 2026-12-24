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

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestReactionWakes(t *testing.T) { storetest.ReactionWakes(t, openIdentityStore) }

// A database at 048, the message statistics index, gets reaction_wakes next
// and keeps its reactions.
func TestReactionWakesMigrationFollowsMessageStats(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig049_%d", time.Now().UnixNano())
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

	migrations, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 48)
	require.NoError(t, err)
	for _, q := range []string{
		"INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'alice', 'Alice', 'user')",
		"INSERT INTO channels (id, name, public) VALUES (1, 'dev', true)",
		"INSERT INTO messages (id, channel_id, identity_id, body, seq) VALUES (1, 1, 'i1', 'hi', 1)",
		"INSERT INTO message_reactions (message_id, identity_id, emoji) VALUES (1, 'i1', 'a'), (1, 'i1', 'b')",
	} {
		_, err = db.Exec(q)
		require.NoError(t, err, q)
	}

	require.NoError(t, runMigrations(db))
	var n, ids int
	require.NoError(t, db.QueryRow("SELECT COUNT(*), COUNT(DISTINCT reaction_id) FROM message_reactions").Scan(&n, &ids))
	require.Equal(t, 2, n)
	require.Equal(t, 2, ids)
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM pg_indexes WHERE indexname = 'idx_messages_created_at'").Scan(&n))
	require.Equal(t, 1, n)
}
