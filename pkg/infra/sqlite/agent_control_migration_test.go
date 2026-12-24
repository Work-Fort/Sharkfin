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
)

// TestAgentControlMigrationFollowsMoveChannel opens a database that a release
// without agent_control already migrated to 046. Goose refuses to apply a
// lower-numbered migration later, so agent_control must come after 046.
func TestAgentControlMigrationFollowsMoveChannel(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "at046.db"))
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)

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
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, released)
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
