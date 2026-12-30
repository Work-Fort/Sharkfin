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

// TestMediaSharesMigration migrates a database at 050 with an attachment, and back.
func TestMediaSharesMigration(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig051_%d", time.Now().UnixNano())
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

	// The released migrations: everything up to 050.
	released := fstest.MapFS{}
	files, err := fs.Glob(embedMigrations, "migrations/*.sql")
	require.NoError(t, err)
	for _, f := range files {
		name := strings.TrimPrefix(f, "migrations/")
		if name[:3] > "050" {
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
	require.EqualValues(t, 50, version)

	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'alice', 'Alice', 'user')")
	require.NoError(t, err)

	_, err = db.Exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (900, 'u900', 'ops', TRUE, 'channel')")
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO attachments (id, uploader_identity_id, channel_id, backend, object_key, filename, content_type, size_bytes, sha256, status)
		VALUES ('att_1', 'i1', 900, 'fs', 'k', 'a.apk', 'application/zip', 1, 'x', 'attached')`)
	require.NoError(t, err)

	require.NoError(t, runMigrations(db))
	_, err = db.Exec("INSERT INTO media_share_links (id, attachment_id, channel_id, created_by, expires_at) VALUES ('tok', 'att_1', 900, 'i1', '2099-01-01 00:00:00')")
	require.NoError(t, err)
	var granted int
	const grants = "SELECT COUNT(*) FROM role_permissions WHERE permission = 'share_media' AND role IN ('admin', 'super_admin')"
	const allGrants = "SELECT COUNT(*) FROM role_permissions WHERE permission = 'share_media'"
	require.NoError(t, db.QueryRow(grants).Scan(&granted))
	require.Equal(t, 2, granted, "admin and super_admin")
	require.NoError(t, db.QueryRow(allGrants).Scan(&granted))
	require.Equal(t, 2, granted, "nobody else")

	sub, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err = goose.NewProvider(goose.DialectPostgres, db, sub, goose.WithGoMigrations(backfillReferences))
	require.NoError(t, err)
	_, err = provider.DownTo(context.Background(), 50)
	require.NoError(t, err)
	require.Error(t, db.QueryRow("SELECT COUNT(*) FROM media_share_links").Scan(&granted))
	require.NoError(t, db.QueryRow(grants).Scan(&granted))
	require.Zero(t, granted)
	var filename string
	require.NoError(t, db.QueryRow("SELECT filename FROM attachments WHERE id = 'att_1'").Scan(&filename))
	require.Equal(t, "a.apk", filename)
}

func TestMediaShares(t *testing.T) {
	storetest.MediaShares(t, func(t *testing.T) domain.Store { return newTestStore(t) })
}
