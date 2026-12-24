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
)

// TestAgentControlMigrationFollowsMoveChannel opens a database that a release
// without agent_control already migrated to 046. Goose refuses to apply a
// lower-numbered migration later, so agent_control must come after 046.
func TestAgentControlMigrationFollowsMoveChannel(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("sf_mig047_%d", time.Now().UnixNano())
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

	// The released migrations: everything up to 046 but agent_control.
	released := fstest.MapFS{}
	files, err := fs.Glob(embedMigrations, "migrations/*.sql")
	require.NoError(t, err)
	for _, f := range files {
		name := strings.TrimPrefix(f, "migrations/")
		if name[:3] > "046" || strings.HasSuffix(name, "_agent_control.sql") {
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
	require.EqualValues(t, 46, version)

	_, err = db.Exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('i1', 'a1', 'alice', 'Alice', 'user')")
	require.NoError(t, err)

	require.NoError(t, runMigrations(db))

	require.NoError(t, db.QueryRow("SELECT MAX(version_id) FROM goose_db_version").Scan(&version))
	require.GreaterOrEqual(t, version, int64(47))
	var n int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM role_permissions WHERE permission IN ('agent_control:hold', 'agent_control:release')").Scan(&n))
	require.Equal(t, 4, n, "admin and super_admin can hold and release")
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM sessions WHERE person").Scan(&n), "sessions.person exists")
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM identities WHERE username = 'alice'").Scan(&n))
	require.Equal(t, 1, n, "existing rows survive")
}
