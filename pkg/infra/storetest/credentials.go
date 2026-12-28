// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// CredentialStates checks what the store says about the logins of open
// connections. open returns an empty store.
func CredentialStates(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	now := time.Now().UTC().Truncate(time.Second)
	id := map[string]string{}
	for _, name := range []string{"alice", "bob"} {
		i, err := s.UpsertIdentity("sub-"+name, name, name, "user", "user")
		require.NoError(t, err)
		id[name] = i.ID
	}
	for hash, expires := range map[string]time.Time{"live": now.Add(time.Hour), "revoked": now.Add(time.Hour), "expired": now.Add(-time.Minute)} {
		require.NoError(t, s.CreateSession(domain.Session{TokenHash: hash, IdentityID: id["alice"], ExpiresAt: expires}))
	}
	key := domain.APIKey{ID: "k1", TokenHash: "key", IdentityID: id["alice"], ExpiresAt: domain.NoExpiry}
	require.NoError(t, s.CreateAPIKey(key))
	require.NoError(t, s.RevokeSession("revoked"))
	_, err := s.SetIdentityDeactivated("bob", true)
	require.NoError(t, err)

	refs := []domain.CredentialRef{
		{IdentityID: id["bob"]},
		{IdentityID: id["alice"]},
		{IdentityID: id["alice"], TokenHash: "live"},
		{IdentityID: id["alice"], TokenHash: "revoked"},
		{IdentityID: id["alice"], TokenHash: "expired"},
		{IdentityID: id["alice"], TokenHash: "key"},
		{IdentityID: id["alice"], TokenHash: "missing"},
		{IdentityID: "missing"},
		{IdentityID: id["alice"], TokenHash: "live"}, // two connections of one session
	}
	want := []string{
		"identity deactivated", "", "", "credential revoked", "credential expired", "", "credential revoked", "identity deactivated", "",
	}
	states, err := s.CredentialStates(t.Context(), refs)
	require.NoError(t, err)
	require.Len(t, states, len(refs))
	for i, st := range states {
		require.Equal(t, want[i], st.Refusal(refs[i], now), "ref %d", i)
	}
	require.WithinDuration(t, now.Add(time.Hour), states[2].ExpiresAt, time.Second)

	require.NoError(t, s.RevokeAPIKey("k1"))
	states, err = s.CredentialStates(t.Context(), refs[5:6])
	require.NoError(t, err)
	require.Equal(t, "credential revoked", states[0].Refusal(refs[5], now))

	states, err = s.CredentialStates(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, states)
}
