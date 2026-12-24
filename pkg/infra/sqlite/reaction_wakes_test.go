// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestReactionWakes(t *testing.T) { storetest.ReactionWakes(t, openIdentityStore) }

// The migration rebuilds message_reactions, keeping its rows, both ways.
func TestReactionWakesMigrationKeepsReactions(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "at047.db"))
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	migrations, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrations)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 47)
	require.NoError(t, err)
	for _, q := range []string{
		"INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'alice', 'Alice', 'user')",
		"INSERT INTO channels (id, name, public) VALUES (1, 'dev', 1)",
		"INSERT INTO messages (id, channel_id, identity_id, body, seq) VALUES (1, 1, 'i1', 'hi', 1)",
		"INSERT INTO message_reactions (message_id, identity_id, emoji, created_at) VALUES (1, 'i1', 'b', '2026-01-02'), (1, 'i1', 'a', '2026-01-01')",
	} {
		_, err = db.Exec(q)
		require.NoError(t, err, q)
	}
	emojis := func(order string) (out string) {
		require.NoError(t, db.QueryRow("SELECT group_concat(emoji, '') FROM (SELECT emoji FROM message_reactions ORDER BY "+order+")").Scan(&out))
		return out
	}

	_, err = provider.UpTo(t.Context(), 48)
	require.NoError(t, err)
	require.Equal(t, "ab", emojis("reaction_id"))
	_, err = provider.DownTo(t.Context(), 47)
	require.NoError(t, err)
	require.Equal(t, "ab", emojis("created_at"))
}
