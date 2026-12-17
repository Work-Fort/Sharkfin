// SPDX-License-Identifier: Apache-2.0
package sendermeta

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func clearEnv(t *testing.T) {
	t.Setenv(EnvInline, "")
	t.Setenv(EnvFile, "")
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "meta.json")
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func TestResolvePrecedence(t *testing.T) {
	clearEnv(t)
	var stderr bytes.Buffer
	file := writeFile(t, `{"model":"from-file"}`)
	t.Setenv(EnvFile, file)

	m, err := Resolve("", &stderr)
	require.NoError(t, err)
	require.Equal(t, domain.IdentityMetadata{"model": "from-file"}, m)

	t.Setenv(EnvInline, `{"model":"from-env"}`)
	m, err = Resolve("", &stderr)
	require.NoError(t, err)
	require.Equal(t, domain.IdentityMetadata{"model": "from-env"}, m)

	m, err = Resolve(`{"model":"from-flag","harness":"h"}`, &stderr)
	require.NoError(t, err)
	require.Equal(t, domain.IdentityMetadata{"model": "from-flag", "harness": "h"}, m)
	require.Empty(t, stderr.String())
}

func TestResolveUnset(t *testing.T) {
	clearEnv(t)
	var stderr bytes.Buffer
	m, err := Resolve("", &stderr)
	require.NoError(t, err)
	require.Nil(t, m)
	require.Empty(t, stderr.String())
}

func TestResolveFlagStrict(t *testing.T) {
	clearEnv(t)
	for _, bad := range []string{`not json`, `[]`, `null`, `{"foo":"x"}`, `{"model":1}`, `{"model":null}`} {
		var stderr bytes.Buffer
		_, err := Resolve(bad, &stderr)
		require.Error(t, err, bad)
		require.Contains(t, err.Error(), "--sender-metadata", bad)
	}
}

func TestResolveEmptyObjectIsUnset(t *testing.T) {
	clearEnv(t)
	var stderr bytes.Buffer
	m, err := Resolve(`{}`, &stderr)
	require.NoError(t, err)
	require.Nil(t, m)

	t.Setenv(EnvInline, `{}`)
	m, err = Resolve("", &stderr)
	require.NoError(t, err)
	require.Nil(t, m)

	t.Setenv(EnvInline, "")
	t.Setenv(EnvFile, writeFile(t, `{}`))
	m, err = Resolve("", &stderr)
	require.NoError(t, err)
	require.Nil(t, m)
	require.Empty(t, stderr.String())
}

func TestResolveEnvFailOpen(t *testing.T) {
	clearEnv(t)
	var stderr bytes.Buffer
	t.Setenv(EnvInline, "   ")
	m, err := Resolve("", &stderr)
	require.NoError(t, err)
	require.Nil(t, m)
	require.Empty(t, stderr.String())

	for _, bad := range []string{`not json`, `{"foo":"x"}`, `{"model":null}`} {
		stderr.Reset()
		t.Setenv(EnvInline, bad)
		m, err := Resolve("", &stderr)
		require.NoError(t, err, bad)
		require.Nil(t, m, bad)
		require.Contains(t, stderr.String(), EnvInline, bad)
	}
}

func TestResolveFileFailOpen(t *testing.T) {
	clearEnv(t)
	var stderr bytes.Buffer

	// Missing and empty files are silently ignored.
	t.Setenv(EnvFile, filepath.Join(t.TempDir(), "missing.json"))
	m, err := Resolve("", &stderr)
	require.NoError(t, err)
	require.Nil(t, m)
	t.Setenv(EnvFile, writeFile(t, " \n"))
	m, err = Resolve("", &stderr)
	require.NoError(t, err)
	require.Nil(t, m)
	require.Empty(t, stderr.String())

	// Unreadable (a directory), malformed and invalid files warn.
	for _, path := range []string{t.TempDir(), writeFile(t, `{oops`), writeFile(t, `{"foo":"x"}`)} {
		stderr.Reset()
		t.Setenv(EnvFile, path)
		m, err := Resolve("", &stderr)
		require.NoError(t, err, path)
		require.Nil(t, m, path)
		require.Contains(t, stderr.String(), EnvFile, path)
	}
}

func TestResolveRereadsFile(t *testing.T) {
	clearEnv(t)
	var stderr bytes.Buffer
	path := writeFile(t, `{"model":"m1"}`)
	t.Setenv(EnvFile, path)
	m, err := Resolve("", &stderr)
	require.NoError(t, err)
	require.Equal(t, "m1", m["model"])
	require.NoError(t, os.WriteFile(path, []byte(`{"model":"m2"}`), 0o600))
	m, err = Resolve("", &stderr)
	require.NoError(t, err)
	require.Equal(t, "m2", m["model"])
}
