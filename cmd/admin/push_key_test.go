// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func TestAdminPushKey(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sharkfin.db")
	s, err := sqlite.Open(dbPath)
	require.NoError(t, err)
	alice, err := s.UpsertIdentity("a", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	before, err := s.PushSenderKey()
	require.NoError(t, err)
	expires := time.Now().Add(time.Hour)
	_, err = s.SavePushRegistration(domain.PushRegistration{
		IdentityID: alice.ID, ID: "reg", Generation: 1, Transport: domain.PushTransportRelay, Target: "token", ExpiresAt: &expires,
	}, time.Now())
	require.NoError(t, err)
	require.NoError(t, s.Close())

	out, _, err := runAdmin(t, "", "push-key", "show", "--db", dbPath)
	require.NoError(t, err)
	require.Equal(t, before.ID+"\n", out)

	out, _, err = runAdmin(t, "", "push-key", "rotate", "--db", dbPath)
	require.NoError(t, err)
	require.Contains(t, out, "removed 1 relay registrations")
	require.NotContains(t, out, before.ID)

	s, err = sqlite.Open(dbPath)
	require.NoError(t, err)
	defer s.Close()
	after, err := s.PushSenderKey()
	require.NoError(t, err)
	require.Contains(t, out, after.ID)
	require.NotContains(t, out, after.Seed.Reveal())
	left, err := s.ListPushRegistrations(alice.ID, time.Now())
	require.NoError(t, err)
	require.Empty(t, left)
}
