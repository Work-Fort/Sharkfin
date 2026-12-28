// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const issuerA, issuerB = "https://a.example", "https://b.example"

// DeactivateExternalIdentity checks who can be deactivated by issuer and
// subject, that it is all or nothing, and that concurrent changes never make it
// hit another account. open returns an empty store.
func DeactivateExternalIdentity(t *testing.T, open func(t *testing.T) domain.Store) {
	later := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	seeded := func(t *testing.T) domain.Store {
		s := open(t)
		_, err := s.UpsertIdentity("sub-first", "first", "", "user", "user") // becomes admin
		require.NoError(t, err)
		return s
	}
	who := func(issuer, prefix, subject string) domain.ExternalSignIn {
		return domain.ExternalSignIn{AuthID: prefix + subject, Issuer: issuer, Subject: subject}
	}
	signIn := func(t *testing.T, s domain.Store, w domain.ExternalSignIn, username string) *domain.Identity {
		t.Helper()
		ident, err := s.UpsertExternalIdentity(w.AuthID, username, "", "user", "user")
		require.NoError(t, err)
		w.IdentityID = ident.ID
		require.NoError(t, s.RecordExternalSignIn(w))
		return ident
	}
	login := func(t *testing.T, s domain.Store, id, hash string) {
		t.Helper()
		require.NoError(t, s.CreateSession(domain.Session{TokenHash: hash, IdentityID: id, ExpiresAt: later}))
		_, err := s.SavePushRegistration(domain.PushRegistration{
			IdentityID: id, ID: "phone-" + hash, Generation: 1, Transport: domain.PushTransportRelay, Target: "token", ExpiresAt: &later,
		}, time.Now())
		require.NoError(t, err)
	}
	requireActive := func(t *testing.T, s domain.Store, id string, hashes ...string) {
		t.Helper()
		got, err := s.GetIdentityByID(id)
		require.NoError(t, err)
		require.False(t, got.IsDeactivated(), got.Username)
		for _, h := range hashes {
			sess, err := s.GetSession(h)
			require.NoError(t, err)
			require.Nil(t, sess.RevokedAt)
		}
		regs, err := s.ListPushRegistrations(id, time.Now())
		require.NoError(t, err)
		require.Len(t, regs, len(hashes))
	}
	requireGone := func(t *testing.T, s domain.Store, id string, hashes ...string) {
		t.Helper()
		got, err := s.GetIdentityByID(id)
		require.NoError(t, err)
		require.True(t, got.IsDeactivated(), got.Username)
		for _, h := range hashes {
			sess, err := s.GetSession(h)
			require.NoError(t, err)
			require.NotNil(t, sess.RevokedAt)
		}
		regs, err := s.ListPushRegistrations(id, time.Now())
		require.NoError(t, err)
		require.Empty(t, regs)
	}

	t.Run("only the matching issuer, and again", func(t *testing.T) {
		s := seeded(t)
		a, b := who(issuerA, "a:", "sub-1"), who(issuerB, "b:", "sub-1")
		kevin, gus := signIn(t, s, a, "kevin"), signIn(t, s, b, "gus")
		signIn(t, s, a, "kev") // a rename, and a repeated record
		login(t, s, kevin.ID, "h1")
		login(t, s, gus.ID, "h2")

		got, err := s.DeactivateExternalIdentity(a, func(i domain.Identity) error {
			require.Equal(t, kevin.ID, i.ID)
			return nil
		})
		require.NoError(t, err)
		require.Equal(t, kevin.ID, got.ID)
		require.Equal(t, "kev", got.Username)
		require.True(t, got.IsDeactivated())
		requireGone(t, s, kevin.ID, "h1")
		requireActive(t, s, gus.ID, "h2")

		login(t, s, kevin.ID, "h3") // came in between
		again, err := s.DeactivateExternalIdentity(a, nil)
		require.NoError(t, err)
		require.True(t, got.DeactivatedAt.Equal(*again.DeactivatedAt), "it keeps its time")
		requireGone(t, s, kevin.ID, "h1", "h3")
		requireActive(t, s, gus.ID, "h2")
	})

	t.Run("subjects are opaque", func(t *testing.T) {
		s := seeded(t)
		ids := map[string]string{}
		for i, subject := range []string{"Sub", "sub", " sub", "sub ", "s:ub", "é", "e\u0301", "%", "_"} {
			ids[subject] = signIn(t, s, who(issuerA, "a:", subject), fmt.Sprintf("user-%d", i)).ID
		}
		for subject, id := range ids {
			requireActive(t, s, id)
			got, err := s.DeactivateExternalIdentity(who(issuerA, "a:", subject), nil)
			require.NoError(t, err)
			require.Equal(t, id, got.ID, "%q", subject)
		}
		_, err := s.DeactivateExternalIdentity(who(issuerA, "a:", "SUB"), nil)
		require.ErrorIs(t, err, domain.ErrExternalIdentityNotFound)
	})

	t.Run("protected accounts", func(t *testing.T) {
		refused := errors.New("refused")
		for name, tc := range map[string]struct {
			change func(s domain.Store) error
			check  func(domain.Identity) error
			want   error
		}{
			"agent":       {change: func(s domain.Store) error { return s.SetUserType("kevin", "agent") }, want: domain.ErrNotExternalUser},
			"service":     {change: func(s domain.Store) error { return s.SetUserType("kevin", "service") }, want: domain.ErrNotExternalUser},
			"admin":       {change: func(s domain.Store) error { return s.SetUserRole("kevin", "admin") }, want: domain.ErrNotExternalUser},
			"super admin": {change: func(s domain.Store) error { return s.SetUserRole("kevin", "super_admin") }, want: domain.ErrNotExternalUser},
			"custom role": {change: func(s domain.Store) error {
				return errors.Join(s.CreateRole("staff"), s.SetUserRole("kevin", "staff"))
			}, want: domain.ErrNotExternalUser},
			"internal": {change: func(s domain.Store) error {
				_, err := s.UpsertIdentity("a:sub-1", "kevin", "", "user", "user")
				return err
			}, want: domain.ErrNotExternalUser},
			"check": {check: func(domain.Identity) error { return refused }, want: refused},
		} {
			t.Run(name, func(t *testing.T) {
				s := seeded(t)
				a := who(issuerA, "a:", "sub-1")
				kevin := signIn(t, s, a, "kevin")
				login(t, s, kevin.ID, "h1")
				if tc.change != nil {
					require.NoError(t, tc.change(s))
				}
				_, err := s.DeactivateExternalIdentity(a, tc.check)
				require.ErrorIs(t, err, tc.want)
				requireActive(t, s, kevin.ID, "h1")
			})
		}
	})

	t.Run("bindings that prove nothing", func(t *testing.T) {
		for name, setup := range map[string]func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error){
			"unknown subject": func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error) {
				signIn(t, s, who(issuerA, "a:", "sub-2"), "kevin")
				return who(issuerA, "a:", "sub-1"), domain.ErrExternalIdentityNotFound
			},
			"never recorded": func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error) {
				_, err := s.UpsertExternalIdentity("a:sub-1", "kevin", "", "user", "user")
				require.NoError(t, err)
				return who(issuerA, "a:", "sub-1"), domain.ErrExternalIdentityAmbiguous
			},
			"prefix now used by another issuer": func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error) {
				signIn(t, s, who(issuerA, "a:", "sub-1"), "kevin")
				return who(issuerB, "a:", "sub-1"), domain.ErrExternalIdentityAmbiguous
			},
			"both issuers signed in with the prefix": func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error) {
				signIn(t, s, who(issuerA, "a:", "sub-1"), "kevin")
				signIn(t, s, who(issuerB, "a:", "sub-1"), "kevin")
				return who(issuerB, "a:", "sub-1"), domain.ErrExternalIdentityAmbiguous
			},
			"prefix and subject split elsewhere": func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error) {
				signIn(t, s, who(issuerA, "a:", "b:1"), "kevin")
				return who(issuerA, "a:b:", "1"), domain.ErrExternalIdentityAmbiguous
			},
			"the issuer's prefix changed": func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error) {
				signIn(t, s, who(issuerA, "old:", "sub-1"), "kevin")
				return who(issuerA, "a:", "sub-1"), domain.ErrExternalIdentityAmbiguous
			},
			"a second account since the prefix changed": func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error) {
				signIn(t, s, who(issuerA, "old:", "sub-1"), "kevin")
				signIn(t, s, who(issuerA, "a:", "sub-1"), "kevin2")
				return who(issuerA, "a:", "sub-1"), domain.ErrExternalIdentityAmbiguous
			},
			"rebound to the subject": func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error) {
				signIn(t, s, who(issuerA, "a:", "sub-2"), "kevin")
				_, err := s.RebindIdentity("kevin", "a:sub-1")
				require.NoError(t, err)
				return who(issuerA, "a:", "sub-1"), domain.ErrExternalIdentityAmbiguous
			},
			"rebound away, and the subject signed in anew": func(t *testing.T, s domain.Store) (domain.ExternalSignIn, error) {
				signIn(t, s, who(issuerA, "a:", "sub-1"), "kevin")
				_, err := s.RebindIdentity("kevin", "a:sub-2")
				require.NoError(t, err)
				signIn(t, s, who(issuerA, "a:", "sub-1"), "kevin2")
				return who(issuerA, "a:", "sub-1"), domain.ErrExternalIdentityAmbiguous
			},
		} {
			t.Run(name, func(t *testing.T) {
				s := seeded(t)
				w, want := setup(t, s)
				_, err := s.DeactivateExternalIdentity(w, nil)
				require.ErrorIs(t, err, want)
				all, err := s.ListIdentities()
				require.NoError(t, err)
				for _, i := range all {
					require.False(t, i.IsDeactivated(), i.Username)
				}
			})
		}
	})

	// Changes that arrive after the checks wait, so the checks still hold when
	// the account is deactivated.
	// n tells the accounts of one case apart.
	changes := map[string]func(s domain.Store, n string) error{
		"rename, name taken over": func(s domain.Store, n string) error {
			if _, err := s.UpsertExternalIdentity("a:sub"+n, "renamed"+n, "", "user", "user"); err != nil {
				return err
			}
			_, err := s.UpsertIdentity("sub-victim"+n, "kevin"+n, "", "user", "user")
			return err
		},
		"promotion": func(s domain.Store, n string) error { return s.SetUserRole("kevin"+n, "admin") },
		"reassignment": func(s domain.Store, n string) error {
			if _, err := s.RebindIdentity("kevin"+n, "a:other"+n); err != nil {
				return err
			}
			victim, err := s.UpsertExternalIdentity("a:sub"+n, "victim"+n, "", "user", "user")
			if err != nil {
				return err
			}
			return s.RecordExternalSignIn(domain.ExternalSignIn{IdentityID: victim.ID, AuthID: "a:sub" + n, Issuer: issuerA, Subject: "sub" + n})
		},
	}
	requireOnly := func(t *testing.T, s domain.Store, deactivated map[string]bool) {
		t.Helper()
		all, err := s.ListIdentities()
		require.NoError(t, err)
		for _, i := range all {
			require.Equal(t, deactivated[i.ID], i.IsDeactivated(), i.Username)
		}
	}
	for name, change := range changes {
		t.Run("during/"+name, func(t *testing.T) {
			s := seeded(t)
			a := who(issuerA, "a:", "sub")
			kevin := signIn(t, s, a, "kevin")
			changed := make(chan error, 1)
			got, err := s.DeactivateExternalIdentity(a, func(domain.Identity) error {
				go func() { changed <- change(s, "") }()
				select {
				case err := <-changed:
					return fmt.Errorf("the change did not wait: %w", err)
				case <-time.After(100 * time.Millisecond):
					return nil
				}
			})
			require.NoError(t, err)
			require.Equal(t, kevin.ID, got.ID)
			require.Equal(t, "kevin", got.Username)
			require.Equal(t, "user", got.Role)
			require.NoError(t, <-changed)
			requireOnly(t, s, map[string]bool{kevin.ID: true})
		})
		t.Run("race/"+name, func(t *testing.T) {
			s := seeded(t)
			deactivated := map[string]bool{}
			for i := range 30 {
				n := fmt.Sprint("-", i)
				a := who(issuerA, "a:", "sub"+n)
				kevin := signIn(t, s, a, "kevin"+n)
				var got *domain.Identity
				var err, changeErr error
				start := make(chan struct{})
				var wg sync.WaitGroup
				wg.Go(func() { <-start; got, err = s.DeactivateExternalIdentity(a, nil) })
				wg.Go(func() { <-start; changeErr = change(s, n) })
				close(start)
				wg.Wait()
				require.NoError(t, changeErr)
				if err == nil {
					require.Equal(t, kevin.ID, got.ID)
					require.Equal(t, "user", got.Role)
					deactivated[kevin.ID] = true
				} else {
					require.True(t, errors.Is(err, domain.ErrNotExternalUser) || errors.Is(err, domain.ErrExternalIdentityAmbiguous), err)
				}
				requireOnly(t, s, deactivated)
			}
		})
	}
}
