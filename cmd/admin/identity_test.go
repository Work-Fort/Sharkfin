// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func TestAdminIdentityCheckAndRebind(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sharkfin.db")
	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	for _, i := range []struct{ authID, name, identType string }{
		{"sub-ok", "person-ok", "user"},
		{"key:person-key", "person-key", "user"},
		{"mtls:person-cert", "person-cert", "user"},
		{"key:agent-key", "agent-key", "agent"},
		{"mtls:agent-cert", "agent-cert", "agent"},
		{"old-uuid", "agent-old", "agent"},
		{"key:before", "agent-renamed", "agent"},
		{"other-uuid", "service-old", "service"},
		{domain.AlertmanagerAuthID, domain.AlertmanagerUsername, "service"},
		{"key:" + domain.HandlesBotUsername, domain.HandlesBotUsername, "service"},
	} {
		_, err := s.UpsertIdentity(i.authID, i.name, i.name, i.identType, i.identType)
		require.NoError(t, err)
	}
	before, err := s.ListIdentities()
	require.NoError(t, err)
	require.NoError(t, s.Close())

	out, _, err := runAdmin(t, "", "identity", "check", "--db", dbPath)
	require.NoError(t, err)
	kinds := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
		f := strings.Fields(line)
		kinds[f[0]] = f[1] + " " + f[2]
	}
	require.Equal(t, map[string]string{
		"person-key":              "user key",
		"person-cert":             "user certificate",
		"agent-old":               "agent subject",
		"agent-renamed":           "agent key",
		"service-old":             "service subject",
		domain.HandlesBotUsername: "service key",
	}, kinds)

	s, err = sqlite.Open(dbPath)
	require.NoError(t, err)
	after, err := s.ListIdentities()
	require.NoError(t, err)
	require.Equal(t, before, after, "check changes nothing")
	require.NoError(t, s.Close())

	for name, authID := range map[string]string{
		"person-key": "sub-1", "person-cert": "sub-2",
		"agent-old": "mtls:agent-old", "agent-renamed": "key:agent-renamed", "service-old": "mtls:service-old",
		domain.HandlesBotUsername: domain.HandlesBotAuthID,
	} {
		out, _, err := runAdmin(t, "", "identity", "rebind", "--db", dbPath, name, authID)
		require.NoError(t, err)
		require.Contains(t, out, `to "`+authID+`"`)
	}
	out, _, err = runAdmin(t, "", "identity", "check", "--db", dbPath)
	require.NoError(t, err)
	require.Contains(t, out, "No identities need a rebind.")
}

func TestAdminKeyCreateRefusesPerson(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sharkfin.db")
	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	want, err := s.UpsertIdentity("sub-pat", "pat", "Pat", "user", "user")
	require.NoError(t, err)
	require.NoError(t, s.Close())

	_, _, err = runAdmin(t, "", "key", "create", "--db", dbPath, "--identity", "pat")
	require.ErrorIs(t, err, domain.ErrIdentityConflict)

	s, err = sqlite.Open(dbPath)
	require.NoError(t, err)
	defer s.Close()
	got, err := s.GetIdentityByUsername("pat")
	require.NoError(t, err)
	require.Equal(t, want, got)
}
