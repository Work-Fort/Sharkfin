// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func TestClassifyNotification_Mention(t *testing.T) {
	store, _, wh := notifTestSetup(t)

	alice, _ := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	bob, _ := store.UpsertIdentity("uuid-bob", "bob", "Bob", "agent", "agent")
	store.CreateChannel("testchan", true, []string{alice.ID, bob.ID}, "channel")

	msg := domain.MessageEvent{
		ChannelName: "testchan",
		ChannelType: "channel",
		From:        "bob",
		FromType:    "agent",
		Body:        "hey @alice check this out",
		MessageID:   42,
		SentAt:      time.Now(),
		Mentions:    []string{"alice"},
	}

	n := wh.classifyNotification(msg, "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, int64(42), n.ID)
	require.Equal(t, "testchan", n.Channel)
	require.Equal(t, "channel", n.ChannelType)
	require.Equal(t, "bob", n.From)
	require.Equal(t, "agent", n.FromType)
	require.Equal(t, "active", n.Urgency)
	require.Equal(t, "Mention in #testchan", n.Title)
	require.Equal(t, "hey @alice check this out", n.Body)
	require.Equal(t, "/chat", n.Route)
	require.NotEmpty(t, n.SentAt)
}

func TestClassifyNotification_DM(t *testing.T) {
	store, _, wh := notifTestSetup(t)

	alice, _ := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	bob, _ := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	store.CreateChannel("dm-alice-bob", false, []string{alice.ID, bob.ID}, "dm")

	msg := domain.MessageEvent{
		ChannelName: "dm-alice-bob",
		ChannelType: "dm",
		From:        "bob",
		FromType:    "user",
		Body:        "private message",
		MessageID:   7,
		SentAt:      time.Now(),
	}

	n := wh.classifyNotification(msg, "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, "active", n.Urgency)
	require.Equal(t, "DM from bob", n.Title)
	require.Equal(t, "dm", n.ChannelType)
	require.Equal(t, "user", n.FromType)
}

func TestClassifyNotification_RegularMessageIncludesBody(t *testing.T) {
	store, _, wh := notifTestSetup(t)

	alice, _ := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	bob, _ := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	store.CreateChannel("testchan", true, []string{alice.ID, bob.ID}, "channel")

	msg := domain.MessageEvent{
		ChannelName: "testchan",
		ChannelType: "channel",
		From:        "bob",
		FromType:    "user",
		Body:        "hello everyone",
		MessageID:   1,
		SentAt:      time.Now(),
	}

	n := wh.classifyNotification(msg, "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, "passive", n.Urgency)
	require.Equal(t, "New message in #testchan", n.Title)
	require.Equal(t, "hello everyone", n.Body)
}

func TestClassifyNotification_NotMember(t *testing.T) {
	store, _, wh := notifTestSetup(t)

	alice, _ := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	bob, _ := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	store.CreateChannel("secret", false, []string{bob.ID}, "channel")

	msg := domain.MessageEvent{
		ChannelName: "secret",
		ChannelType: "channel",
		From:        "bob",
		Body:        "secret stuff",
		MessageID:   1,
		SentAt:      time.Now(),
	}

	n := wh.classifyNotification(msg, "alice", alice.ID)
	require.Nil(t, n)
}

func TestTruncate(t *testing.T) {
	short := "hello"
	if got := truncate(short, 200); got != short {
		t.Fatalf("expected %q, got %q", short, got)
	}

	long := strings.Repeat("x", 250)
	if got := truncate(long, 200); len([]rune(got)) != 200 {
		t.Fatalf("expected 200 runes, got %d", len([]rune(got)))
	}
}

func TestNotificationSubscribeReplayAndJSONPing(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	agent, err := store.UpsertIdentity("uuid-agent", "agent-example", "Agent", "agent", "agent")
	require.NoError(t, err)

	chID, err := store.CreateChannel("alerts", true, []string{alice.ID, agent.ID}, "channel")
	require.NoError(t, err)

	m1, err := store.SendMessage(chID, agent.ID, "first", nil, nil, nil)
	require.NoError(t, err)
	m2, err := store.SendMessage(chID, agent.ID, "second @alice", nil, []string{alice.ID}, nil)
	require.NoError(t, err)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{
			ID:          "uuid-alice",
			Username:    "alice",
			DisplayName: "Alice",
			Type:        "user",
		})
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer srv.Close()

	wsAddr := "ws" + strings.TrimPrefix(srv.URL, "http") + "?since=" + jsonNumber(m1) + "&ping_interval=30s&pong_timeout=90s"
	conn, _, err := websocket.DefaultDialer.Dial(wsAddr, nil)
	require.NoError(t, err)
	defer conn.Close()

	// Should receive replayed m2
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, raw, err := conn.ReadMessage()
	require.NoError(t, err)
	var replayed notificationPayload
	require.NoError(t, json.Unmarshal(raw, &replayed))
	require.Equal(t, m2, replayed.ID)
	require.Equal(t, "active", replayed.Urgency)
	require.Equal(t, "agent", replayed.FromType)
	require.Equal(t, "alerts", replayed.Channel)

	// Send app-level JSON ping -> expect pong
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping"}`)))
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, pongRaw, err := conn.ReadMessage()
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"pong"}`, string(pongRaw))

	// Live message after replay also arrives
	m3, err := store.SendMessage(chID, agent.ID, "live message", nil, nil, nil)
	require.NoError(t, err)
	hub.BroadcastMessage(chID, "alerts", "channel", domain.Message{
		ID:         m3,
		ChannelID:  chID,
		IdentityID: agent.ID,
		From:       "agent-example",
		FromType:   "agent",
		Body:       "live message",
		CreatedAt:  time.Now(),
	}, nil, nil, store)

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, liveRaw, err := conn.ReadMessage()
	require.NoError(t, err)
	var live notificationPayload
	require.NoError(t, json.Unmarshal(liveRaw, &live))
	require.Equal(t, m3, live.ID)
	require.Equal(t, "passive", live.Urgency)
	require.Equal(t, "live message", live.Body)
	require.Equal(t, "agent", live.FromType)
}

func jsonNumber(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func notifTestSetup(t *testing.T) (domain.Store, *Hub, *WSHandler) {
	t.Helper()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	bus := domain.NewEventBus()
	hub := NewHub(bus)
	presence := NewPresenceHandler(20 * time.Second)
	wh := NewWSHandler(store, hub, presence, 20*time.Second, "test")

	return store, hub, wh
}
