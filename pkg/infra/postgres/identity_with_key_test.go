// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestCreateIdentityWithKey(t *testing.T) {
	s := newTestStore(t)
	key := func(id string) domain.APIKey {
		return domain.APIKey{ID: id, TokenHash: "hash-" + id, Name: id, KeyPrefix: "sfk_", Scopes: []string{"agent-build"},
			CreatedAt: time.Now(), ExpiresAt: domain.NoExpiry}
	}
	ident, err := s.CreateIdentityWithKey("key:w", "w", "w", "agent", domain.RoleAgent, key("k1"))
	require.NoError(t, err)
	keys, err := s.ListAPIKeys("w")
	require.NoError(t, err)
	require.Len(t, keys, 1)
	require.Equal(t, ident.ID, keys[0].IdentityID)

	_, err = s.CreateIdentityWithKey("key:w2", "w", "w", "agent", domain.RoleAgent, key("k2"))
	require.ErrorIs(t, err, domain.ErrIdentityExists)
	keys, err = s.ListAPIKeys("w")
	require.NoError(t, err)
	require.Len(t, keys, 1)

	// A key that cannot be stored leaves no identity behind.
	_, err = s.CreateIdentityWithKey("key:v", "v", "v", "agent", domain.RoleAgent, key("k1"))
	require.Error(t, err)
	_, err = s.GetIdentityByUsername("v")
	require.Error(t, err)
}
