// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// hubClient registers a /ws client for ident that only buffers its frames.
func hubClient(t *testing.T, hub *Hub, ident *domain.Identity) *WSClient {
	t.Helper()
	c := &WSClient{username: ident.Username, identityID: ident.ID, send: make(chan []byte, 64), hub: hub}
	hub.Register(c)
	t.Cleanup(func() { hub.Unregister(c) })
	return c
}

// messageNotifies drains c and returns notify by message id. BroadcastMessage
// queues frames before it returns, so nothing is still on its way.
func messageNotifies(t *testing.T, c *WSClient) map[int64]string {
	t.Helper()
	out := map[int64]string{}
	for {
		select {
		case raw := <-c.send:
			var env struct {
				Type string `json:"type"`
				D    struct {
					ID     int64   `json:"id"`
					Notify *string `json:"notify"`
				} `json:"d"`
			}
			require.NoError(t, json.Unmarshal(raw, &env))
			if env.Type != "message.new" {
				continue
			}
			require.NotNil(t, env.D.Notify, "message.new without notify: %s", raw)
			out[env.D.ID] = *env.D.Notify
		default:
			return out
		}
	}
}

// TestMessageNewNotify_MatchesSubscribe checks message.new's notify for every
// desktop mode and kind of message, against both the expected value and what
// /notifications/subscribe delivers for the same message.
func TestMessageNewNotify_MatchesSubscribe(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	srv := notifServer(t, wh, nil)
	muted, err := store.CreateChannel("muted", true, []string{f.alice.ID, f.bob.ID}, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelNotifyLevel(muted, f.alice.ID, domain.NotifyNone))
	quiet, err := store.CreateChannel("mentions-only", true, []string{f.alice.ID, f.bob.ID}, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelNotifyLevel(quiet, f.alice.ID, domain.NotifyMentions))
	open, err := store.CreateChannel("not-joined", true, []string{f.bob.ID}, "channel")
	require.NoError(t, err)

	const active, passive, none = "active", "passive", "none"
	modes := []string{domain.NotifyModeAll, domain.NotifyModeStarredMentions, domain.NotifyModeMentions, domain.NotifyModeNone}
	toAlice := []string{f.alice.ID}
	cases := []struct {
		name       string
		channel    int64
		from       *domain.Identity
		mentions   []string
		mentionIDs []string
		meta       *string
		want       [4]string // by modes
	}{
		{name: "regular", channel: f.unstarred, want: [4]string{passive, none, none, none}},
		{name: "starred", channel: f.starred, want: [4]string{passive, passive, none, none}},
		{name: "dm", channel: f.dmID, want: [4]string{active, active, active, none}},
		{name: "mention", channel: f.unstarred, mentions: []string{"alice"}, mentionIDs: toAlice, want: [4]string{active, active, active, none}},
		// A group or handle mention names the group; only the ids name alice.
		{name: "team mention", channel: f.unstarred, mentions: []string{"workfort-team"}, mentionIDs: toAlice, want: [4]string{active, active, active, none}},
		{name: "alert", channel: f.unstarred, meta: &alertMetaJSON, want: [4]string{active, active, active, none}},
		{name: "muted", channel: muted, want: [4]string{none, none, none, none}},
		{name: "muted mention", channel: muted, mentions: []string{"alice"}, mentionIDs: toAlice, want: [4]string{none, none, none, none}},
		{name: "muted starred", channel: f.mutedStarred, want: [4]string{none, none, none, none}},
		{name: "mentions-level regular", channel: quiet, want: [4]string{none, none, none, none}},
		{name: "mentions-level mention", channel: quiet, mentions: []string{"alice"}, mentionIDs: toAlice, want: [4]string{active, active, active, none}},
		{name: "mention in a channel not joined", channel: open, mentions: []string{"alice"}, mentionIDs: toAlice, want: [4]string{active, active, active, none}},
		{name: "own message", channel: f.unstarred, from: f.alice, want: [4]string{none, none, none, none}},
	}

	for i, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			require.NoError(t, store.SetNotificationPreferences(f.alice.ID, domain.NotificationPreferences{
				// The other surface must not matter.
				DesktopMode: mode, MobileMode: domain.NotifyModeAll, DefaultChannelNotifyLevel: domain.NotifyMentions,
			}))
			client := hubClient(t, hub, f.alice)
			stream := dialNotif(t, srv, "?surface=desktop")
			defer stream.Close()

			ids := make([]int64, len(cases))
			for j, c := range cases {
				from := c.from
				if from == nil {
					from = f.bob
				}
				id, seq, err := store.SendMessage(c.channel, from.ID, c.name, nil, c.mentionIDs, c.meta)
				require.NoError(t, err)
				ch, err := store.GetChannelByID(c.channel)
				require.NoError(t, err)
				hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, domain.Message{
					ID: id, Seq: seq, ChannelID: ch.ID, IdentityID: from.ID, From: from.Username, FromType: "user",
					Body: c.name, CreatedAt: time.Now(), Metadata: c.meta,
				}, c.mentions, nil, store, c.mentionIDs)
				ids[j] = id
			}

			got := messageNotifies(t, client)
			streamed := notifURgencies(readNotifs(t, stream))
			for j, c := range cases {
				notify, ok := got[ids[j]]
				require.True(t, ok, "%s: no message.new", c.name)
				require.Equal(t, c.want[i], notify, c.name)
				fromStream, ok := streamed[ids[j]]
				if !ok {
					fromStream = none
				}
				require.Equal(t, fromStream, notify, "%s: message.new and the stream disagree", c.name)
			}
		})
	}
}

// Two recipients of one message each get their own notify, on every
// connection they have open.
func TestMessageNewNotify_PerRecipient(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	carol, err := store.UpsertIdentity("uuid-carol", "carol", "Carol", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.AddChannelMember(f.unstarred, carol.ID))
	watchAll(t, store, f.unstarred, carol.ID)
	require.NoError(t, store.SetNotificationPreferences(f.alice.ID, domain.NotificationPreferences{DesktopMode: "starred_mentions", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"}))

	alice, alice2, bob, carolConn := hubClient(t, hub, f.alice), hubClient(t, hub, f.alice), hubClient(t, hub, f.bob), hubClient(t, hub, carol)

	regular := f.send(t, f.unstarred, "chatter", false, nil)
	mention := f.send(t, f.unstarred, "hey @alice", true, nil)
	want := map[int64]string{regular: "none", mention: "active"}
	require.Equal(t, want, messageNotifies(t, alice))
	require.Equal(t, want, messageNotifies(t, alice2))
	require.Equal(t, map[int64]string{regular: "passive", mention: "passive"}, messageNotifies(t, carolConn))
	require.Equal(t, map[int64]string{regular: "none", mention: "none"}, messageNotifies(t, bob))

	// A mode change or a star applies to the next message, without reconnecting.
	require.NoError(t, store.SetChannelStarred(f.unstarred, f.alice.ID, true))
	starred := f.send(t, f.unstarred, "now starred", false, nil)
	require.Equal(t, map[int64]string{starred: "passive"}, messageNotifies(t, alice))
	require.NoError(t, store.SetNotificationPreferences(f.alice.ID, domain.NotificationPreferences{DesktopMode: "none", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"}))
	paused := f.send(t, f.unstarred, "hey @alice", true, nil)
	require.Equal(t, map[int64]string{paused: "none"}, messageNotifies(t, alice))
}
