// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func runAliasAdmin(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewAdminCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestAdminAliasCommands(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sharkfin.db")
	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	_, err = s.CreateChannel("agent-sharkfin", true, nil, "channel")
	require.NoError(t, err)
	_, err = s.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, s.Close())

	// Rename auto-records the old name; list shows it.
	_, err = runAliasAdmin(t, "rename-channel", "--db", dbPath, "agent-sharkfin", "sharkfin")
	require.NoError(t, err)
	out, err := runAliasAdmin(t, "alias", "list", "--db", dbPath)
	require.NoError(t, err)
	require.Contains(t, out, "#agent-sharkfin")
	require.Contains(t, out, "#sharkfin")

	// Retroactive alias via the alias itself as channel ref.
	out, err = runAliasAdmin(t, "alias", "add", "--db", dbPath, "#agent-sharkfin", "#Sharkfin-Antigravity")
	require.NoError(t, err)
	require.Contains(t, out, "#sharkfin-antigravity -> #sharkfin")

	// Collisions and invalid names are rejected.
	_, err = runAliasAdmin(t, "alias", "add", "--db", dbPath, "sharkfin", "ops")
	require.Error(t, err)
	_, err = runAliasAdmin(t, "alias", "add", "--db", dbPath, "ops", "agent-sharkfin")
	require.Error(t, err)
	_, err = runAliasAdmin(t, "alias", "add", "--db", dbPath, "sharkfin", "bad name")
	require.Error(t, err)

	// Filtered list.
	out, err = runAliasAdmin(t, "alias", "list", "--db", dbPath, "ops")
	require.NoError(t, err)
	require.Contains(t, out, "No aliases")
	out, err = runAliasAdmin(t, "alias", "list", "--db", dbPath, "sharkfin")
	require.NoError(t, err)
	require.Contains(t, out, "#sharkfin-antigravity")

	// Remove frees the name.
	out, err = runAliasAdmin(t, "alias", "rm", "--db", dbPath, "sharkfin-antigravity")
	require.NoError(t, err)
	require.Contains(t, out, "Removed alias #sharkfin-antigravity")
	_, err = runAliasAdmin(t, "alias", "rm", "--db", dbPath, "sharkfin-antigravity")
	require.Error(t, err)
}
