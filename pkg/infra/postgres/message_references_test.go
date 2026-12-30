// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestMessageReferenceEdits(t *testing.T) { storetest.MessageReferenceEdits(t, openIdentityStore) }

// TestMessageReferencesMigration upgrades a database at 064 with messages in it.
func TestMessageReferencesMigration(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	scratch := fmt.Sprintf("sf_mig067_%d", time.Now().UnixNano())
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
	provider, err := goose.NewProvider(goose.DialectPostgres, db, before)
	require.NoError(t, err)
	_, err = provider.Up(context.Background())
	require.NoError(t, err)

	rebind := func(q string) string {
		for n := 1; strings.Contains(q, "?"); n++ {
			q = strings.Replace(q, "?", fmt.Sprintf("$%d", n), 1)
		}
		return q
	}
	storetest.MessageReferencesMigration(t, db, rebind, func() error { return runMigrations(db) })
}
