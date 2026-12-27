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

func TestProvisioning(t *testing.T) { storetest.Provisioning(t, openIdentityStore) }

// TestMigration054 upgrades a database with a channel, and goes back.
func TestMigration054(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig054_%d", time.Now().UnixNano())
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
	_, err = provider.UpTo(t.Context(), 53)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (10, 'u-10', 'dev', TRUE, 'channel')")
	require.NoError(t, err)

	for range 2 {
		_, err = provider.UpTo(t.Context(), 54)
		require.NoError(t, err)
		var revision int
		var used bool
		var mode *string
		require.NoError(t, db.QueryRow("SELECT revision, ever_used, audience_mode FROM channels WHERE id = 10").Scan(&revision, &used, &mode))
		require.Equal(t, 1, revision)
		require.True(t, used, "nobody knows whether an older channel was used")
		require.Nil(t, mode)
		_, err = provider.DownTo(t.Context(), 53)
		require.NoError(t, err)
		_, err = db.Exec("UPDATE channels SET name = name || 'x' WHERE id = 10")
		require.NoError(t, err, "no trigger is left")
	}
}
