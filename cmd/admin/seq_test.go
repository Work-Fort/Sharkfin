// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
	"github.com/Work-Fort/sharkfin/pkg/seqrewrite"
)

func runAdmin(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()
	cmd := NewAdminCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func TestAdminSeqCutoverCommands(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sharkfin.db")
	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	alice, err := s.UpsertIdentity("a", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	noise, err := s.CreateChannel("noise", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	dev, err := s.CreateChannel("dev", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	for i := 0; i < 4; i++ {
		_, _, err = s.SendMessage(noise, alice.ID, "noise", nil, nil, nil)
		require.NoError(t, err)
	}
	target, _, err := s.SendMessage(dev, alice.ID, "target", nil, nil, nil)
	require.NoError(t, err)
	ref, _, err := s.SendMessage(dev, alice.ID, "see #dev#"+strconv.FormatInt(target, 10), nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, s.Close())
	maxID := strconv.FormatInt(ref, 10)

	mapPath := filepath.Join(dir, "map.json")
	_, stderr, err := runAdmin(t, "", "seq-map", "--db", dbPath, "--max-id", maxID, "-o", mapPath)
	require.NoError(t, err)
	require.Contains(t, stderr, "cutoff_max_id "+maxID)
	raw, err := os.ReadFile(mapPath)
	require.NoError(t, err)
	var m seqrewrite.Map
	require.NoError(t, json.Unmarshal(raw, &m))
	seq, ok := m.Lookup("dev", strconv.FormatInt(target, 10))
	require.True(t, ok)
	require.Equal(t, int64(1), seq)

	out, stderr, err := runAdmin(t, "flow note: #dev#"+strconv.FormatInt(target, 10)+" and #dev#999\n", "rewrite-text", "--map", mapPath)
	require.NoError(t, err)
	require.Equal(t, "flow note: #dev#1 and #dev#999\n", out)
	require.Contains(t, stderr, "rewrote 1 references")

	out, _, err = runAdmin(t, "", "rewrite-refs", "--db", dbPath, "--max-id", maxID)
	require.NoError(t, err)
	require.Contains(t, out, "+ see #dev#1")
	require.Contains(t, out, "dry run")

	out, _, err = runAdmin(t, "", "rewrite-refs", "--db", dbPath, "--max-id", maxID, "--apply")
	require.NoError(t, err)
	require.Contains(t, out, "applied")
	_, _, err = runAdmin(t, "", "rewrite-refs", "--db", dbPath, "--max-id", maxID, "--apply")
	require.ErrorIs(t, err, seqrewrite.ErrAlreadyRewritten)

	s, err = sqlite.Open(dbPath)
	require.NoError(t, err)
	defer s.Close()
	msg, err := s.GetMessageByID(ref)
	require.NoError(t, err)
	require.Equal(t, "see #dev#1", msg.Body)

	_, _, err = runAdmin(t, "", "rewrite-refs", "--db", dbPath)
	require.Error(t, err)
}
