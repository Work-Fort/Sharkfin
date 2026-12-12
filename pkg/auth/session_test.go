// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func openAuthTestStore(t *testing.T) domain.Store {
	t.Helper()
	s, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSessionManagerLifecycle(t *testing.T) {
	store := openAuthTestStore(t)
	ident, err := store.UpsertIdentity("sub-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)

	mgr := NewSessionManager(store, 24*time.Hour)
	raw, exp, err := mgr.Create(ident.ID, "oidc", []string{"admin", "human"})
	require.NoError(t, err)
	require.True(t, len(raw) > len(SessionTokenPrefix))
	require.WithinDuration(t, time.Now().UTC().Add(24*time.Hour), exp, 5*time.Second)

	gotID, sess, err := mgr.Validate(raw)
	require.NoError(t, err)
	require.Equal(t, "sub-alice", gotID.ID)
	require.Equal(t, "alice", gotID.Username)
	require.Equal(t, []string{"admin", "human"}, gotID.Groups)
	require.Equal(t, "session", gotID.AuthMethod)
	require.Equal(t, ident.ID, sess.IdentityID)

	// Revocation blocks validation immediately
	require.NoError(t, mgr.Revoke(raw))
	_, _, err = mgr.Validate(raw)
	require.ErrorIs(t, err, ErrInvalidSession)

	// Expired session is rejected
	expiredMgr := NewSessionManager(store, 1*time.Millisecond)
	rawExp, _, err := expiredMgr.Create(ident.ID, "oidc", nil)
	require.NoError(t, err)
	time.Sleep(10 * time.Millisecond)
	_, _, err = expiredMgr.Validate(rawExp)
	require.ErrorIs(t, err, ErrInvalidSession)

	// Admin-issued key carries "sfk_" prefix, validates, and revokes cleanly.
	rawKey, _, err := mgr.CreateKey(ident.ID, "api_key", []string{"ops"})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(rawKey, KeyTokenPrefix))
	keyID, _, err := mgr.Validate(rawKey)
	require.NoError(t, err)
	require.Equal(t, "alice", keyID.Username)
	require.NoError(t, mgr.Revoke(rawKey))
	_, _, err = mgr.Validate(rawKey)
	require.ErrorIs(t, err, ErrInvalidSession)
}

func TestSessionManagerDynamicTTLOverride(t *testing.T) {
	store := openAuthTestStore(t)
	ident, err := store.UpsertIdentity("sub-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)

	mgr := NewSessionManager(store, 24*time.Hour)
	require.Equal(t, 24*time.Hour, mgr.TTL())

	// Valid DB override takes effect immediately for both TTL() and newly minted sessions.
	require.NoError(t, store.SetSetting(domain.SettingSessionTTL, "48h"))
	require.Equal(t, 48*time.Hour, mgr.TTL())
	_, exp, err := mgr.Create(ident.ID, "oidc", nil)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().UTC().Add(48*time.Hour), exp, 5*time.Second)

	// Too-short or malformed DB override is safely ignored in favor of startup fallback.
	require.NoError(t, store.SetSetting(domain.SettingSessionTTL, "10s"))
	require.Equal(t, 24*time.Hour, mgr.TTL())
	require.NoError(t, store.SetSetting(domain.SettingSessionTTL, "not-a-duration"))
	require.Equal(t, 24*time.Hour, mgr.TTL())

	// Empty value reverts cleanly to startup fallback.
	require.NoError(t, store.SetSetting(domain.SettingSessionTTL, ""))
	require.Equal(t, 24*time.Hour, mgr.TTL())
}
