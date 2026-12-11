// SPDX-License-Identifier: Apache-2.0
package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadCredentialsFile(t *testing.T) {
	xdgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")

	// Missing default path is optional and returns empty without error.
	tok, resolved, err := LoadCredentialsFile("")
	require.NoError(t, err)
	require.Empty(t, tok)
	require.Empty(t, resolved)

	// Missing explicit path returns an error.
	_, _, err = LoadCredentialsFile(filepath.Join(xdgDir, "does-not-exist"))
	require.Error(t, err)

	// Default XDG path ($XDG_CONFIG_HOME/sharkfin/credentials) is picked up automatically.
	defPath := DefaultCredentialsPath()
	require.Equal(t, filepath.Join(xdgDir, "sharkfin", "credentials"), defPath)
	require.NoError(t, os.MkdirAll(filepath.Dir(defPath), 0700))
	require.NoError(t, os.WriteFile(defPath, []byte("# comment\n\nsf_sess_default123\n"), 0600))

	tok, resolved, err = LoadCredentialsFile("")
	require.NoError(t, err)
	require.Equal(t, "sf_sess_default123", tok)
	require.Equal(t, defPath, resolved)

	// SHARKFIN_CREDENTIALS_FILE overrides default and strips optional token= prefix.
	envFile := filepath.Join(t.TempDir(), "agent.creds")
	require.NoError(t, os.WriteFile(envFile, []byte("token=sf_sess_env456\n"), 0600))
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", envFile)

	tok, resolved, err = LoadCredentialsFile("")
	require.NoError(t, err)
	require.Equal(t, "sf_sess_env456", tok)
	require.Equal(t, envFile, resolved)

	// Explicit path overrides env var.
	expFile := filepath.Join(t.TempDir(), "explicit.creds")
	require.NoError(t, os.WriteFile(expFile, []byte("SHARKFIN_TOKEN=sf_sess_exp789\n"), 0600))
	tok, resolved, err = LoadCredentialsFile(expFile)
	require.NoError(t, err)
	require.Equal(t, "sf_sess_exp789", tok)
	require.Equal(t, expFile, resolved)
}
