// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestMessageReferenceEdits(t *testing.T) { storetest.MessageReferenceEdits(t, openIdentityStore) }

// TestMessageReferencesMigration upgrades a database at 064 with messages in it.
func TestMessageReferencesMigration(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "at064.db"))
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)

	before := fstest.MapFS{}
	files, err := fs.Glob(embedMigrations, "migrations/*.sql")
	require.NoError(t, err)
	for _, f := range files {
		name := strings.TrimPrefix(f, "migrations/")
		if name[:3] > "064" {
			continue
		}
		data, err := fs.ReadFile(embedMigrations, f)
		require.NoError(t, err)
		before[name] = &fstest.MapFile{Data: data}
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, before)
	require.NoError(t, err)
	_, err = provider.Up(context.Background())
	require.NoError(t, err)

	storetest.MessageReferencesMigration(t, db, func(q string) string { return q }, func() error { return runMigrations(db) })
}
