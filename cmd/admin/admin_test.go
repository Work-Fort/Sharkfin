// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestAdminKeyCreateAndRevoke(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sharkfin.db")
	credPath := filepath.Join(dir, "creds", "agent.key")

	// Pre-initialize database (seeds #general) and close before invoking CLI.
	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, s.Close())

	// Issue key for agent-infra-claude joining #general and writing to --out.
	createCmd := NewAdminCmd()
	var stdout, stderr bytes.Buffer
	createCmd.SetOut(&stdout)
	createCmd.SetErr(&stderr)
	createCmd.SetArgs([]string{
		"key", "create",
		"--db", dbPath,
		"--identity", "agent-infra-claude",
		"--type", "agent",
		"--ttl", "24h",
		"--join", "general",
		"--out", credPath,
	})
	require.NoError(t, createCmd.Execute())
	require.Empty(t, stdout.String(), "raw key must not be printed to stdout when --out is used")
	require.Contains(t, stderr.String(), "agent-infra-claude")

	info, err := os.Stat(credPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())

	keyBytes, err := os.ReadFile(credPath)
	require.NoError(t, err)
	rawKey := strings.TrimSpace(string(keyBytes))
	require.True(t, strings.HasPrefix(rawKey, auth.KeyTokenPrefix))
	require.NotContains(t, stderr.String(), rawKey)

	// Verify key validates via SessionManager with agent identity matching policy rules, and #general membership.
	s, err = sqlite.Open(dbPath)
	require.NoError(t, err)
	defer s.Close()

	sm := auth.NewSessionManager(s, 0)
	ident, _, err := sm.Validate(rawKey)
	require.NoError(t, err)
	require.Equal(t, "agent-infra-claude", ident.Username)
	require.Equal(t, "agent", ident.Type)

	pol, err := policy.Parse([]byte(`{
		"groups": {"ops": ["agent-infra-claude"]},
		"channels": [{"channel": "agent-infra-*", "read": ["group:ops"], "write": ["group:ops"]}]
	}`))
	require.NoError(t, err)
	require.True(t, pol.CanChannel(policy.Person{Subject: ident.ID, Username: ident.Username, TokenGroups: ident.Groups}, "agent-infra-claude", "write"))

	genCh, err := s.GetChannelByName("general")
	require.NoError(t, err)
	localIdent, err := s.GetIdentityByUsername("agent-infra-claude")
	require.NoError(t, err)
	isMember, err := s.IsChannelMember(genCh.ID, localIdent.ID)
	require.NoError(t, err)
	require.True(t, isMember)

	// Revoke via --file and verify key is rejected.
	revokeCmd := NewAdminCmd()
	var revOut bytes.Buffer
	revokeCmd.SetOut(&revOut)
	revokeCmd.SetArgs([]string{
		"key", "revoke",
		"--db", dbPath,
		"--file", credPath,
	})
	require.NoError(t, revokeCmd.Execute())

	_, _, err = sm.Validate(rawKey)
	require.Error(t, err)
}

func TestAdminKeyCreateWithNotifyLevelsAndSetNotify(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sharkfin.db")

	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	_, err = s.CreateChannel("agent-ops", true, nil, "channel")
	require.NoError(t, err)
	_, err = s.CreateChannel("noisy", true, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, s.Close())

	createCmd := NewAdminCmd()
	var stdout, stderr bytes.Buffer
	createCmd.SetOut(&stdout)
	createCmd.SetErr(&stderr)
	createCmd.SetArgs([]string{
		"key", "create",
		"--db", dbPath,
		"--identity", "agent-ops",
		"--type", "agent",
		"--join", "agent-ops:all,general:mentions,noisy:none",
	})
	require.NoError(t, createCmd.Execute())

	s, err = sqlite.Open(dbPath)
	require.NoError(t, err)
	defer s.Close()

	ident, err := s.GetIdentityByUsername("agent-ops")
	require.NoError(t, err)
	chOps, _ := s.GetChannelByName("agent-ops")
	chGen, _ := s.GetChannelByName("general")
	chNoisy, _ := s.GetChannelByName("noisy")

	_, lvl, err := s.GetChannelNotifyLevel(chOps.ID, ident.ID)
	require.NoError(t, err)
	require.Equal(t, "all", lvl)
	_, lvl, err = s.GetChannelNotifyLevel(chGen.ID, ident.ID)
	require.NoError(t, err)
	require.Equal(t, "mentions", lvl)
	_, lvl, err = s.GetChannelNotifyLevel(chNoisy.ID, ident.ID)
	require.NoError(t, err)
	require.Equal(t, "none", lvl)

	// Invalid --join level rejected cleanly
	badCmd := NewAdminCmd()
	badCmd.SetArgs([]string{
		"key", "create",
		"--db", dbPath,
		"--identity", "agent-bad",
		"--join", "general:loud",
	})
	require.Error(t, badCmd.Execute())

	// admin set-notify updates an identity's watch level
	setCmd := NewAdminCmd()
	var setOut bytes.Buffer
	setCmd.SetOut(&setOut)
	setCmd.SetArgs([]string{"set-notify", "--db", dbPath, "agent-ops", "noisy", "mentions"})
	require.NoError(t, setCmd.Execute())
	require.Contains(t, setOut.String(), `Set notify level "mentions" for "agent-ops" on #noisy`)

	_, lvl, err = s.GetChannelNotifyLevel(chNoisy.ID, ident.ID)
	require.NoError(t, err)
	require.Equal(t, "mentions", lvl)
}

func TestAdminListAndRenameChannels(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sharkfin.db")

	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	_, err = s.CreateChannel("agent-sharkfin-antigravity", true, nil, "channel")
	require.NoError(t, err)
	origCh, err := s.GetChannelByName("agent-sharkfin-antigravity")
	require.NoError(t, err)
	require.NotEmpty(t, origCh.UUID)
	require.NoError(t, s.Close())

	listCmd := NewAdminCmd()
	var listOut bytes.Buffer
	listCmd.SetOut(&listOut)
	listCmd.SetArgs([]string{"list-channels", "--db", dbPath})
	require.NoError(t, listCmd.Execute())
	require.Contains(t, listOut.String(), origCh.UUID)
	require.Contains(t, listOut.String(), "#agent-sharkfin-antigravity")

	// Rename by old name -> sharkfin
	renameCmd := NewAdminCmd()
	var renameOut bytes.Buffer
	renameCmd.SetOut(&renameOut)
	renameCmd.SetArgs([]string{"rename-channel", "--db", dbPath, "agent-sharkfin-antigravity", "sharkfin"})
	require.NoError(t, renameCmd.Execute())
	require.Contains(t, renameOut.String(), "#agent-sharkfin-antigravity -> #sharkfin")
	require.Contains(t, renameOut.String(), origCh.UUID)

	// Rename by UUID -> sharkfin-dev
	renameUUIDCmd := NewAdminCmd()
	var renameUUIDOut bytes.Buffer
	renameUUIDCmd.SetOut(&renameUUIDOut)
	renameUUIDCmd.SetArgs([]string{"rename-channel", "--db", dbPath, origCh.UUID, "sharkfin-dev"})
	require.NoError(t, renameUUIDCmd.Execute())
	require.Contains(t, renameUUIDOut.String(), "#sharkfin -> #sharkfin-dev")

	s, err = sqlite.Open(dbPath)
	require.NoError(t, err)
	defer s.Close()
	got, err := s.GetChannelByUUID(origCh.UUID)
	require.NoError(t, err)
	require.Equal(t, origCh.ID, got.ID)
	require.Equal(t, "sharkfin-dev", got.Name)
}

func TestAdminRenameChannelRenamesSubChannels(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sharkfin.db")
	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	parentID, err := s.CreateChannel("show", true, nil, "channel")
	require.NoError(t, err)
	_, err = s.CreateSubChannel(parentID, "show-editor", "editor", true, "", nil)
	require.NoError(t, err)
	require.NoError(t, s.Close())

	cmd := NewAdminCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"rename-channel", "--db", dbPath, "show", "studio"})
	require.NoError(t, cmd.Execute())
	require.Contains(t, out.String(), "#show -> #studio")
	require.Contains(t, out.String(), "#show-editor -> #studio-editor")
}

func TestAdminPolicyCommands(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sharkfin.db")
	polPath := filepath.Join(dir, "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{"groups":{"human":["alice"]},"channels":[{"channel":"general","read":["*"]}]}`), 0600))

	// Empty DB show reports none cleanly.
	showEmpty := NewAdminCmd()
	var emptyOut bytes.Buffer
	showEmpty.SetOut(&emptyOut)
	showEmpty.SetArgs([]string{"policy", "show", "--db", dbPath})
	require.NoError(t, showEmpty.Execute())
	require.Contains(t, emptyOut.String(), "No policy revisions")

	// Import validated policy into DB.
	impCmd := NewAdminCmd()
	var impOut bytes.Buffer
	impCmd.SetOut(&impOut)
	impCmd.SetArgs([]string{"policy", "import", polPath, "--db", dbPath, "--note", "cutover"})
	require.NoError(t, impCmd.Execute())
	require.Contains(t, impOut.String(), "Imported policy revision v1")

	// Show prints stored policy.
	showCmd := NewAdminCmd()
	var showOut bytes.Buffer
	showCmd.SetOut(&showOut)
	showCmd.SetArgs([]string{"policy", "show", "--db", dbPath})
	require.NoError(t, showCmd.Execute())
	require.Contains(t, showOut.String(), `"human":["alice"]`)

	// Revisions prints table.
	revsCmd := NewAdminCmd()
	var revsOut bytes.Buffer
	revsCmd.SetOut(&revsOut)
	revsCmd.SetArgs([]string{"policy", "revisions", "--db", dbPath})
	require.NoError(t, revsCmd.Execute())
	require.Contains(t, revsOut.String(), "v1")
	require.Contains(t, revsOut.String(), "cutover")
}

func TestAdminUserDeactivationAndChannelArchiveCommands(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sharkfin.db")

	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	_, err = s.UpsertIdentity("sub-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	_, err = s.CreateChannel("ops-old", true, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, s.Close())

	// Deactivate, list, reactivate user.
	deactCmd := NewAdminCmd()
	var deactOut bytes.Buffer
	deactCmd.SetOut(&deactOut)
	deactCmd.SetArgs([]string{"user", "deactivate", "alice", "--db", dbPath})
	require.NoError(t, deactCmd.Execute())
	require.Contains(t, deactOut.String(), "Deactivated identity \"alice\"")

	listCmd := NewAdminCmd()
	var listOut bytes.Buffer
	listCmd.SetOut(&listOut)
	listCmd.SetArgs([]string{"user", "list", "--db", dbPath})
	require.NoError(t, listCmd.Execute())
	require.Contains(t, listOut.String(), "deactivated")

	reactCmd := NewAdminCmd()
	var reactOut bytes.Buffer
	reactCmd.SetOut(&reactOut)
	reactCmd.SetArgs([]string{"user", "reactivate", "alice", "--db", dbPath})
	require.NoError(t, reactCmd.Execute())
	require.Contains(t, reactOut.String(), "Reactivated identity \"alice\"")

	// Mark an identity as a bot; unknown types are rejected.
	typeCmd := NewAdminCmd()
	var typeOut bytes.Buffer
	typeCmd.SetOut(&typeOut)
	typeCmd.SetArgs([]string{"user", "set-type", "alice", "service", "--db", dbPath})
	require.NoError(t, typeCmd.Execute())
	require.Contains(t, typeOut.String(), "Set type of \"alice\" to service")
	badTypeCmd := NewAdminCmd()
	badTypeCmd.SetOut(&bytes.Buffer{})
	badTypeCmd.SetErr(&bytes.Buffer{})
	badTypeCmd.SetArgs([]string{"user", "set-type", "alice", "bot", "--db", dbPath})
	require.ErrorContains(t, badTypeCmd.Execute(), "want user, agent, or service")

	// Archive and unarchive channel.
	archCmd := NewAdminCmd()
	var archOut bytes.Buffer
	archCmd.SetOut(&archOut)
	archCmd.SetArgs([]string{"channel", "archive", "ops-old", "--db", dbPath})
	require.NoError(t, archCmd.Execute())
	require.Contains(t, archOut.String(), "Archived #ops-old")

	unarchCmd := NewAdminCmd()
	var unarchOut bytes.Buffer
	unarchCmd.SetOut(&unarchOut)
	unarchCmd.SetArgs([]string{"channel", "unarchive", "ops-old", "--db", dbPath})
	require.NoError(t, unarchCmd.Execute())
	require.Contains(t, unarchOut.String(), "Unarchived #ops-old")
}

func TestAdminPolicyImportRefusesOutsideUsers(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sharkfin.db")
	issuers := filepath.Join(dir, "issuers.hujson")
	require.NoError(t, os.WriteFile(issuers, []byte(`{"issuers": [{"issuer": "https://id.example", "username_prefix": "ext-"}]}`), 0o600))
	importPolicy := func(entry string, flags ...string) error {
		file := filepath.Join(dir, "policy.hujson")
		require.NoError(t, os.WriteFile(file, []byte(`{"channels": [{"channel": "beta", "read": ["`+entry+`"]}]}`), 0o600))
		cmd := NewAdminCmd()
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs(append([]string{"policy", "import", file, "--db", dbPath}, flags...))
		return cmd.Execute()
	}

	require.ErrorContains(t, importPolicy("tester:1"), "tester:1: outside users get channels only through team:<slug>")
	require.ErrorContains(t, importPolicy("ext-ann", "--oidc-issuers-file", issuers), "ext-ann: outside users")
	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	rev, err := s.GetLatestPolicyRevision()
	require.NoError(t, err)
	require.Nil(t, rev)
	require.NoError(t, s.Close())
	require.NoError(t, importPolicy("team:testers"))
}

// Once the policy decides, the database roles are read-only here too.
func TestAdminRoleCommandsRefusedWhenPolicyActive(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "sharkfin.db")
	run := func(args ...string) error {
		cmd := NewAdminCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs(append(args, "--db", db))
		return cmd.Execute()
	}
	require.NoError(t, run("create-role", "helper"))
	s, err := sqlite.Open(db)
	require.NoError(t, err)
	require.NoError(t, s.SetSetting(domain.SettingPolicyUnified, "true"))
	require.NoError(t, s.Close())
	for _, args := range [][]string{{"set-role", "bob", "admin"}, {"create-role", "x"}, {"delete-role", "helper"}, {"grant", "user", "manage_roles"}, {"revoke", "user", "history"}} {
		require.ErrorContains(t, run(args...), "managed by the policy", args)
	}
	require.NoError(t, run("list-roles"))
	file := filepath.Join(dir, "policy.hujson")
	require.NoError(t, os.WriteFile(file, []byte(`{"groups": {}}`), 0o600))
	require.ErrorIs(t, run("policy", "import", file), policy.ErrNoRules)
}
