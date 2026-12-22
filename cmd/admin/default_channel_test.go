// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func TestChannelDefaultAndSettingCommands(t *testing.T) {
	db := filepath.Join(t.TempDir(), "s.db")
	s, err := sqlite.Open(db)
	require.NoError(t, err)
	_, err = s.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, s.Close())
	run := func(args ...string) (string, error) {
		cmd := NewAdminCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append(args, "--db", db))
		err := cmd.Execute()
		return out.String(), err
	}

	out, err := run("channel", "default", "#ops", "on")
	require.NoError(t, err)
	require.Contains(t, out, "New users join #ops")
	_, err = run("setting", "set", "media_max_upload", "100MiB")
	require.NoError(t, err)
	out, err = run("setting", "list")
	require.NoError(t, err)
	require.Contains(t, out, "ops:all")
	require.Contains(t, out, "100MiB")

	_, err = run("channel", "default", "ops", "off")
	require.NoError(t, err)
	out, err = run("setting", "list")
	require.NoError(t, err)
	require.NotContains(t, out, "ops:all")
	_, err = run("channel", "default", "ops", "maybe")
	require.Error(t, err)
	_, err = run("setting", "set", "media_max_upload", "lots")
	require.Error(t, err)
}
