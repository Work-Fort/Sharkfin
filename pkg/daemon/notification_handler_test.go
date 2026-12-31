// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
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
	require.Equal(t, "urgent", n.Sound)
	require.Equal(t, "Mention in #testchan", n.Title)
	require.Equal(t, "hey @alice check this out", n.Body)
	ch, err := store.GetChannelByName("testchan")
	require.NoError(t, err)
	require.NotEmpty(t, ch.UUID)
	require.Equal(t, ch.UUID, n.ChannelUUID)
	require.Equal(t, "/chat?channel="+ch.UUID+"&message_id=42", n.Route)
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
	require.Equal(t, "urgent", n.Sound)
	require.Equal(t, "DM from bob", n.Title)
	require.Equal(t, "dm", n.ChannelType)
	require.Equal(t, "user", n.FromType)
}

func TestClassifyNotification_RegularMessageIncludesBody(t *testing.T) {
	store, _, wh := notifTestSetup(t)

	alice, _ := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	bob, _ := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	chID, err := store.CreateChannel("testchan", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, chID, alice.ID)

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
	require.Equal(t, "default", n.Sound)
	require.Equal(t, "New message in #testchan", n.Title)
	require.Equal(t, "hello everyone", n.Body)
}

func TestClassifyNotification_AttachmentOnlyPreview(t *testing.T) {
	store, _, wh := notifTestSetup(t)

	alice, _ := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	bob, _ := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	chID, err := store.CreateChannel("testchan", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, chID, alice.ID)

	msg := domain.MessageEvent{
		ChannelName: "testchan",
		ChannelType: "channel",
		From:        "bob",
		FromType:    "user",
		Body:        "",
		MessageID:   3,
		SentAt:      time.Now(),
		Attachments: []domain.Attachment{{ID: "att_x", Filename: "shot.png"}},
	}

	for _, full := range []bool{false, true} {
		n := wh.classifyNotification(msg, "alice", alice.ID, full)
		require.NotNil(t, n)
		require.NotEmpty(t, n.Body, "fullBody=%v", full)
		require.Contains(t, n.Body, "shot.png", "fullBody=%v", full)
	}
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
	watchAll(t, store, chID, alice.ID)

	m1, _, err := store.SendMessage(chID, agent.ID, "first", nil, nil, nil)
	require.NoError(t, err)
	m2, _, err := store.SendMessage(chID, agent.ID, "second @alice", nil, []string{alice.ID}, nil)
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
	replayed := decodeNotifFrame(t, raw)
	require.Equal(t, m2, replayed.ID)
	require.Equal(t, "active", replayed.Urgency)
	require.Equal(t, "urgent", replayed.Sound)
	require.Equal(t, "agent", replayed.FromType)
	require.Equal(t, "alerts", replayed.Channel)

	// Send app-level JSON ping -> expect pong
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping"}`)))
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, pongRaw, err := conn.ReadMessage()
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"pong"}`, string(pongRaw))

	// Live message after replay also arrives
	m3, _, err := store.SendMessage(chID, agent.ID, "live message", nil, nil, nil)
	require.NoError(t, err)
	hub.BroadcastMessage(chID, "", "alerts", "channel", domain.Message{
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
	live := decodeNotifFrame(t, liveRaw)
	require.Equal(t, m3, live.ID)
	require.Equal(t, "passive", live.Urgency)
	require.Equal(t, "default", live.Sound)
	require.Equal(t, "live message", live.Body)
	require.Equal(t, "agent", live.FromType)
}

func TestNotificationSubscribeFullBody(t *testing.T) {
	store, _, wh := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	agent, err := store.UpsertIdentity("uuid-agent", "agent-example", "Agent", "agent", "agent")
	require.NoError(t, err)

	chID, err := store.CreateChannel("alerts", true, []string{alice.ID, agent.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, chID, alice.ID)

	longBody := strings.Repeat("a", 260)
	m1, _, err := store.SendMessage(chID, agent.ID, longBody, nil, nil, nil)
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

	// Default caps body at 200 runes
	defaultConn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"?since=0", nil)
	require.NoError(t, err)
	defer defaultConn.Close()
	defaultConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, defRaw, err := defaultConn.ReadMessage()
	require.NoError(t, err)
	defNotif := decodeNotifFrame(t, defRaw)
	require.Equal(t, m1, defNotif.ID)
	require.Len(t, []rune(defNotif.Body), 200)

	// ?full_body=true returns full untruncated body
	fullConn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"?since=0&full_body=true", nil)
	require.NoError(t, err)
	defer fullConn.Close()
	fullConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, fullRaw, err := fullConn.ReadMessage()
	require.NoError(t, err)
	fullNotif := decodeNotifFrame(t, fullRaw)
	require.Equal(t, m1, fullNotif.ID)
	require.Equal(t, longBody, fullNotif.Body)
}

func jsonNumber(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// watchAll makes identities notified of every message in a channel; members
// start with their mentions only.
func watchAll(t *testing.T, store domain.Store, channelID int64, identityIDs ...string) {
	t.Helper()
	for _, id := range identityIDs {
		require.NoError(t, store.SetChannelNotifyLevel(channelID, id, domain.NotifyAll))
	}
}

func notifTestSetup(t *testing.T) (domain.Store, *Hub, *WSHandler) {
	t.Helper()
	store, err := sqlitetest.Open(t)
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

func TestNotificationsAlertmanagerUrgencyActiveAndAutoJoin(t *testing.T) {
	store, hub, wh := notifTestSetup(t)

	// Policy allows alice to read #general and #alerts, but denies #ops-restricted.
	dir := t.TempDir()
	polPath := filepath.Join(dir, "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"groups": {"users": ["alice"]},
		"channels": [
			{"channel": "general", "read": ["group:users"], "write": ["group:users"]},
			{"channel": "alerts", "read": ["group:users"]},
			{"channel": "ops-restricted", "read": ["nobody"]}
		]
	}`), 0600))
	rel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer rel.Close()

	_, err = store.CreateChannel("alerts", true, nil, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("ops-restricted", true, nil, "channel")
	require.NoError(t, err)

	wh.SetPolicy(rel)
	_, err = SetServerSetting(store, domain.SettingAutoJoinChannels, "general,alerts,ops-restricted")
	require.NoError(t, err)

	// Post an Alertmanager message before subscriber connects to verify ?since= replay too.
	amHandler := newAlertmanagerWebhookHandler(store, hub, "hook-secret", "alerts")
	amReq := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/alertmanager", strings.NewReader(`{
		"status": "firing",
		"groupLabels": {"alertname": "DiskFull"},
		"alerts": [{"status": "firing", "labels": {"alertname": "DiskFull", "host": "db-1"}}]
	}`))
	amReq.Header.Set("Authorization", "Bearer hook-secret")
	amRec := httptest.NewRecorder()
	amHandler.ServeHTTP(amRec, amReq)
	require.Equal(t, http.StatusOK, amRec.Code)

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

	// Replay from since=0 must auto-join #general & #alerts (not #ops-restricted) and deliver active alert.
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"?since=0", nil)
	require.NoError(t, err)
	defer conn.Close()

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, replayRaw, err := conn.ReadMessage()
	require.NoError(t, err)
	replayed := decodeNotifFrame(t, replayRaw)
	require.Equal(t, "alerts", replayed.Channel)
	require.Equal(t, "active", replayed.Urgency)
	require.Equal(t, "urgent", replayed.Sound)
	require.Equal(t, "Alert in #alerts", replayed.Title)

	aliceIdent, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	alertsCh, _ := store.GetChannelByName("alerts")
	opsCh, _ := store.GetChannelByName("ops-restricted")
	inAlerts, _ := store.IsChannelMember(alertsCh.ID, aliceIdent.ID)
	inOps, _ := store.IsChannelMember(opsCh.ID, aliceIdent.ID)
	require.True(t, inAlerts)
	require.False(t, inOps)

	// Live Alertmanager delivery also emits urgency: "active".
	amReq2 := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/alertmanager", strings.NewReader(`{
		"status": "resolved",
		"groupLabels": {"alertname": "DiskFull"},
		"alerts": [{"status": "resolved", "labels": {"alertname": "DiskFull", "host": "db-1"}}]
	}`))
	amReq2.Header.Set("Authorization", "Bearer hook-secret")
	amRec2 := httptest.NewRecorder()
	amHandler.ServeHTTP(amRec2, amReq2)
	require.Equal(t, http.StatusOK, amRec2.Code)

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, liveRaw, err := conn.ReadMessage()
	require.NoError(t, err)
	live := decodeNotifFrame(t, liveRaw)
	require.Equal(t, "alerts", live.Channel)
	require.Equal(t, "active", live.Urgency)
	require.Equal(t, "urgent", live.Sound)
	require.Equal(t, "Alert in #alerts", live.Title)
	require.Contains(t, live.Body, "[RESOLVED] DiskFull")
}

func TestClassifyNotification_Levels(t *testing.T) {
	store, _, wh := notifTestSetup(t)

	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "agent", "agent")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("alice", "agent")) // the first one becomes an admin
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)

	chAll, err := store.CreateChannel("chan-all", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	chMentions, err := store.CreateChannel("chan-mentions", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelNotifyLevel(chMentions, alice.ID, domain.NotifyMentions))
	chNone, err := store.CreateChannel("chan-none", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelNotifyLevel(chNone, alice.ID, domain.NotifyNone))
	chNonMember, err := store.CreateChannel("chan-nonmember", true, []string{bob.ID}, "channel")
	require.NoError(t, err)
	chPrivateNonMember, err := store.CreateChannel("chan-private-nonmember", false, []string{bob.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, chAll, alice.ID)
	_ = chNonMember
	_ = chPrivateNonMember

	dmName, _, err := store.OpenDM(alice.ID, bob.ID, "bob")
	require.NoError(t, err)
	dmCh, err := store.GetChannelByName(dmName)
	require.NoError(t, err)

	alertMeta := `{"source":"alertmanager"}`

	// Channel at "all": regular passive, alert active, mention active
	n := wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-all", ChannelType: "channel", From: "bob", Body: "hi", MessageID: 1}, "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, "passive", n.Urgency)
	require.Equal(t, "default", n.Sound)
	n = wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-all", ChannelType: "channel", From: "bob", Body: "alert", Metadata: &alertMeta, MessageID: 2}, "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, "active", n.Urgency)
	require.Equal(t, "urgent", n.Sound)
	require.Equal(t, "Alert in #chan-all", n.Title)

	// Channel at "mentions": regular nil, alert nil, mention active
	require.Nil(t, wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-mentions", ChannelType: "channel", From: "bob", Body: "noise", MessageID: 3}, "alice", alice.ID))
	require.Nil(t, wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-mentions", ChannelType: "channel", From: "bob", Body: "alert", Metadata: &alertMeta, MessageID: 4}, "alice", alice.ID))
	n = wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-mentions", ChannelType: "channel", From: "bob", Body: "hey @alice", Mentions: []string{"alice"}, MessageID: 5}, "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, "active", n.Urgency)
	require.Equal(t, "urgent", n.Sound)
	require.Equal(t, "Mention in #chan-mentions", n.Title)

	// Channel at "none": regular nil, alert nil, mention ALSO nil
	require.Nil(t, wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-none", ChannelType: "channel", From: "bob", Body: "noise", MessageID: 6}, "alice", alice.ID))
	require.Nil(t, wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-none", ChannelType: "channel", From: "bob", Body: "alert", Metadata: &alertMeta, MessageID: 7}, "alice", alice.ID))
	require.Nil(t, wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-none", ChannelType: "channel", From: "bob", Body: "hey @alice", Mentions: []string{"alice"}, MessageID: 8}, "alice", alice.ID))

	// Non-member public channel: regular noise returns nil, @mention wakes target!
	require.Nil(t, wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-nonmember", ChannelType: "channel", From: "bob", Body: "noise", MessageID: 9}, "alice", alice.ID))
	n = wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-nonmember", ChannelType: "channel", From: "bob", Body: "hey @alice", Mentions: []string{"alice"}, MessageID: 10}, "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, "active", n.Urgency)
	require.Equal(t, "urgent", n.Sound)
	require.Equal(t, "Mention in #chan-nonmember", n.Title)

	// Group mention via MentionIdentityIDs wakes member even when Mentions holds group slug.
	n = wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-mentions", ChannelType: "channel", From: "bob", Body: "hey @team", Mentions: []string{"team"}, MentionIdentityIDs: []string{alice.ID}, MessageID: 11}, "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, "active", n.Urgency)
	require.Equal(t, "urgent", n.Sound)

	// Non-member private channel: even @mention returns nil
	require.Nil(t, wh.classifyNotification(domain.MessageEvent{ChannelName: "chan-private-nonmember", ChannelType: "channel", From: "bob", Body: "hey @alice", Mentions: []string{"alice"}, MessageID: 12}, "alice", alice.ID))

	// DM: active by default, muted only if notify_level == none
	n = wh.classifyNotification(domain.MessageEvent{ChannelName: dmName, ChannelType: "dm", From: "bob", Body: "secret", MessageID: 13}, "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, "active", n.Urgency)
	require.Equal(t, "urgent", n.Sound)
	require.Equal(t, "DM from bob", n.Title)

	require.NoError(t, store.SetChannelNotifyLevel(dmCh.ID, alice.ID, domain.NotifyNone))
	require.Nil(t, wh.classifyNotification(domain.MessageEvent{ChannelName: dmName, ChannelType: "dm", From: "bob", Body: "muted dm", MessageID: 14}, "alice", alice.ID))
}

func TestNotificationSubscribe_WatchLevelsAndReplay(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	agent, err := store.UpsertIdentity("uuid-agent", "agent-a", "Agent A", "agent", "agent")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)

	chOwn, err := store.CreateChannel("agent-a", true, []string{agent.ID, bob.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, chOwn, agent.ID)
	chGeneral, err := store.GetChannelByName("general")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelNotifyLevel(chGeneral.ID, bob.ID, domain.NotifyAll))
	require.NoError(t, store.SetChannelNotifyLevel(chGeneral.ID, agent.ID, domain.NotifyMentions))
	chMuted, err := store.CreateChannel("noisy", true, []string{agent.ID, bob.ID}, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelNotifyLevel(chMuted, agent.ID, domain.NotifyNone))

	// Offline messages before agent subscribes
	_, _, err = store.SendMessage(chMuted, bob.ID, "muted @agent-a", nil, []string{agent.ID}, nil)
	require.NoError(t, err)
	_, _, err = store.SendMessage(chGeneral.ID, bob.ID, "general chatter", nil, nil, nil)
	require.NoError(t, err)
	mMent, _, err := store.SendMessage(chGeneral.ID, bob.ID, "ping @agent-a", nil, []string{agent.ID}, nil)
	require.NoError(t, err)
	mOwn, _, err := store.SendMessage(chOwn, bob.ID, "task for you", nil, nil, nil)
	require.NoError(t, err)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{
			ID:       "uuid-agent",
			Username: "agent-a",
			Type:     "agent",
		})
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"?since=0", nil)
	require.NoError(t, err)
	defer conn.Close()

	// Replay yields only mMent and mOwn
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, r1, err := conn.ReadMessage()
	require.NoError(t, err)
	p1 := decodeNotifFrame(t, r1)
	require.Equal(t, mMent, p1.ID)

	_, r2, err := conn.ReadMessage()
	require.NoError(t, err)
	p2 := decodeNotifFrame(t, r2)
	require.Equal(t, mOwn, p2.ID)

	// Live: unmentioned message in general is suppressed; DM wakes agent
	mGenLive, _, err := store.SendMessage(chGeneral.ID, bob.ID, "more chatter", nil, nil, nil)
	require.NoError(t, err)
	hub.BroadcastMessage(chGeneral.ID, chGeneral.UUID, "general", "channel", domain.Message{
		ID: mGenLive, ChannelID: chGeneral.ID, IdentityID: bob.ID, From: "bob", FromType: "user", Body: "more chatter", CreatedAt: time.Now(),
	}, nil, nil, store)

	dmName, _, err := store.OpenDM(bob.ID, agent.ID, "agent-a")
	require.NoError(t, err)
	dmCh, err := store.GetChannelByName(dmName)
	require.NoError(t, err)
	mDM, _, err := store.SendMessage(dmCh.ID, bob.ID, "direct hello", nil, nil, nil)
	require.NoError(t, err)
	hub.BroadcastMessage(dmCh.ID, dmCh.UUID, dmName, "dm", domain.Message{
		ID: mDM, ChannelID: dmCh.ID, IdentityID: bob.ID, From: "bob", FromType: "user", Body: "direct hello", CreatedAt: time.Now(),
	}, nil, nil, store)

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, liveRaw, err := conn.ReadMessage()
	require.NoError(t, err)
	live := decodeNotifFrame(t, liveRaw)
	require.Equal(t, mDM, live.ID)
	require.Equal(t, "dm", live.ChannelType)
	require.Equal(t, "active", live.Urgency)
	require.Equal(t, "urgent", live.Sound)
}

func TestProvisionCaller_AutoJoinChannelLevels(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	_, err := store.CreateChannel("alerts", true, nil, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("noisy", true, nil, "channel")
	require.NoError(t, err)

	// Unset setting defaults to general:all for both agents and users.
	defAgentCtx := auth.ContextWithIdentity(t.Context(), auth.Identity{
		ID:       "uuid-def-agent",
		Username: "def-agent",
		Type:     "agent",
	})
	_, defIdent, err := provisionCaller(defAgentCtx, store, nil)
	require.NoError(t, err)
	genCh, _ := store.GetChannelByName("general")
	alertsCh, _ := store.GetChannelByName("alerts")
	noisyCh, _ := store.GetChannelByName("noisy")

	isMem, lvl, err := store.GetChannelNotifyLevel(genCh.ID, defIdent.ID)
	require.NoError(t, err)
	require.True(t, isMem)
	require.Equal(t, domain.NotifyAll, lvl)
	isMem, _, err = store.GetChannelNotifyLevel(alertsCh.ID, defIdent.ID)
	require.NoError(t, err)
	require.False(t, isMem)

	// Server-side SettingAutoJoinChannels configures channels & per-channel levels.
	_, err = SetServerSetting(store, domain.SettingAutoJoinChannels, "general:all,alerts:mentions,noisy:none")
	require.NoError(t, err)

	agentCtx := auth.ContextWithIdentity(t.Context(), auth.Identity{
		ID:       "uuid-agent-auto",
		Username: "agent-auto",
		Type:     "agent",
	})
	_, agentIdent, err := provisionCaller(agentCtx, store, nil)
	require.NoError(t, err)

	userCtx := auth.ContextWithIdentity(t.Context(), auth.Identity{
		ID:       "uuid-user-auto",
		Username: "user-auto",
		Type:     "user",
	})
	_, userIdent, err := provisionCaller(userCtx, store, nil)
	require.NoError(t, err)

	for _, id := range []string{agentIdent.ID, userIdent.ID} {
		isMem, lvl, err = store.GetChannelNotifyLevel(genCh.ID, id)
		require.NoError(t, err)
		require.True(t, isMem)
		require.Equal(t, domain.NotifyAll, lvl)

		isMem, lvl, err = store.GetChannelNotifyLevel(alertsCh.ID, id)
		require.NoError(t, err)
		require.True(t, isMem)
		require.Equal(t, domain.NotifyMentions, lvl)

		isMem, lvl, err = store.GetChannelNotifyLevel(noisyCh.ID, id)
		require.NoError(t, err)
		require.True(t, isMem)
		require.Equal(t, domain.NotifyNone, lvl)
	}

	// Explicit empty setting disables auto-joining for subsequent new identities.
	_, err = SetServerSetting(store, domain.SettingAutoJoinChannels, "")
	require.NoError(t, err)
	noneCtx := auth.ContextWithIdentity(t.Context(), auth.Identity{
		ID:       "uuid-none-user",
		Username: "none-user",
		Type:     "user",
	})
	_, noneIdent, err := provisionCaller(noneCtx, store, nil)
	require.NoError(t, err)
	isMem, _, err = store.GetChannelNotifyLevel(genCh.ID, noneIdent.ID)
	require.NoError(t, err)
	require.False(t, isMem)
}

func TestNotificationHandler_PublicNonMemberMentionLiveAndReplay(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "agent", "agent")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)

	// Alice is NOT a member of chan-other (public).
	chOther, err := store.CreateChannel("chan-other", true, []string{bob.ID}, "channel")
	require.NoError(t, err)

	m1, _, err := store.SendMessage(chOther, bob.ID, "regular noise", nil, nil, nil)
	require.NoError(t, err)
	m2, _, err := store.SendMessage(chOther, bob.ID, "ping @alice", nil, []string{alice.ID}, nil)
	require.NoError(t, err)

	// Offline replay from since=0 only replays the @mention.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: alice.AuthID, Username: "alice", Type: "agent"})
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "?since=0"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	defer conn.Close()

	replayed := readNotif(t, conn)
	require.Equal(t, m2, replayed.ID)
	require.Equal(t, "Mention in #chan-other", replayed.Title)
	require.Equal(t, "active", replayed.Urgency)
	require.Equal(t, "urgent", replayed.Sound)

	// Live mention on unjoined public channel wakes immediately while noise is ignored.
	_ = m1
	hub.BroadcastMessage(chOther, "", "chan-other", "channel", domain.Message{
		ID: m2 + 1, From: "bob", FromType: "user", Body: "unmentioned", CreatedAt: time.Now(),
	}, nil, nil, store)
	hub.BroadcastMessage(chOther, "", "chan-other", "channel", domain.Message{
		ID: m2 + 2, From: "bob", FromType: "user", Body: "live ping @alice", CreatedAt: time.Now(),
	}, []string{"alice"}, nil, store, []string{alice.ID})

	live := readNotif(t, conn)
	require.Equal(t, m2+2, live.ID)
	require.Equal(t, "Mention in #chan-other", live.Title)
}

func TestNotificationHandler_DelaySuppressesWhenReadAndEmitsDismiss(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)

	chGen, err := store.GetChannelByName("general")
	require.NoError(t, err)
	require.NoError(t, store.AddChannelMember(chGen.ID, alice.ID))
	require.NoError(t, store.AddChannelMember(chGen.ID, bob.ID))
	require.NoError(t, store.SetChannelNotifyLevel(chGen.ID, alice.ID, domain.NotifyAll))

	// Offline message already marked read should NOT be replayed when delay > 0.
	mRead, _, err := store.SendMessage(chGen.ID, bob.ID, "already read", nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, store.MarkRead(alice.ID, chGen.ID, &mRead))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: alice.AuthID, Username: "alice", Type: "user"})
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "?since=0&delay=350ms"
	conn1, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)

	// Catch-up dismiss for the already-read message arrives on connect.
	conn1.SetReadDeadline(time.Now().Add(1 * time.Second))
	catchUp1 := readDismiss(t, conn1)
	require.Equal(t, "dismiss", catchUp1.Type)
	require.Equal(t, "general", catchUp1.Channel)
	require.Equal(t, chGen.UUID, catchUp1.ChannelUUID)
	require.Equal(t, mRead, catchUp1.UpToID)

	// 1. Live message read BEFORE delay expires: notification suppressed, dismiss emitted.
	mSuppressed, _, err := store.SendMessage(chGen.ID, bob.ID, "read quickly", nil, nil, nil)
	require.NoError(t, err)
	hub.BroadcastMessage(chGen.ID, chGen.UUID, chGen.Name, "channel", domain.Message{
		ID: mSuppressed, From: "bob", FromType: "user", Body: "read quickly", CreatedAt: time.Now(),
	}, nil, nil, store)

	time.Sleep(20 * time.Millisecond)
	require.NoError(t, markReadAndBroadcast(store, hub, chGen, alice.ID, "alice", "user", &mSuppressed))

	conn1.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	frame1 := readDismiss(t, conn1)
	require.Equal(t, "dismiss", frame1.Type)
	require.Equal(t, "general", frame1.Channel)
	require.Equal(t, mSuppressed, frame1.UpToID)

	// Confirm no delayed notification arrives past the 350ms delay window.
	conn1.SetReadDeadline(time.Now().Add(420 * time.Millisecond))
	var stray map[string]any
	err = conn1.ReadJSON(&stray)
	require.Error(t, err)
	conn1.Close()

	// 2. Live message NOT read within delay: delivered on a fresh connection, and subsequent mark_read sends dismiss.
	wsURL2 := "ws" + strings.TrimPrefix(srv.URL, "http") + "?delay=150ms"
	conn2, _, err := websocket.DefaultDialer.Dial(wsURL2, nil)
	require.NoError(t, err)
	defer conn2.Close()

	conn2.SetReadDeadline(time.Now().Add(1 * time.Second))
	catchUp2 := readDismiss(t, conn2)
	require.Equal(t, "dismiss", catchUp2.Type)
	require.Equal(t, mSuppressed, catchUp2.UpToID)

	mUnread, _, err := store.SendMessage(chGen.ID, bob.ID, "stays unread", nil, nil, nil)
	require.NoError(t, err)
	hub.BroadcastMessage(chGen.ID, chGen.UUID, chGen.Name, "channel", domain.Message{
		ID: mUnread, From: "bob", FromType: "user", Body: "stays unread", CreatedAt: time.Now(),
	}, nil, nil, store)

	conn2.SetReadDeadline(time.Now().Add(1 * time.Second))
	delivered := readNotif(t, conn2)
	require.Equal(t, mUnread, delivered.ID)
	require.Equal(t, "general", delivered.Channel)

	require.NoError(t, markReadAndBroadcast(store, hub, chGen, alice.ID, "alice", "user", &mUnread))
	conn2.SetReadDeadline(time.Now().Add(1 * time.Second))
	frame2 := readDismiss(t, conn2)
	require.Equal(t, "dismiss", frame2.Type)
	require.Equal(t, "general", frame2.Channel)
	require.Equal(t, chGen.UUID, frame2.ChannelUUID)
	require.Equal(t, mUnread, frame2.UpToID)
}

func TestNotifRoute_AllBranches(t *testing.T) {
	store, _, wh := notifTestSetup(t)
	alice, _ := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	bob, _ := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")

	pubID, err := store.CreateChannel("pubchan", true, []string{bob.ID}, "channel")
	require.NoError(t, err)
	memID, err := store.CreateChannel("memchan", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, memID, alice.ID)
	_, err = store.CreateChannel("dm-alice-bob", false, []string{alice.ID, bob.ID}, "dm")
	require.NoError(t, err)
	pub, _ := store.GetChannelByName("pubchan")
	mem, _ := store.GetChannelByName("memchan")
	alert := `{"source":"alertmanager"}`

	ev := func(ch, typ, body string, id int64, mentions []string, meta *string) domain.MessageEvent {
		return domain.MessageEvent{ChannelName: ch, ChannelType: typ, From: "bob", FromType: "user", Body: body, MessageID: id, SentAt: time.Now(), Mentions: mentions, Metadata: meta}
	}
	uuidRoute := func(u string, id int64) string { return "/chat?channel=" + u + "&message_id=" + jsonNumber(id) }

	// 1. public non-member mention
	n := wh.classifyNotification(ev("pubchan", "channel", "@alice", 11, []string{"alice"}, nil), "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, uuidRoute(pub.UUID, 11), n.Route)
	require.Equal(t, pub.UUID, n.ChannelUUID)

	// 2. DM uses the channel name.
	n = wh.classifyNotification(ev("dm-alice-bob", "dm", "hi", 12, nil, nil), "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, "/chat?channel=dm-alice-bob&message_id=12", n.Route)

	// 3. NotifyAll mention, 4. alertmanager, 5. plain message.
	n = wh.classifyNotification(ev("memchan", "channel", "@alice", 13, []string{"alice"}, nil), "alice", alice.ID)
	require.Equal(t, uuidRoute(mem.UUID, 13), n.Route)
	n = wh.classifyNotification(ev("memchan", "channel", "fire", 14, nil, &alert), "alice", alice.ID)
	require.Equal(t, "Alert in #memchan", n.Title)
	require.Equal(t, uuidRoute(mem.UUID, 14), n.Route)
	n = wh.classifyNotification(ev("memchan", "channel", "plain", 15, nil, nil), "alice", alice.ID)
	require.Equal(t, uuidRoute(mem.UUID, 15), n.Route)
	require.Equal(t, mem.UUID, n.ChannelUUID)

	// 6. NotifyMentions mention.
	require.NoError(t, store.SetChannelNotifyLevel(memID, alice.ID, domain.NotifyMentions))
	n = wh.classifyNotification(ev("memchan", "channel", "@alice", 16, []string{"alice"}, nil), "alice", alice.ID)
	require.NotNil(t, n)
	require.Equal(t, uuidRoute(mem.UUID, 16), n.Route)
	_ = pubID
}

func TestNotifRoute_EscapesAndFallsBack(t *testing.T) {
	r := notifRoute(&domain.Channel{Name: "a b&c", Type: "channel"}, domain.MessageEvent{MessageID: 5})
	require.Equal(t, "/chat?channel=a+b%26c&message_id=5", r)
	r = notifRoute(&domain.Channel{Name: "dm-x", UUID: "u-1", Type: "dm"}, domain.MessageEvent{MessageID: 6})
	require.Equal(t, "/chat?channel=dm-x&message_id=6", r)
}

func TestNotifRoute_PrefersSeq(t *testing.T) {
	r := notifRoute(&domain.Channel{Name: "room", UUID: "u-9", Type: "channel"}, domain.MessageEvent{MessageID: 500, MessageSeq: 7})
	require.Equal(t, "/chat?channel=u-9&seq=7", r)
	r = notifRoute(&domain.Channel{Name: "dm-x", UUID: "u-1", Type: "dm"}, domain.MessageEvent{MessageID: 6, MessageSeq: 3})
	require.Equal(t, "/chat?channel=dm-x&seq=3", r)
	r = notifRoute(&domain.Channel{Name: "room", UUID: "u-9", Type: "channel"}, domain.MessageEvent{MessageID: 501})
	require.Equal(t, "/chat?channel=u-9&message_id=501", r)
	r = notifRoute(&domain.Channel{Name: "room", UUID: "u-9", Type: "channel"}, domain.MessageEvent{})
	require.Equal(t, "/chat?channel=u-9", r)
}

func TestNotificationSubscribe_DismissReplaySkipsReadAndCatchUp(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	chID, err := store.CreateChannel("room", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, chID, alice.ID)
	ch, _ := store.GetChannelByName("room")

	m1, _, err := store.SendMessage(chID, bob.ID, "old", nil, nil, nil)
	require.NoError(t, err)
	m2, _, err := store.SendMessage(chID, bob.ID, "read while offline", nil, nil, nil)
	require.NoError(t, err)
	m3, _, err := store.SendMessage(chID, bob.ID, "still unread", nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, store.MarkRead(alice.ID, chID, &m2))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: alice.AuthID, Username: "alice", Type: "user"})
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer srv.Close()
	base := "ws" + strings.TrimPrefix(srv.URL, "http")

	// Without dismiss: replay is unchanged (sharkfin watch behavior).
	plain, _, err := websocket.DefaultDialer.Dial(base+"?since="+jsonNumber(m1-1), nil)
	require.NoError(t, err)
	var ids []int64
	for i := 0; i < 3; i++ {
		plain.SetReadDeadline(time.Now().Add(time.Second))
		n := readNotif(t, plain)
		ids = append(ids, n.ID)
	}
	require.Equal(t, []int64{m1, m2, m3}, ids)
	plain.Close()

	// dismiss=true&delay=0: already-read messages are skipped on replay, then a
	// catch-up dismiss frame is sent for the channel's read cursor.
	conn, _, err := websocket.DefaultDialer.Dial(base+"?since="+jsonNumber(m1-1)+"&dismiss=true", nil)
	require.NoError(t, err)
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(time.Second))
	n := readNotif(t, conn)
	require.Equal(t, m3, n.ID)
	require.Equal(t, ch.UUID, n.ChannelUUID)
	conn.SetReadDeadline(time.Now().Add(time.Second))
	d := readDismiss(t, conn)
	require.Equal(t, "dismiss", d.Type)
	require.Equal(t, "room", d.Channel)
	require.Equal(t, ch.UUID, d.ChannelUUID)
	require.Equal(t, m2, d.UpToID)

	// Catch-up dismiss is sent even when the cursor is older than ?since=.
	conn2, _, err := websocket.DefaultDialer.Dial(base+"?since="+jsonNumber(m3)+"&dismiss=1", nil)
	require.NoError(t, err)
	defer conn2.Close()
	conn2.SetReadDeadline(time.Now().Add(time.Second))
	d2 := readDismiss(t, conn2)
	require.Equal(t, "dismiss", d2.Type)
	require.Equal(t, m2, d2.UpToID)

	// After a mid-connection rename, dismiss de-duplication is keyed by channel
	// ID: re-marking m2 sends nothing, advancing to m3 sends one frame.
	require.NoError(t, store.RenameChannel(chID, "room-renamed"))
	renamed, err := store.GetChannelByID(chID)
	require.NoError(t, err)
	require.NoError(t, markReadAndBroadcast(store, hub, renamed, alice.ID, "alice", "user", &m2))
	require.NoError(t, markReadAndBroadcast(store, hub, renamed, alice.ID, "alice", "user", &m3))
	conn2.SetReadDeadline(time.Now().Add(time.Second))
	d3 := readDismiss(t, conn2)
	require.Equal(t, m3, d3.UpToID)
	require.Equal(t, "room-renamed", d3.Channel)
	require.Equal(t, ch.UUID, d3.ChannelUUID)
}
