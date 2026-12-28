// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// CriticalNotify checks the per-member critical flag. open returns an empty store.
func CriticalNotify(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	identity := func(name string) string {
		i, err := s.UpsertIdentity("sub-"+name, name, name, "user", "user")
		require.NoError(t, err)
		return i.ID
	}
	kaz, bob, eve := identity("kaz"), identity("bob"), identity("eve")
	ch, err := s.CreateChannel("ops", true, []string{kaz, bob}, "channel")
	require.NoError(t, err)
	require.NoError(t, s.SetChannelNotifyLevel(ch, kaz, domain.NotifyAll))
	require.NoError(t, s.SetChannelNotifyLevel(ch, bob, domain.NotifyAll))
	dmName, _, err := s.OpenDM(kaz, bob, "bob")
	require.NoError(t, err)
	dm, err := s.GetChannelByName(dmName)
	require.NoError(t, err)

	check := func(chID int64, who, level string, critical bool) {
		t.Helper()
		got, err := s.GetChannelNotify(chID, who)
		require.NoError(t, err)
		require.Equal(t, domain.ChannelNotify{Member: true, Level: level, Critical: critical}, got)
	}
	check(ch, kaz, domain.NotifyAll, false)
	check(dm.ID, kaz, domain.NotifyAll, false)

	require.NoError(t, s.SetChannelNotifyCritical(ch, kaz, true))
	require.NoError(t, s.SetChannelNotifyCritical(dm.ID, kaz, true))
	check(ch, kaz, domain.NotifyAll, true)
	check(ch, bob, domain.NotifyAll, false)
	check(dm.ID, kaz, domain.NotifyAll, true)
	check(dm.ID, bob, domain.NotifyAll, false)

	// The flag and the level don't change each other.
	require.NoError(t, s.SetTemporaryChannelNotifyLevel(ch, kaz, domain.NotifyAll, time.Now().Add(time.Hour)))
	check(ch, kaz, domain.NotifyAll, true)
	require.NoError(t, s.SetChannelNotifyLevel(ch, kaz, domain.NotifyNone))
	check(ch, kaz, domain.NotifyNone, true)
	require.NoError(t, s.SetChannelNotifyLevel(ch, kaz, domain.NotifyMentions))

	// It never joins a channel.
	require.ErrorIs(t, s.SetChannelNotifyCritical(ch, eve, true), domain.ErrNotChannelMember)
	got, err := s.GetChannelNotify(ch, eve)
	require.NoError(t, err)
	require.Equal(t, domain.ChannelNotify{}, got)

	listed := func(who string) (inUser, inAll, inWatches, inDMs bool) {
		t.Helper()
		user, err := s.ListChannelsForUser(who)
		require.NoError(t, err)
		all, err := s.ListAllChannelsWithMembership(who)
		require.NoError(t, err)
		for _, c := range user {
			inUser = inUser || (c.ID == ch && c.NotifyCritical)
		}
		for _, c := range all {
			inAll = inAll || (c.ID == ch && c.NotifyCritical)
		}
		watches, err := s.ListChannelWatches(who)
		require.NoError(t, err)
		for _, w := range watches {
			inWatches = inWatches || (w.ChannelID == ch && w.NotifyCritical)
		}
		dms, err := s.ListDMsForUser(who)
		require.NoError(t, err)
		for _, d := range dms {
			require.Equal(t, domain.NotifyAll, d.NotifyLevel)
			inDMs = inDMs || d.NotifyCritical
		}
		return
	}
	a, b, c, d := listed(kaz)
	require.Equal(t, []bool{true, true, true, true}, []bool{a, b, c, d})
	for _, who := range []string{bob, eve} {
		a, b, c, d = listed(who)
		require.Equal(t, []bool{false, false, false, false}, []bool{a, b, c, d})
	}

	// Backups get the standing level, not a temporary one.
	require.NoError(t, s.SetTemporaryChannelNotifyLevel(ch, kaz, domain.NotifyAll, time.Now().Add(time.Hour)))
	members, err := s.ListCriticalMembers(ch)
	require.NoError(t, err)
	require.Equal(t, []domain.CriticalMember{{Username: "kaz", Level: domain.NotifyMentions}}, members)

	require.NoError(t, s.SetChannelNotifyCritical(ch, kaz, false))
	check(ch, kaz, domain.NotifyAll, false)
	members, err = s.ListCriticalMembers(ch)
	require.NoError(t, err)
	require.Empty(t, members)
}
