// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Push checks the domain.PushStore contract, and what signing out does to it.
// open returns an empty store.
func Push(t *testing.T, open func(t *testing.T) domain.Store) {
	now := time.Now().UTC().Truncate(time.Second)
	later := now.Add(time.Hour)
	setup := func(t *testing.T) (s domain.Store, alice, bob string) {
		s = open(t)
		for name, id := range map[string]*string{"alice": &alice, "bob": &bob} {
			i, err := s.UpsertIdentity("sub-"+name, name, name, "user", "user")
			require.NoError(t, err)
			*id = i.ID
		}
		return s, alice, bob
	}
	relay := func(who, id string, generation uint32, token string) domain.PushRegistration {
		return domain.PushRegistration{
			IdentityID: who, ID: id, Generation: generation, Transport: domain.PushTransportRelay,
			Target: domain.Secret(token), DeviceLabel: "Phone", ExpiresAt: &later, Groups: []string{"g1"},
		}
	}
	save := func(t *testing.T, s domain.Store, r domain.PushRegistration) *domain.PushRegistration {
		t.Helper()
		out, err := s.SavePushRegistration(r, now)
		require.NoError(t, err)
		return out
	}
	ids := func(t *testing.T, s domain.Store, who string) []string {
		t.Helper()
		list, err := s.ListPushRegistrations(who, now)
		require.NoError(t, err)
		out := []string{}
		for _, r := range list {
			out = append(out, r.ID)
		}
		return out
	}
	mayWake := func(t *testing.T, s domain.Store, who, id string, at time.Time) bool {
		t.Helper()
		_, err := s.GetPushTarget(who, id, at)
		if err != nil {
			require.ErrorIs(t, err, domain.ErrPushRegistrationNotFound)
		}
		return err == nil
	}

	t.Run("sender key", func(t *testing.T) {
		s, alice, _ := setup(t)
		key, err := s.PushSenderKey()
		require.NoError(t, err)
		again, err := s.PushSenderKey()
		require.NoError(t, err)
		require.Equal(t, key.ID, again.ID)
		require.Equal(t, key.Seed.Reveal(), again.Seed.Reveal())
		settings, err := s.ListSettings()
		require.NoError(t, err)
		require.NotContains(t, fmt.Sprint(settings), key.Seed.Reveal())
		require.NotContains(t, fmt.Sprint(settings), key.ID)

		save(t, s, relay(alice, "reg-1", 1, "token-1"))
		up := relay(alice, "up-1", 0, "https://up.example.com/x")
		up.Transport, up.ExpiresAt = domain.PushTransportUnifiedPush, nil
		save(t, s, up)
		fresh, removed, err := s.RotatePushSenderKey()
		require.NoError(t, err)
		require.NotEqual(t, key.ID, fresh.ID)
		require.EqualValues(t, 1, removed)
		again, err = s.PushSenderKey()
		require.NoError(t, err)
		require.Equal(t, fresh.ID, again.ID)
		require.Equal(t, []string{"up-1"}, ids(t, s, alice), "only relay grants are bound to the key")
	})

	t.Run("save, list and delete", func(t *testing.T) {
		s, alice, bob := setup(t)
		got := save(t, s, relay(alice, "reg-1", 1, "token-1"))
		require.Equal(t, "token-1", got.Target.Reveal())
		require.Equal(t, []string{"g1"}, got.Groups)
		require.Equal(t, "Phone", got.DeviceLabel)
		require.WithinDuration(t, later, *got.ExpiresAt, time.Second)
		require.WithinDuration(t, now, got.CreatedAt, time.Second)

		// The same ID of somebody else is another registration.
		save(t, s, relay(bob, "reg-1", 1, "token-bob"))
		require.NoError(t, s.DeletePushRegistration(bob, "reg-2"))
		require.NoError(t, s.DeletePushRegistration(bob, "reg-1"))
		require.Empty(t, ids(t, s, bob))
		require.Equal(t, []string{"reg-1"}, ids(t, s, alice))

		save(t, s, relay(alice, "reg-1", 3, "token-3"))
		_, err := s.SavePushRegistration(relay(alice, "reg-1", 2, "token-2"), now)
		require.ErrorIs(t, err, domain.ErrPushStaleGeneration)
		r, err := s.GetPushTarget(alice, "reg-1", now)
		require.NoError(t, err)
		require.Equal(t, "token-3", r.Target.Reveal())
	})

	t.Run("limit", func(t *testing.T) {
		s, alice, bob := setup(t)
		for i := range domain.MaxPushRegistrations {
			save(t, s, relay(alice, fmt.Sprintf("reg-%d", i), 1, "token"))
		}
		_, err := s.SavePushRegistration(relay(alice, "one-more", 1, "token"), now)
		require.ErrorIs(t, err, domain.ErrTooManyPushRegistrations)
		save(t, s, relay(alice, "reg-0", 1, "token"))
		save(t, s, relay(bob, "reg-0", 1, "token"))
		// Expired ones don't count.
		end := later.Add(time.Minute)
		r := relay(alice, "one-more", 1, "token")
		r.ExpiresAt = &end
		_, err = s.SavePushRegistration(r, later)
		require.NoError(t, err)
	})

	t.Run("a stale 410 doesn't delete a newer generation", func(t *testing.T) {
		s, alice, bob := setup(t)
		old := save(t, s, relay(alice, "reg-1", 1, "token-1"))
		save(t, s, relay(bob, "reg-1", 1, "token-bob"))
		save(t, s, relay(alice, "reg-1", 2, "token-2")) // while the wake was on its way
		removed, err := s.DeletePushGrant(*old)
		require.NoError(t, err)
		require.False(t, removed)
		current, err := s.GetPushTarget(alice, "reg-1", now)
		require.NoError(t, err)
		require.EqualValues(t, 2, current.Generation)
		removed, err = s.DeletePushGrant(*current)
		require.NoError(t, err)
		require.True(t, removed)
		require.Empty(t, ids(t, s, alice))
		require.Equal(t, []string{"reg-1"}, ids(t, s, bob))
	})

	t.Run("suspension", func(t *testing.T) {
		s, alice, _ := setup(t)
		one := save(t, s, relay(alice, "reg-1", 1, "token-1"))
		save(t, s, relay(alice, "reg-2", 1, "token-2"))
		require.NoError(t, s.SuspendPushGrant(*one, now))
		require.False(t, mayWake(t, s, alice, "reg-1", now))
		require.True(t, mayWake(t, s, alice, "reg-2", now), "another grant isn't affected")
		require.Equal(t, []string{"reg-1", "reg-2"}, ids(t, s, alice), "it is kept")

		save(t, s, relay(alice, "reg-1", 1, "token-1"))
		require.False(t, mayWake(t, s, alice, "reg-1", now), "the same token stays refused")
		save(t, s, relay(alice, "reg-1", 2, "token-new"))
		require.True(t, mayWake(t, s, alice, "reg-1", now))
		require.NoError(t, s.SuspendPushGrant(*one, now)) // a late result
		require.True(t, mayWake(t, s, alice, "reg-1", now))
	})

	t.Run("expiry", func(t *testing.T) {
		s, alice, _ := setup(t)
		save(t, s, relay(alice, "reg-1", 1, "token-1"))
		require.False(t, mayWake(t, s, alice, "reg-1", later))
		require.NoError(t, s.PruneExpiredPushRegistrations(later.Add(-time.Second)))
		require.Len(t, ids(t, s, alice), 1)
		require.NoError(t, s.PruneExpiredPushRegistrations(later))
		require.Empty(t, ids(t, s, alice))
	})

	t.Run("targets of a message", func(t *testing.T) {
		s, alice, bob := setup(t)
		carol, err := s.UpsertIdentity("sub-carol", "carol", "carol", "user", "user")
		require.NoError(t, err)
		ch, err := s.CreateChannel("design", true, []string{alice}, "channel")
		require.NoError(t, err)
		msg, _, err := s.SendMessage(ch, carol.ID, "hi @bob", nil, []string{bob}, nil)
		require.NoError(t, err)
		for _, who := range []string{alice, bob, carol.ID} {
			save(t, s, relay(who, "reg-"+who, 1, "token"))
		}
		targets, err := s.ListPushTargets(ch, msg, now)
		require.NoError(t, err)
		var got []string
		for _, r := range targets {
			got = append(got, r.IdentityID)
		}
		require.ElementsMatch(t, []string{alice, bob}, got, "the member and who is mentioned")
		targets, err = s.ListPushTargets(ch, msg, later)
		require.NoError(t, err)
		require.Empty(t, targets)
	})

	t.Run("signing out", func(t *testing.T) {
		s, alice, bob := setup(t)
		for _, h := range []string{"h1", "h2"} {
			require.NoError(t, s.CreateSession(domain.Session{TokenHash: h, IdentityID: alice, AuthMethod: "oidc", ExpiresAt: later}))
		}
		in := func(id, session string) {
			r := relay(alice, id, 1, "token-"+id)
			r.SessionHash = session
			save(t, s, r)
		}
		in("one", "h1")
		in("two", "h2")
		in("provider-token", "")
		save(t, s, relay(bob, "reg-1", 1, "token"))
		require.NoError(t, s.RevokeSession("h1"))
		require.ElementsMatch(t, []string{"two", "provider-token"}, ids(t, s, alice), "other devices stay signed in")
		// A registration that was still on its way when its session ended.
		in("late", "h1")
		require.False(t, mayWake(t, s, alice, "late", now))
		require.True(t, mayWake(t, s, alice, "two", now))

		require.NoError(t, s.RevokeSessionsForIdentity(alice))
		require.Empty(t, ids(t, s, alice))
		require.Equal(t, []string{"reg-1"}, ids(t, s, bob))

		_, err := s.SetIdentityDeactivated("bob", true)
		require.NoError(t, err)
		require.Empty(t, ids(t, s, bob))
		save(t, s, relay(bob, "reg-1", 1, "token"))
		require.False(t, mayWake(t, s, bob, "reg-1", now))
	})

	t.Run("notification head and range", func(t *testing.T) {
		s, alice, bob := setup(t)
		settled, latest, err := s.NotificationHead()
		require.NoError(t, err)
		require.Zero(t, settled)
		require.Zero(t, latest)
		ch, err := s.CreateChannel("design", true, []string{alice, bob}, "channel")
		require.NoError(t, err)
		require.NoError(t, s.SetChannelNotifyLevel(ch, alice, domain.NotifyAll))
		var sent []int64
		for range 4 {
			id, _, err := s.SendMessage(ch, bob, "x", nil, nil, nil)
			require.NoError(t, err)
			sent = append(sent, id)
		}
		_, latest, err = s.NotificationHead()
		require.NoError(t, err)
		require.Equal(t, sent[3], latest)
		got, err := s.GetMessagesBetween(alice, sent[0], sent[2], 10)
		require.NoError(t, err)
		require.Len(t, got, 2)
		require.Equal(t, sent[1], got[0].ID)
		require.Equal(t, sent[2], got[1].ID)
	})
}
