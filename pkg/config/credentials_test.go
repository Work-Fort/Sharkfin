// SPDX-License-Identifier: Apache-2.0
package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestLoadCredentialsFile(t *testing.T) {
	emptyDir := t.TempDir()
	t.Chdir(emptyDir)
	xdgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_IDENTITY", "")

	// Missing default path is optional and returns empty without error.
	tok, resolved, err := LoadCredentialsFile("")
	require.NoError(t, err)
	require.Empty(t, tok)
	require.Empty(t, resolved)

	// Missing explicit path returns an error.
	_, _, err = LoadCredentialsFile(filepath.Join(xdgDir, "does-not-exist"))
	require.Error(t, err)

	// Default XDG legacy path ($XDG_CONFIG_HOME/sharkfin/credentials) is picked up automatically.
	defPath := DefaultCredentialsPath()
	require.Equal(t, filepath.Join(xdgDir, "sharkfin", "credentials"), defPath)
	require.NoError(t, os.MkdirAll(filepath.Dir(defPath), 0700))
	require.NoError(t, os.WriteFile(defPath, []byte("# comment\n\nsfk_default123\n"), 0600))

	tok, resolved, err = LoadCredentialsFile("")
	require.NoError(t, err)
	require.Equal(t, "sfk_default123", tok)
	require.Equal(t, defPath, resolved)

	// SHARKFIN_CREDENTIALS_FILE overrides default and strips optional token= prefix.
	envFile := filepath.Join(t.TempDir(), "agent.creds")
	require.NoError(t, os.WriteFile(envFile, []byte("token=sfk_env456\n"), 0600))
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", envFile)

	tok, resolved, err = LoadCredentialsFile("")
	require.NoError(t, err)
	require.Equal(t, "sfk_env456", tok)
	require.Equal(t, envFile, resolved)

	// Explicit path overrides env var.
	expFile := filepath.Join(t.TempDir(), "explicit.creds")
	require.NoError(t, os.WriteFile(expFile, []byte("SHARKFIN_TOKEN=sfk_exp789\n"), 0600))
	tok, resolved, err = LoadCredentialsFile(expFile)
	require.NoError(t, err)
	require.Equal(t, "sfk_exp789", tok)
	require.Equal(t, expFile, resolved)
}

func TestWorkspaceUpwardIdentityDiscoveryAndPrecedence(t *testing.T) {
	ws := t.TempDir()
	nested := filepath.Join(ws, "master", "pkg", "daemon")
	require.NoError(t, os.MkdirAll(nested, 0755))

	idDir := filepath.Join(ws, ".sharkfin", "identities")
	require.NoError(t, os.MkdirAll(idDir, 0700))

	xdgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_IDENTITY", "")

	// Write one XDG credential too, to prove upward .sharkfin/ takes priority.
	require.NoError(t, os.MkdirAll(filepath.Join(xdgDir, "sharkfin", "identities"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(xdgDir, "sharkfin", "identities", "agent-xdg"), []byte("sfk_xdg_secret\n"), 0600))

	// 1) Sole identity inside workspace .sharkfin/identities/ is selected automatically.
	claudePath := filepath.Join(idDir, "agent-infra-claude")
	require.NoError(t, os.WriteFile(claudePath, []byte("sfk_claude_secret\n"), 0600))

	tok, resolved, err := ResolveCredentials(CredentialsOptions{StartDir: nested})
	require.NoError(t, err)
	require.Equal(t, "sfk_claude_secret", tok)
	require.Equal(t, claudePath, resolved)

	// 2) Adding a second runtime identity without config/env/flag MUST refuse to guess and never leak keys.
	agyPath := filepath.Join(idDir, "agent-infra-antigravity")
	require.NoError(t, os.WriteFile(agyPath, []byte("sfk_agy_secret\n"), 0600))

	_, _, err = ResolveCredentials(CredentialsOptions{StartDir: nested})
	require.Error(t, err)
	require.Contains(t, err.Error(), "multiple identities found")
	require.Contains(t, err.Error(), "agent-infra-antigravity")
	require.Contains(t, err.Error(), "agent-infra-claude")
	require.NotContains(t, err.Error(), "sfk_")

	// 3) config.yaml 'identity:' selects the default runtime.
	cfgPath := filepath.Join(ws, ".sharkfin", "config.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("daemon: https://chat.example.com\nidentity: agent-infra-claude\n"), 0600))

	tok, resolved, err = ResolveCredentials(CredentialsOptions{StartDir: nested})
	require.NoError(t, err)
	require.Equal(t, "sfk_claude_secret", tok)
	require.Equal(t, claudePath, resolved)

	// 4) SHARKFIN_IDENTITY overrides config.yaml.
	t.Setenv("SHARKFIN_IDENTITY", "agent-infra-antigravity")
	tok, resolved, err = ResolveCredentials(CredentialsOptions{StartDir: nested})
	require.NoError(t, err)
	require.Equal(t, "sfk_agy_secret", tok)
	require.Equal(t, agyPath, resolved)

	// 5) Explicit --identity overrides SHARKFIN_IDENTITY and config.yaml.
	tok, resolved, err = ResolveCredentials(CredentialsOptions{StartDir: nested, Identity: "agent-infra-claude"})
	require.NoError(t, err)
	require.Equal(t, "sfk_claude_secret", tok)
	require.Equal(t, claudePath, resolved)

	// 6) Falls back to XDG identity if not in workspace.
	tok, resolved, err = ResolveCredentials(CredentialsOptions{StartDir: nested, Identity: "agent-xdg"})
	require.NoError(t, err)
	require.Equal(t, "sfk_xdg_secret", tok)
	require.Contains(t, resolved, xdgDir)

	// 7) Path traversal in identity is rejected.
	_, _, err = ResolveCredentials(CredentialsOptions{StartDir: nested, Identity: "../oops"})
	require.Error(t, err)
}

func TestLoadConfigMergesWorkspaceConfigYAML(t *testing.T) {
	ws := t.TempDir()
	worktree := filepath.Join(ws, "master")
	require.NoError(t, os.MkdirAll(worktree, 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(ws, ".sharkfin"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(ws, ".sharkfin", "config.yaml"),
		[]byte("daemon: https://chat.example.org\nidentity: agent-sharkfin-antigravity\n"), 0600))

	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("SHARKFIN_DAEMON", "")
	t.Setenv("SHARKFIN_IDENTITY", "")
	t.Chdir(worktree)

	viperReset := func() {
		viper.Reset()
		InitViper()
	}
	viper.Reset()
	InitViper()
	t.Cleanup(viperReset)

	require.NoError(t, LoadConfig())
	require.Equal(t, "https://chat.example.org", viper.GetString("daemon"))
	require.Equal(t, "agent-sharkfin-antigravity", viper.GetString("identity"))
}
