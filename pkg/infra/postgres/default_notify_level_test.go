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

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

// TestDefaultNotifyLevelMigration migrates a database at 057 with a member, and back.
func TestDefaultNotifyLevelMigration(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig058_%d", time.Now().UnixNano())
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

	// The released migrations: everything up to 057.
	released := fstest.MapFS{}
	files, err := fs.Glob(embedMigrations, "migrations/*.sql")
	require.NoError(t, err)
	for _, f := range files {
		name := strings.TrimPrefix(f, "migrations/")
		if name[:3] > "057" {
			continue
		}
		data, err := fs.ReadFile(embedMigrations, f)
		require.NoError(t, err)
		released[name] = &fstest.MapFile{Data: data}
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, released)
	require.NoError(t, err)
	_, err = provider.Up(context.Background())
	require.NoError(t, err)
	version, err := provider.GetDBVersion(context.Background())
	require.NoError(t, err)
	require.EqualValues(t, 57, version)

	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'alice', 'Alice', 'user')")
	require.NoError(t, err)

	_, err = db.Exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (900, 'u900', 'ops', TRUE, 'channel')")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO channel_members (channel_id, identity_id, notify_level) VALUES (900, 'i1', 'all')")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO identity_notification_preferences (identity_id, desktop_mode, mobile_mode) VALUES ('i1', 'none', 'mentions')")
	require.NoError(t, err)

	require.NoError(t, runMigrations(db))
	requireRow := func(query string, want ...string) {
		t.Helper()
		got := make([]string, len(want))
		dest := make([]any, len(want))
		for i := range got {
			dest[i] = &got[i]
		}
		require.NoError(t, db.QueryRow(query).Scan(dest...))
		require.Equal(t, want, got)
	}
	requireRow("SELECT notify_level FROM channel_members WHERE channel_id = 900", "all")
	requireRow("SELECT desktop_mode, mobile_mode, default_channel_notify_level FROM identity_notification_preferences", "none", "mentions", "mentions")
	_, err = db.Exec("UPDATE identity_notification_preferences SET default_channel_notify_level = 'loud'")
	require.Error(t, err)

	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err = goose.NewProvider(goose.DialectPostgres, db, sub, goose.WithGoMigrations(backfillReferences))
	require.NoError(t, err)
	_, err = provider.DownTo(context.Background(), 57)
	require.NoError(t, err)
	_, err = db.Exec("SELECT default_channel_notify_level FROM identity_notification_preferences")
	require.Error(t, err)
	requireRow("SELECT desktop_mode, mobile_mode FROM identity_notification_preferences", "none", "mentions")
}

func TestDefaultNotifyLevel(t *testing.T) {
	storetest.DefaultNotifyLevel(t, func(t *testing.T) domain.Store { return newTestStore(t) })
}
