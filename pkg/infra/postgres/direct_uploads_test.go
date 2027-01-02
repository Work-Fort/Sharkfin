// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"io/fs"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestDirectUploads(t *testing.T) {
	s := newTestStore(t)
	storetest.DirectUploads(t, s, s.db)
}

func TestMediaBlobs(t *testing.T) {
	storetest.MediaBlobs(t, newTestStore(t).MediaStore())
}

// TestMigration075 goes back to 074, which takes the triggers too, and upgrades
// from it again.
func TestMigration075(t *testing.T) {
	s := newTestStore(t)
	files, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectPostgres, s.db, files, goose.WithGoMigrations(backfillReferences))
	require.NoError(t, err)
	_, err = provider.DownTo(t.Context(), 74)
	require.NoError(t, err)
	_, err = s.db.Exec("SELECT 1 FROM object_deletions")
	require.Error(t, err)
	_, err = s.db.Exec("DELETE FROM attachments")
	require.NoError(t, err, "no trigger is left behind")
	_, err = provider.Up(t.Context())
	require.NoError(t, err)
	storetest.DirectUploads(t, s, s.db)
}
