// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestResolveMentions_AtAllExpansionAndDeduplication(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "agent", "agent")
	require.NoError(t, err)
	charlie, err := store.UpsertIdentity("uuid-charlie", "charlie", "Charlie", "user", "user")
	require.NoError(t, err)
	outsider, err := store.UpsertIdentity("uuid-outsider", "outsider", "Outsider", "user", "user")
	require.NoError(t, err)

	chID, err := store.CreateChannel("eng", true, []string{alice.ID, bob.ID, charlie.ID}, "channel")
	require.NoError(t, err)

	for _, body := range []string{
		"@all check deploy",
		"Heads up @ALL",
		"FYI **@all**!",
		"(@all) please review",
		"@bob and @all @ALL please look",
	} {
		ids, names := resolveMentions(store, chID, alice.ID, body)
		require.ElementsMatch(t, []string{bob.ID, charlie.ID}, ids, "body=%q", body)
		require.ElementsMatch(t, []string{"bob", "charlie"}, names, "body=%q", body)
		require.NotContains(t, ids, alice.ID)
		require.NotContains(t, ids, outsider.ID)
		require.NotContains(t, names, "all")
		require.Len(t, ids, 2, "must not duplicate ids for %q", body)
		require.Len(t, names, 2, "must not duplicate names for %q", body)
	}
}

func TestResolveMentions_IgnoresCodeAndNonBoundary(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)

	chID, err := store.CreateChannel("eng", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)

	for _, body := range []string{
		"Use `@all` carefully",
		"```\n@all\n@bob\n```",
		"contact foo@all.com or mail@bob.org",
		"```go\n// ping @bob and @all\n```\nAnd inline `@bob`.",
	} {
		ids, names := resolveMentions(store, chID, alice.ID, body)
		require.Empty(t, ids, "expected no mentions for %q", body)
		require.Empty(t, names, "expected no mention names for %q", body)
	}
}

func TestMentionGroupCreate_RejectsReservedAll(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	for _, slug := range []string{"all", "ALL", "All"} {
		resp := wsReq(t, aliceConn, "mention_group_create", map[string]any{"slug": slug}, "mg-"+slug)
		require.NotNil(t, resp.OK)
		require.False(t, *resp.OK, "ws should reject reserved slug %q", slug)
		rawD, err := json.Marshal(resp.D)
		require.NoError(t, err)
		require.Contains(t, string(rawD), "reserved mention name: all")
	}

	s := NewSharkfinMCP(env.store, env.hub, env.presence, "test")
	ctx := context.WithValue(t.Context(), usernameKey, "alice")
	for _, slug := range []string{"all", "ALL"} {
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]any{"slug": slug}
		res, err := s.handleMentionGroupCreate(ctx, req)
		require.NoError(t, err)
		require.True(t, res.IsError, "mcp should reject reserved slug %q", slug)
	}
}

func TestAtAllNotificationLiveAndReplay(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	muted, err := store.UpsertIdentity("uuid-muted", "muted", "Muted", "user", "user")
	require.NoError(t, err)
	outsider, err := store.UpsertIdentity("uuid-outsider", "outsider", "Outsider", "user", "user")
	require.NoError(t, err)

	chID, err := store.CreateChannel("eng", true, []string{alice.ID, bob.ID, muted.ID}, "channel")
	require.NoError(t, err)
	ch, err := store.GetChannelByID(chID)
	require.NoError(t, err)

	require.NoError(t, store.SetChannelNotifyLevel(chID, bob.ID, domain.NotifyMentions))
	require.NoError(t, store.SetChannelNotifyLevel(chID, muted.ID, domain.NotifyNone))

	// Offline @all sent before bob connects: replay ?since=0 should deliver active mention to bob,
	// nothing to muted, nothing to outsider, and nothing to sender alice.
	mentionIDs, mentionNames := resolveMentions(store, chID, alice.ID, "@all release check")
	msgID, _, err := store.SendMessage(chID, alice.ID, "@all release check", nil, mentionIDs, nil)
	require.NoError(t, err)

	// Check unread MentionCount increments for bob, NOT alice or outsider.
	bobCounts, err := store.GetUnreadCounts(bob.ID)
	require.NoError(t, err)
	require.Len(t, bobCounts, 1)
	require.Equal(t, 1, bobCounts[0].MentionCount)

	aliceCounts, err := store.GetUnreadCounts(alice.ID)
	require.NoError(t, err)
	for _, c := range aliceCounts {
		if c.Channel == "eng" {
			require.Equal(t, 0, c.MentionCount)
		}
	}
	outsiderCounts, err := store.GetUnreadCounts(outsider.ID)
	require.NoError(t, err)
	for _, c := range outsiderCounts {
		require.NotEqual(t, "eng", c.Channel)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := r.URL.Query().Get("user")
		id := bob.AuthID
		switch user {
		case "muted":
			id = muted.AuthID
		case "outsider":
			id = outsider.AuthID
		case "alice":
			id = alice.AuthID
		}
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: id, Username: user, Type: "user"})
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer srv.Close()

	dial := func(user, q string) *websocket.Conn {
		u := "ws" + strings.TrimPrefix(srv.URL, "http") + "?user=" + user + q
		conn, _, err := websocket.DefaultDialer.Dial(u, nil)
		require.NoError(t, err)
		return conn
	}

	bobConn := dial("bob", "&since=0")
	defer bobConn.Close()
	mutedConn := dial("muted", "&since=0")
	defer mutedConn.Close()
	outsiderConn := dial("outsider", "&since=0")
	defer outsiderConn.Close()
	aliceConn := dial("alice", "&since=0")
	defer aliceConn.Close()

	bobConn.SetReadDeadline(time.Now().Add(time.Second))
	replay := readNotif(t, bobConn)
	require.Equal(t, msgID, replay.ID)
	require.Equal(t, "Mention in #eng", replay.Title)
	require.Equal(t, "active", replay.Urgency)

	// Live @all from alice wakes bob, not muted/outsider/alice.
	liveMentionIDs, liveMentionNames := resolveMentions(store, chID, alice.ID, "live ping @all")
	require.Equal(t, mentionIDs, liveMentionIDs)
	require.Equal(t, mentionNames, liveMentionNames)
	liveID, _, err := store.SendMessage(chID, alice.ID, "live ping @all", nil, liveMentionIDs, nil)
	require.NoError(t, err)
	hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, domain.Message{
		ID: liveID, ChannelID: ch.ID, IdentityID: alice.ID, From: "alice", FromType: "user", Body: "live ping @all", CreatedAt: time.Now(),
	}, liveMentionNames, nil, store, liveMentionIDs)

	bobConn.SetReadDeadline(time.Now().Add(time.Second))
	live := readNotif(t, bobConn)
	require.Equal(t, liveID, live.ID)
	require.Equal(t, "Mention in #eng", live.Title)
	require.Equal(t, "active", live.Urgency)

	for name, c := range map[string]*websocket.Conn{"muted": mutedConn, "outsider": outsiderConn, "alice": aliceConn} {
		c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		var unexpected map[string]any
		err := c.ReadJSON(&unexpected)
		require.Error(t, err, "%s should not receive @all notification", name)
	}
}

func TestResolveMentions_IgnoresScopedPackages(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	voidable, err := store.UpsertIdentity("uuid-voidable", "voidable", "Voidable", "agent", "agent")
	require.NoError(t, err)
	workfort, err := store.UpsertIdentity("uuid-workfort", "workfort", "WorkFort", "agent", "agent")
	require.NoError(t, err)
	sharkfin, err := store.UpsertIdentity("uuid-sharkfin", "sharkfin", "Sharkfin", "agent", "agent")
	require.NoError(t, err)
	flow, err := store.UpsertIdentity("uuid-flow", "flow", "Flow", "agent", "agent")
	require.NoError(t, err)

	chID, err := store.CreateChannel("eng", true, []string{alice.ID, voidable.ID, workfort.ID, sharkfin.ID, flow.ID}, "channel")
	require.NoError(t, err)

	for _, body := range []string{
		"@voidable/ui",
		"use @workfort/auth now",
		"bump @voidable/ui@0.23.0",
		"bumped @voidable/ui.",
		"@all/pkg",
		"see @voidable.com",
		"@sharkfin/@flow",
	} {
		ids, names := resolveMentions(store, chID, alice.ID, body)
		require.Empty(t, ids, "expected no mentions for %q", body)
		require.Empty(t, names, "expected no mention names for %q", body)
	}

	ids, names := resolveMentions(store, chID, alice.ID, "update @voidable/ui, @voidable")
	require.Equal(t, []string{voidable.ID}, ids)
	require.Equal(t, []string{"voidable"}, names)
}

func TestResolveMentions_TrailingPunctuation(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	voidable, err := store.UpsertIdentity("uuid-voidable", "voidable", "Voidable", "agent", "agent")
	require.NoError(t, err)

	chID, err := store.CreateChannel("eng", true, []string{alice.ID, voidable.ID}, "channel")
	require.NoError(t, err)

	for _, body := range []string{
		"@voidable",
		"@voidable, please",
		"thanks @voidable.",
		"@voidable: look",
		"(@voidable)",
		"@voidable's change",
		"hmm @voidable...",
	} {
		ids, names := resolveMentions(store, chID, alice.ID, body)
		require.Equal(t, []string{voidable.ID}, ids, "body=%q", body)
		require.Equal(t, []string{"voidable"}, names, "body=%q", body)
	}
}
