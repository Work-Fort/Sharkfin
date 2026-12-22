// SPDX-License-Identifier: Apache-2.0

// Package storetest holds store tests shared by the SQLite and Postgres
// backends.
package storetest

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// IdentitySignIn checks which sign-ins may use an existing identity. open
// returns an empty store.
func IdentitySignIn(t *testing.T, open func(t *testing.T) domain.Store) {
	// seed makes sure the identity under test is not the first one, which
	// becomes admin.
	seed := func(t *testing.T) domain.Store {
		s := open(t)
		_, err := s.UpsertIdentity("sub-first", "first", "First", "user", "user")
		require.NoError(t, err)
		return s
	}

	refused := []struct {
		name                         string
		holderAuth, holder, holdType string
		authID, username, loginType  string
	}{
		{"new subject, agent by key", "key:bot", "bot", "agent", "sub-new", "bot", "user"},
		{"new subject, agent by certificate", "mtls:bot", "bot", "agent", "sub-new", "bot", "agent"},
		{"new subject, service", "service:hook", "hook", "service", "sub-new", "hook", "user"},
		{"new subject, person", "sub-old", "pat", "user", "sub-new", "pat", "user"},
		{"certificate, person", "sub-old", "pat", "user", "mtls:pat", "pat", "agent"},
		{"key, person", "sub-old", "pat", "user", "key:pat", "pat", "agent"},
		{"certificate, person on a key", "key:pat", "pat", "user", "mtls:pat", "pat", "agent"},
		{"certificate, agent with an old subject", "old-uuid", "bot", "agent", "mtls:bot", "bot", "agent"},
		{"certificate for another name", "key:bot", "bot", "agent", "mtls:other", "bot", "agent"},
		{"identity bound to another name's key", "key:other", "bot", "agent", "mtls:bot", "bot", "agent"},
	}
	for _, tc := range refused {
		t.Run("refused/"+tc.name, func(t *testing.T) {
			s := seed(t)
			before, err := s.UpsertIdentity(tc.holderAuth, tc.holder, "Holder", tc.holdType, "agent")
			require.NoError(t, err)

			got, err := s.UpsertIdentity(tc.authID, tc.username, "Intruder", tc.loginType, "admin")
			require.ErrorIs(t, err, domain.ErrIdentityConflict)
			require.Nil(t, got)

			after, err := s.GetIdentityByUsername(tc.holder)
			require.NoError(t, err)
			require.Equal(t, before, after)
			all, err := s.ListIdentities()
			require.NoError(t, err)
			require.Len(t, all, 2)
		})
	}

	t.Run("rename to a taken username is refused", func(t *testing.T) {
		s := seed(t)
		bot, err := s.UpsertIdentity("key:bot", "bot", "Bot", "agent", "agent")
		require.NoError(t, err)
		pat, err := s.UpsertIdentity("sub-pat", "pat", "Pat", "user", "user")
		require.NoError(t, err)

		_, err = s.UpsertIdentity("sub-pat", "bot", "Pat", "user", "user")
		require.ErrorIs(t, err, domain.ErrIdentityConflict)

		for _, want := range []*domain.Identity{bot, pat} {
			got, err := s.GetIdentityByID(want.ID)
			require.NoError(t, err)
			require.Equal(t, want, got)
		}

		// A free name is still fine.
		renamed, err := s.UpsertIdentity("sub-pat", "patricia", "Pat", "user", "user")
		require.NoError(t, err)
		require.Equal(t, pat.ID, renamed.ID)
	})

	t.Run("key and certificate share one identity", func(t *testing.T) {
		s := seed(t)
		for _, identType := range []string{"agent", "service"} {
			name := "one-" + identType
			first, err := s.UpsertIdentity("key:"+name, name, "One", identType, identType)
			require.NoError(t, err)
			for _, authID := range []string{"mtls:" + name, "key:" + name, "mtls:" + name} {
				got, err := s.UpsertIdentity(authID, name, "One", identType, identType)
				require.NoError(t, err)
				require.Equal(t, first.ID, got.ID)
				require.Equal(t, first.Role, got.Role)
				require.Equal(t, authID, got.AuthID)
			}
		}
	})

	t.Run("simultaneous first sign-ins share one identity", func(t *testing.T) {
		s := seed(t)
		const workers = 16
		ids := make([]string, workers)
		errs := make([]error, workers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range workers {
			wg.Go(func() {
				authID := "key:twin"
				if i%2 == 0 {
					authID = "mtls:twin"
				}
				<-start
				for range 5 {
					ident, err := s.UpsertIdentity(authID, "twin", "Twin", "agent", "agent")
					if err != nil {
						errs[i] = err
						return
					}
					ids[i] = ident.ID
				}
			})
		}
		close(start)
		wg.Wait()
		for i := range workers {
			require.NoError(t, errs[i])
			require.Equal(t, ids[0], ids[i])
		}
	})

	t.Run("rebind", func(t *testing.T) {
		s := seed(t)
		bot, err := s.UpsertIdentity("old-uuid", "bot", "Bot", "agent", "agent")
		require.NoError(t, err)

		_, err = s.RebindIdentity("nobody", "mtls:nobody")
		require.ErrorContains(t, err, "identity not found")
		_, err = s.RebindIdentity("bot", "sub-first")
		require.ErrorContains(t, err, "already belongs to")

		old, err := s.RebindIdentity("bot", "mtls:bot")
		require.NoError(t, err)
		require.Equal(t, "old-uuid", old)
		got, err := s.UpsertIdentity("mtls:bot", "bot", "Bot", "agent", "agent")
		require.NoError(t, err)
		require.Equal(t, bot.ID, got.ID)
		require.Equal(t, bot.Role, got.Role)
	})
}
