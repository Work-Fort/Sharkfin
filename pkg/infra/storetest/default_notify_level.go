// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// DefaultNotifyLevel checks the notify level that new channel memberships
// start with. open returns an empty store.
func DefaultNotifyLevel(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	identity := func(name string) string {
		i, err := s.UpsertIdentity("sub-"+name, name, name, "user", "user")
		require.NoError(t, err)
		return i.ID
	}
	choose := func(who, level string) {
		t.Helper()
		p, err := s.GetNotificationPreferences(who)
		require.NoError(t, err)
		p.DefaultChannelNotifyLevel = level
		require.NoError(t, s.SetNotificationPreferences(who, p))
	}
	requireLevel := func(chID int64, who, want string) {
		t.Helper()
		member, got, err := s.GetChannelNotifyLevel(chID, who)
		require.NoError(t, err)
		require.True(t, member)
		require.Equal(t, want, got)
	}

	unset, all, none := identity("unset"), identity("all"), identity("none")
	modesOnly, owner := identity("modes-only"), identity("owner")
	choose(all, domain.NotifyAll)
	choose(none, domain.NotifyNone)
	// Someone who only ever chose device modes has a row with the default level.
	prefs := domain.DefaultNotificationPreferences()
	require.Equal(t, domain.NotifyMentions, prefs.DefaultChannelNotifyLevel)
	prefs.DesktopMode = domain.NotifyModeNone
	require.NoError(t, s.SetNotificationPreferences(modesOnly, prefs))

	want := map[string]string{
		unset: domain.NotifyMentions, modesOnly: domain.NotifyMentions,
		all: domain.NotifyAll, none: domain.NotifyNone,
	}
	members := []string{unset, modesOnly, all, none}
	check := func(t *testing.T, chID int64) {
		t.Helper()
		for _, who := range members {
			requireLevel(chID, who, want[who])
		}
	}

	parent, err := s.CreateChannel("parent", true, members, "channel")
	require.NoError(t, err)

	t.Run("create channel", func(t *testing.T) { check(t, parent) })
	t.Run("create without a type", func(t *testing.T) {
		id, err := s.CreateChannel("untyped", true, members, "")
		require.NoError(t, err)
		check(t, id)
	})
	t.Run("join channel", func(t *testing.T) {
		id, err := s.CreateChannel("joined", true, nil, "channel")
		require.NoError(t, err)
		for _, who := range members {
			require.NoError(t, s.AddChannelMember(id, who))
		}
		check(t, id)
	})
	t.Run("create sub-channel", func(t *testing.T) {
		for _, creator := range members {
			id, err := s.CreateSubChannel(parent, "sub-of-"+creator, "", true, creator, members)
			require.NoError(t, err)
			check(t, id)
		}
	})
	t.Run("join sub-channel", func(t *testing.T) {
		id, err := s.CreateSubChannel(parent, "sub-joined", "", true, owner, nil)
		require.NoError(t, err)
		requireLevel(id, owner, domain.NotifyMentions)
		for _, who := range members {
			require.NoError(t, s.AddChannelMember(id, who))
		}
		check(t, id)
	})
	t.Run("provisioned channel", func(t *testing.T) {
		_, ch, err := s.ProvisionChannel(domain.NewProvisionedChannel{
			Key:         domain.ProvisionKey{CallerID: "svc", ActorIssuer: "https://id", ActorSubject: "sub-owner", TeamID: "t1", Operation: domain.OpChannelCreate, Key: "k"},
			RequestHash: "h", Name: "provisioned", Access: domain.ChannelAccess{Audience: domain.AudienceMembers},
			CreatorID: owner, MemberIDs: members,
			Response: func(*domain.Channel) (int, string, error) { return 201, "{}", nil },
		})
		require.NoError(t, err)
		requireLevel(ch.ID, owner, domain.NotifyMentions)
		check(t, ch.ID)
	})

	t.Run("direct messages notify of everything", func(t *testing.T) {
		id, err := s.CreateChannel("dm-made", false, members, "dm")
		require.NoError(t, err)
		for _, who := range members {
			requireLevel(id, who, domain.NotifyAll)
		}
		name, _, err := s.OpenDM(none, unset, "unset")
		require.NoError(t, err)
		dm, err := s.GetChannelByName(name)
		require.NoError(t, err)
		requireLevel(dm.ID, none, domain.NotifyAll)
		requireLevel(dm.ID, unset, domain.NotifyAll)
		require.NoError(t, s.AddChannelMember(dm.ID, owner))
		requireLevel(dm.ID, owner, domain.NotifyAll)
	})

	t.Run("a new default leaves memberships alone", func(t *testing.T) {
		require.NoError(t, s.SetChannelNotifyLevel(parent, all, domain.NotifyNone))
		choose(all, domain.NotifyMentions)
		choose(unset, domain.NotifyAll)
		requireLevel(parent, all, domain.NotifyNone)
		requireLevel(parent, unset, domain.NotifyMentions)
		id, err := s.CreateChannel("later", true, []string{all, unset}, "channel")
		require.NoError(t, err)
		requireLevel(id, all, domain.NotifyMentions)
		requireLevel(id, unset, domain.NotifyAll)
	})

	t.Run("invalid default is refused", func(t *testing.T) {
		before, err := s.GetNotificationPreferences(none)
		require.NoError(t, err)
		require.Equal(t, domain.NotifyNone, before.DefaultChannelNotifyLevel)
		for _, bad := range []string{"", "ALL", "starred_mentions"} {
			p := before
			p.DefaultChannelNotifyLevel = bad
			require.ErrorIs(t, s.SetNotificationPreferences(none, p), domain.ErrInvalidNotificationMode, bad)
		}
		after, err := s.GetNotificationPreferences(none)
		require.NoError(t, err)
		require.Equal(t, before, after)
	})
}
