// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	auth "github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
)

// wsTestEnv bundles a test server, store, hub, and presence handler.
// It supports per-user identity injection via a mux keyed on URL path.
type wsTestEnv struct {
	store    domain.Store
	hub      *Hub
	presence *PresenceHandler
	// Per-user servers, keyed by username
	mu      sync.Mutex
	servers map[string]*httptest.Server
	wh      *WSHandler
}

func newWSTestEnv(t *testing.T) *wsTestEnv {
	t.Helper()
	store, err := sqlitetest.Open(t)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	hub := NewHub(nil)
	presence := NewPresenceHandler(20 * time.Second)
	wh := NewWSHandler(store, hub, presence, 20*time.Second, "test")

	return &wsTestEnv{
		store:    store,
		hub:      hub,
		presence: presence,
		servers:  make(map[string]*httptest.Server),
		wh:       wh,
	}
}

// serverForUser returns a per-user httptest.Server that injects the given identity.
func (env *wsTestEnv) serverForUser(t *testing.T, username string) *httptest.Server {
	t.Helper()
	env.mu.Lock()
	defer env.mu.Unlock()
	if s, ok := env.servers[username]; ok {
		return s
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity := auth.Identity{ID: "uuid-" + username, Username: username, DisplayName: username, Type: "user"}
		ctx := auth.ContextWithIdentity(r.Context(), identity)
		env.wh.ServeHTTP(w, r.WithContext(ctx))
	})
	server := httptest.NewServer(handler)
	t.Cleanup(func() { server.Close() })
	env.servers[username] = server
	return server
}

// connectUser opens a WS connection as the given user (upserts identity + connects).
func connectUser(t *testing.T, env *wsTestEnv, username string) *websocket.Conn {
	t.Helper()
	server := env.serverForUser(t, username)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL(server), nil)
	if err != nil {
		t.Fatalf("dial as %s: %v", username, err)
	}
	t.Cleanup(func() { conn.Close() })
	// Give the server a moment to register the client
	time.Sleep(30 * time.Millisecond)
	return conn
}

// wsReq sends a request and reads the response envelope matching the ref.
// Skips interleaved broadcast messages that may arrive between request and response.
func wsReq(t *testing.T, conn *websocket.Conn, typ string, d interface{}, ref string) wsEnvelope {
	t.Helper()
	raw, _ := json.Marshal(d)
	req := wsRequest{Type: typ, D: raw, Ref: ref}
	data, _ := json.Marshal(req)
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		t.Fatalf("write: %v", err)
	}
	for {
		env := readWSEnvelope(t, conn)
		if env.Ref == ref {
			return env
		}
		// Discard broadcast messages that arrived between request and response
	}
}

func readWSEnvelope(t *testing.T, conn *websocket.Conn) wsEnvelope {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var env wsEnvelope
	if err := json.Unmarshal(msg, &env); err != nil {
		t.Fatalf("unmarshal: %v (body: %s)", err, string(msg))
	}
	return env
}

// readNewMessage reads the next message.new, skipping other broadcasts such as
// channel.updated for a channel the user was just invited to.
func readNewMessage(t *testing.T, conn *websocket.Conn) wsEnvelope {
	t.Helper()
	for {
		if env := readWSEnvelope(t, conn); env.Type == "message.new" {
			return env
		}
	}
}

// grantAdmin promotes a user to admin role for tests that need elevated permissions.
func grantAdmin(t *testing.T, env *wsTestEnv, username string) {
	t.Helper()
	if err := env.store.SetUserRole(username, "admin"); err != nil {
		t.Fatalf("grant admin to %s: %v", username, err)
	}
}

func grantSuperAdmin(t *testing.T, env *wsTestEnv, username string) {
	t.Helper()
	if err := env.store.SetUserRole(username, domain.RoleSuperAdmin); err != nil {
		t.Fatalf("grant super_admin to %s: %v", username, err)
	}
}

// initUser is a test helper that upserts an identity directly in the store,
// consuming the first-user auto-admin slot when called on an empty DB.
func (env *wsTestEnv) initUser(authID, username, displayName string) {
	env.store.UpsertIdentity(authID, username, displayName, "user", "user")
}

// --- Tests ---

func TestWSPing(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")

	resp := wsReq(t, conn, "ping", nil, "p1")
	if resp.Type != "pong" {
		t.Errorf("type = %q, want pong", resp.Type)
	}
}

func TestWSUserList(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")

	resp := wsReq(t, conn, "user_list", map[string]interface{}{}, "u1")
	if resp.OK == nil || !*resp.OK {
		t.Fatal("expected ok")
	}

	d, _ := json.Marshal(resp.D)
	var result struct {
		Users []struct {
			Username string `json:"username"`
		} `json:"users"`
	}
	json.Unmarshal(d, &result)
	if len(result.Users) == 0 {
		t.Fatal("expected users")
	}
	found := false
	for _, u := range result.Users {
		if u.Username == "alice" {
			found = true
		}
	}
	if !found {
		t.Error("expected alice in user list")
	}
}

func TestWSChannelCreate(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	resp := wsReq(t, conn, "channel_create", map[string]interface{}{
		"name":   "dev",
		"public": true,
	}, "c1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}
}

func TestWSChannelCreatePermissionDenied(t *testing.T) {
	env := newWSTestEnv(t)
	env.initUser("admin-uuid", "setup-admin", "Setup Admin") // consume first-user auto-admin
	conn := connectUser(t, env, "alice")                     // "user" role lacks create_channel

	resp := wsReq(t, conn, "channel_create", map[string]interface{}{
		"name":   "secret",
		"public": false,
	}, "c1")
	if resp.OK != nil && *resp.OK {
		t.Error("expected error: permission denied")
	}
	// Verify correct error message
	d, _ := json.Marshal(resp.D)
	var result struct {
		Message string `json:"message"`
	}
	json.Unmarshal(d, &result)
	if result.Message != "permission denied: create_channel" {
		t.Errorf("error = %q, want 'permission denied: create_channel'", result.Message)
	}
}

func TestWSChannelList(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	// Create a channel first
	wsReq(t, conn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")

	resp := wsReq(t, conn, "channel_list", map[string]interface{}{}, "l1")
	if resp.OK == nil || !*resp.OK {
		t.Fatal("expected ok")
	}
	d, _ := json.Marshal(resp.D)
	var result struct {
		Channels []struct {
			Name   string `json:"name"`
			Public bool   `json:"public"`
		} `json:"channels"`
	}
	json.Unmarshal(d, &result)
	// Seeded "general" + "dev" = at least 2 channels
	if len(result.Channels) < 2 {
		t.Fatalf("expected at least 2 channels, got %d", len(result.Channels))
	}
	found := false
	for _, ch := range result.Channels {
		if ch.Name == "dev" {
			found = true
		}
	}
	if !found {
		t.Error("expected dev in channel list")
	}
}

func TestWSChannelInvite(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	connectUser(t, env, "bob")

	wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "project", "public": false,
	}, "c1")

	resp := wsReq(t, aliceConn, "channel_invite", map[string]interface{}{
		"channel": "project", "username": "bob",
	}, "inv1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}
}

func TestWSChannelInviteNonParticipant(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")
	connectUser(t, env, "charlie")

	wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "secret", "public": false,
	}, "c1")

	// Bob tries to invite charlie — should fail
	resp := wsReq(t, bobConn, "channel_invite", map[string]interface{}{
		"channel": "secret", "username": "charlie",
	}, "inv2")
	if resp.OK != nil && *resp.OK {
		t.Error("expected error: bob is not a participant")
	}
}

func TestWSSendMessage(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	wsReq(t, conn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")

	resp := wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "hello world",
	}, "m1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}

	// Check id is returned
	d, _ := json.Marshal(resp.D)
	var result struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(d, &result)
	if result.ID == 0 {
		t.Error("expected non-zero message ID")
	}
}

func TestWSSendMessageSenderReceivesBroadcast(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	wsReq(t, conn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")

	// Send a message — wsReq waits for the reply (ref match).
	wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "hello from alice",
	}, "m1")

	// The sender should also receive a message.new broadcast for their own message.
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatal("sender did not receive broadcast for own message")
	}

	var env2 wsEnvelope
	json.Unmarshal(raw, &env2)
	if env2.Type != "message.new" {
		t.Fatalf("expected message.new broadcast, got type=%q", env2.Type)
	}

	var payload struct {
		Body    string `json:"body"`
		From    string `json:"from"`
		Channel string `json:"channel"`
	}
	d, _ := json.Marshal(env2.D)
	json.Unmarshal(d, &payload)
	if payload.Body != "hello from alice" {
		t.Errorf("broadcast body = %q, want %q", payload.Body, "hello from alice")
	}
	if payload.From != "alice" {
		t.Errorf("broadcast from = %q, want %q", payload.From, "alice")
	}
}

func TestWSSendMessageRejectsEmptyBody(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	wsReq(t, conn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")

	resp := wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "",
	}, "m1")
	if resp.OK != nil && *resp.OK {
		t.Fatalf("expected error for empty body without attachments, got %+v", resp)
	}
}

func TestWSSendMessageNonParticipant(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "secret", "public": false,
	}, "c1")

	resp := wsReq(t, bobConn, "send_message", map[string]interface{}{
		"channel": "secret", "body": "sneaky",
	}, "m2")
	if resp.OK != nil && *resp.OK {
		t.Error("expected error: bob is not a participant")
	}
}

func TestWSHistory(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	wsReq(t, conn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")

	// Send a few messages
	for i := 0; i < 3; i++ {
		wsReq(t, conn, "send_message", map[string]interface{}{
			"channel": "dev", "body": "msg",
		}, "m")
	}

	resp := wsReq(t, conn, "history", map[string]interface{}{
		"channel": "dev",
	}, "h1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}
	d, _ := json.Marshal(resp.D)
	var result struct {
		Channel  string `json:"channel"`
		Messages []struct {
			ID   int64  `json:"id"`
			From string `json:"from"`
			Body string `json:"body"`
		} `json:"messages"`
	}
	json.Unmarshal(d, &result)
	if result.Channel != "dev" {
		t.Errorf("channel = %q, want dev", result.Channel)
	}
	if len(result.Messages) != 3 {
		t.Errorf("got %d messages, want 3", len(result.Messages))
	}
}

func TestWSHistoryNonParticipant(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "secret", "public": false,
	}, "c1")

	// Non-members must NOT be able to read history
	resp := wsReq(t, bobConn, "history", map[string]interface{}{
		"channel": "secret",
	}, "h2")
	if resp.OK != nil && *resp.OK {
		t.Error("expected error: bob is not a participant of secret channel")
	}
	d, _ := json.Marshal(resp.D)
	var result struct {
		Message string `json:"message"`
	}
	json.Unmarshal(d, &result)
	if result.Message != "you are not a participant of this channel" {
		t.Errorf("error = %q, want 'you are not a participant of this channel'", result.Message)
	}
}

func TestWSPublicHistoryAndAutoJoinGeneral(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	// Newly connected users must be auto-joined to seeded #general and able to read & post.
	sendGeneral := wsReq(t, bobConn, "send_message", map[string]interface{}{
		"channel": "general", "body": "hello general",
	}, "g1")
	if sendGeneral.OK == nil || !*sendGeneral.OK {
		t.Fatalf("bob auto-joined send_message in general failed: %+v", sendGeneral)
	}
	histGeneral := wsReq(t, aliceConn, "history", map[string]interface{}{
		"channel": "general",
	}, "g2")
	if histGeneral.OK == nil || !*histGeneral.OK {
		t.Fatalf("alice history in general failed: %+v", histGeneral)
	}

	// Non-members must be able to read public channel history without joining.
	createPub := wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "announcements", "public": true,
	}, "p1")
	if createPub.OK == nil || !*createPub.OK {
		t.Fatalf("create public channel: %+v", createPub)
	}
	sendPub := wsReq(t, aliceConn, "send_message", map[string]interface{}{
		"channel": "announcements", "body": "welcome",
	}, "p2")
	if sendPub.OK == nil || !*sendPub.OK {
		t.Fatalf("send public message: %+v", sendPub)
	}
	histPub := wsReq(t, bobConn, "history", map[string]interface{}{
		"channel": "announcements",
	}, "p3")
	if histPub.OK == nil || !*histPub.OK {
		t.Fatalf("bob non-member history on public channel failed: %+v", histPub)
	}
}

func TestWSSetAndGetSettings(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantSuperAdmin(t, env, "alice")

	// Set a setting
	resp := wsReq(t, conn, "set_setting", map[string]interface{}{
		"key": "theme", "value": "dark",
	}, "s1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("set_setting expected ok, got %+v", resp)
	}

	// Get settings
	resp = wsReq(t, conn, "get_settings", map[string]interface{}{}, "s2")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("get_settings expected ok, got %+v", resp)
	}
	d, _ := json.Marshal(resp.D)
	var result struct {
		Settings map[string]string `json:"settings"`
	}
	json.Unmarshal(d, &result)
	if result.Settings["theme"] != "dark" {
		t.Errorf("setting theme = %q, want dark", result.Settings["theme"])
	}
}

func TestWSUnknownType(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")

	resp := wsReq(t, conn, "nonexistent", map[string]interface{}{}, "x1")
	if resp.OK != nil && *resp.OK {
		t.Error("expected error for unknown type")
	}
}

func TestWSSendMessageWithMentions(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")
	wsReq(t, aliceConn, "channel_invite", map[string]interface{}{
		"channel": "dev", "username": "bob",
	}, "inv1")

	resp := wsReq(t, aliceConn, "send_message", map[string]interface{}{
		"channel": "dev",
		"body":    "hey @bob check this",
	}, "m1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}

	// Bob should receive broadcast with mentions
	bcast := readNewMessage(t, bobConn)
	if bcast.Type != "message.new" {
		t.Fatalf("type = %q, want message.new", bcast.Type)
	}
	d, _ := json.Marshal(bcast.D)
	var msg struct {
		Mentions []string `json:"mentions"`
	}
	json.Unmarshal(d, &msg)
	if len(msg.Mentions) != 1 || msg.Mentions[0] != "bob" {
		t.Errorf("mentions = %v, want [bob]", msg.Mentions)
	}
}

func TestWSSendMessageAutoMention(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")
	wsReq(t, aliceConn, "channel_invite", map[string]interface{}{
		"channel": "dev", "username": "bob",
	}, "inv1")

	// No explicit mentions — server should extract @bob from body
	resp := wsReq(t, aliceConn, "send_message", map[string]interface{}{
		"channel": "dev",
		"body":    "hey @bob check this",
	}, "m1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}

	// Bob should receive broadcast with auto-extracted mention
	bcast := readNewMessage(t, bobConn)
	if bcast.Type != "message.new" {
		t.Fatalf("type = %q, want message.new", bcast.Type)
	}
	d, _ := json.Marshal(bcast.D)
	var msg struct {
		Mentions []string `json:"mentions"`
	}
	json.Unmarshal(d, &msg)
	if len(msg.Mentions) != 1 || msg.Mentions[0] != "bob" {
		t.Errorf("mentions = %v, want [bob]", msg.Mentions)
	}
}

func TestWSSendMessageWithThread(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")
	wsReq(t, aliceConn, "channel_invite", map[string]interface{}{
		"channel": "dev", "username": "bob",
	}, "inv1")

	// Send parent message
	parentResp := wsReq(t, aliceConn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "parent msg",
	}, "m1")
	// Read bob's broadcast for parent
	readNewMessage(t, bobConn)

	d, _ := json.Marshal(parentResp.D)
	var pr struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(d, &pr)

	// Reply in thread
	resp := wsReq(t, aliceConn, "send_message", map[string]interface{}{
		"channel":   "dev",
		"body":      "thread reply",
		"thread_id": pr.ID,
	}, "m2")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}

	// Bob should receive broadcast with thread_id
	bcast := readNewMessage(t, bobConn)
	d, _ = json.Marshal(bcast.D)
	var msg struct {
		ThreadID int64 `json:"thread_id"`
	}
	json.Unmarshal(d, &msg)
	if msg.ThreadID != pr.ID {
		t.Errorf("thread_id = %d, want %d", msg.ThreadID, pr.ID)
	}
}

func TestWSSendMessageRejectNestedReply(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	wsReq(t, conn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")

	parentResp := wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "parent",
	}, "m1")
	d, _ := json.Marshal(parentResp.D)
	var pr struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(d, &pr)

	replyResp := wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "reply", "thread_id": pr.ID,
	}, "m2")
	d, _ = json.Marshal(replyResp.D)
	var rr struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(d, &rr)

	// Try nested reply — should fail
	resp := wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "nested", "thread_id": rr.ID,
	}, "m3")
	if resp.OK != nil && *resp.OK {
		t.Error("expected error for nested reply")
	}
}

func TestWSHistoryWithThreadFilter(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	wsReq(t, conn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")

	parentResp := wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "parent",
	}, "m1")
	d, _ := json.Marshal(parentResp.D)
	var pr struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(d, &pr)

	wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "reply1", "thread_id": pr.ID,
	}, "m2")
	wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "other top-level",
	}, "m3")

	resp := wsReq(t, conn, "history", map[string]interface{}{
		"channel": "dev", "thread_id": pr.ID,
	}, "h1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}
	d, _ = json.Marshal(resp.D)
	var result struct {
		Messages []struct {
			Body     string `json:"body"`
			ThreadID int64  `json:"thread_id"`
		} `json:"messages"`
	}
	json.Unmarshal(d, &result)
	if len(result.Messages) != 1 {
		t.Fatalf("got %d messages, want 1", len(result.Messages))
	}
	if result.Messages[0].Body != "reply1" {
		t.Errorf("body = %q, want reply1", result.Messages[0].Body)
	}
}

func TestWSSendMessageMentionInvalidUser(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")

	wsReq(t, conn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")

	// Invalid mentions are silently ignored
	resp := wsReq(t, conn, "send_message", map[string]interface{}{
		"channel": "dev",
		"body":    "hey @nobody",
	}, "m1")
	if resp.OK == nil || !*resp.OK {
		t.Error("expected ok: invalid mentions should be silently ignored")
	}
}

func TestWSUnreadMessages(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")
	wsReq(t, aliceConn, "channel_invite", map[string]interface{}{
		"channel": "dev", "username": "bob",
	}, "inv1")

	wsReq(t, aliceConn, "send_message", map[string]interface{}{
		"channel": "dev", "body": "hello bob",
	}, "m1")
	// Drain bob's broadcast
	readWSEnvelope(t, bobConn)

	resp := wsReq(t, bobConn, "unread_messages", map[string]interface{}{}, "u1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}
	d, _ := json.Marshal(resp.D)
	var result struct {
		Messages []struct {
			Body    string `json:"body"`
			Channel string `json:"channel"`
		} `json:"messages"`
	}
	json.Unmarshal(d, &result)
	if len(result.Messages) != 1 {
		t.Fatalf("got %d messages, want 1", len(result.Messages))
	}
	if result.Messages[0].Body != "hello bob" {
		t.Errorf("body = %q, want 'hello bob'", result.Messages[0].Body)
	}
	if result.Messages[0].Channel != "dev" {
		t.Errorf("channel = %q, want dev", result.Messages[0].Channel)
	}
}

func TestWSSendMessageWithMentionGroup(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	// Create a mention group.
	resp := wsReq(t, aliceConn, "mention_group_create", map[string]interface{}{
		"slug": "backend",
	}, "mg1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("create group: %+v", resp)
	}
	wsReq(t, aliceConn, "mention_group_add_member", map[string]interface{}{
		"slug": "backend", "username": "bob",
	}, "mg2")

	// Create channel and invite bob.
	wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "dev", "public": true,
	}, "c1")
	wsReq(t, aliceConn, "channel_invite", map[string]interface{}{
		"channel": "dev", "username": "bob",
	}, "inv1")

	// Send with group mention.
	resp = wsReq(t, aliceConn, "send_message", map[string]interface{}{
		"channel": "dev",
		"body":    "hey @backend check this",
	}, "m1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("send: %+v", resp)
	}

	// Bob should receive broadcast with mentions (expanded from group).
	bcast := readNewMessage(t, bobConn)
	if bcast.Type != "message.new" {
		t.Fatalf("type = %q, want message.new", bcast.Type)
	}
	d, _ := json.Marshal(bcast.D)
	var msg struct {
		Mentions []string `json:"mentions"`
	}
	json.Unmarshal(d, &msg)
	if len(msg.Mentions) == 0 {
		t.Error("expected mentions from group expansion")
	}
}

func TestWSUpgradeRejectsMismatchedOrigin(t *testing.T) {
	env := newWSTestEnv(t)
	server := env.serverForUser(t, "alice")

	// Dial with a mismatched Origin header
	dialer := websocket.Dialer{}
	header := http.Header{}
	header.Set("Origin", "http://evil.example.com")
	_, resp, err := dialer.Dial(wsURL(server), header)
	if err == nil {
		t.Fatal("expected dial to fail with mismatched origin")
	}
	if resp != nil && resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
}

func TestWSUpgradeAllowsSameOrigin(t *testing.T) {
	env := newWSTestEnv(t)
	server := env.serverForUser(t, "alice")

	// Dial with matching Origin header
	dialer := websocket.Dialer{}
	header := http.Header{}
	// server.URL is like http://127.0.0.1:PORT — extract host
	header.Set("Origin", server.URL)
	conn, _, err := dialer.Dial(wsURL(server), header)
	if err != nil {
		t.Fatalf("expected dial to succeed with same origin, got: %v", err)
	}
	conn.Close()
}

func TestWSUpgradeAllowsNoOrigin(t *testing.T) {
	env := newWSTestEnv(t)
	server := env.serverForUser(t, "alice")

	// Dial with no Origin header (non-browser client)
	dialer := websocket.Dialer{}
	conn, _, err := dialer.Dial(wsURL(server), nil)
	if err != nil {
		t.Fatalf("expected dial to succeed with no origin, got: %v", err)
	}
	conn.Close()
}

func TestWSDMListScopedToUser(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")
	connectUser(t, env, "charlie")

	// Alice opens DMs with Bob and Charlie
	wsReq(t, aliceConn, "dm_open", map[string]interface{}{
		"username": "bob",
	}, "d1")
	wsReq(t, aliceConn, "dm_open", map[string]interface{}{
		"username": "charlie",
	}, "d2")

	// Bob should only see the alice-bob DM
	resp := wsReq(t, bobConn, "dm_list", map[string]interface{}{}, "dl1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}
	d, _ := json.Marshal(resp.D)
	var result struct {
		DMs []struct {
			Channel     string `json:"channel"`
			Participant string `json:"participant"`
		} `json:"dms"`
	}
	json.Unmarshal(d, &result)
	if len(result.DMs) != 1 {
		t.Fatalf("bob should see 1 DM, got %d", len(result.DMs))
	}
	if result.DMs[0].Participant != "alice" {
		t.Errorf("participant = %q, want alice", result.DMs[0].Participant)
	}
}

func TestWSMultiDeviceBroadcast(t *testing.T) {
	env := newWSTestEnv(t)
	alice1 := connectUser(t, env, "alice")
	alice2 := connectUser(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	readBroadcastBody := func(conn *websocket.Conn) string {
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		for {
			var e wsEnvelope
			if err := conn.ReadJSON(&e); err != nil {
				t.Fatalf("read broadcast: %v", err)
			}
			if e.Type != "message.new" {
				continue
			}
			d, _ := json.Marshal(e.D)
			var p struct {
				Body string `json:"body"`
			}
			_ = json.Unmarshal(d, &p)
			return p.Body
		}
	}

	// Send from alice device 1 -> both device 1 and device 2 receive message.new
	resp := wsReq(t, alice1, "send_message", map[string]interface{}{
		"channel": "general", "body": "from phone",
	}, "m1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("send_message expected ok, got %+v", resp)
	}
	if got := readBroadcastBody(alice1); got != "from phone" {
		t.Fatalf("alice1 got %q, want from phone", got)
	}
	if got := readBroadcastBody(alice2); got != "from phone" {
		t.Fatalf("alice2 got %q, want from phone", got)
	}

	// Close device 1 -> device 2 remains connected and receives bob's message
	alice1.Close()
	time.Sleep(30 * time.Millisecond)

	resp2 := wsReq(t, bobConn, "send_message", map[string]interface{}{
		"channel": "general", "body": "from bob",
	}, "m2")
	if resp2.OK == nil || !*resp2.OK {
		t.Fatalf("bob send_message expected ok, got %+v", resp2)
	}
	if got := readBroadcastBody(alice2); got != "from bob" {
		t.Fatalf("alice2 got %q after alice1 closed, want from bob", got)
	}
}

func TestWSSetSettingAutoJoinValidation(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantSuperAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	if _, err := env.store.CreateChannel("alerts", true, nil, "channel"); err != nil {
		t.Fatal(err)
	}

	// Non-admin rejected
	resp := wsReq(t, bobConn, "set_setting", map[string]interface{}{
		"key": domain.SettingAutoJoinChannels, "value": "general:all",
	}, "s0")
	if resp.OK == nil || *resp.OK {
		t.Fatalf("expected non-admin rejection, got %+v", resp)
	}

	// Invalid level rejected
	resp = wsReq(t, aliceConn, "set_setting", map[string]interface{}{
		"key": domain.SettingAutoJoinChannels, "value": "general:loud",
	}, "s1")
	if resp.OK == nil || *resp.OK {
		t.Fatalf("expected invalid level error, got %+v", resp)
	}

	// Valid setting normalized and persisted
	resp = wsReq(t, aliceConn, "set_setting", map[string]interface{}{
		"key": domain.SettingAutoJoinChannels, "value": "general, #alerts : mentions , general:none",
	}, "s2")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("expected ok, got %+v", resp)
	}
	settings, err := ServerSettings(env.store)
	got := settings[domain.SettingAutoJoinChannels]
	if err != nil {
		t.Fatalf("get setting: %v", err)
	}
	if got != "alerts:mentions,general:all" {
		t.Fatalf("stored auto_join_channels = %q, want %q", got, "alerts:mentions,general:all")
	}
}

func TestWSChannelRenameAndBroadcast(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	bobConn := connectUser(t, env, "bob")
	carolConn := connectUser(t, env, "carol")

	// Alice creates a private channel (members: alice, bob — carol is NOT a member).
	createResp := wsReq(t, aliceConn, "channel_create", map[string]interface{}{
		"name": "agent-secret-ops", "public": false, "members": []string{"bob"},
	}, "c1")
	if createResp.OK == nil || !*createResp.OK {
		t.Fatalf("channel_create failed: %+v", createResp)
	}
	ch, err := env.store.GetChannelByName("agent-secret-ops")
	if err != nil {
		t.Fatalf("get channel: %v", err)
	}
	if ch.UUID == "" {
		t.Fatal("expected non-empty channel UUID")
	}

	// Non-admin Bob is denied channel_rename.
	denied := wsReq(t, bobConn, "channel_rename", map[string]interface{}{
		"channel": ch.Name, "name": "secret-ops",
	}, "r0")
	if denied.OK == nil || *denied.OK {
		t.Fatalf("expected non-admin rejection, got %+v", denied)
	}

	// Admin Alice renames the private channel by name and capture both her reply and broadcast.
	rawRename, _ := json.Marshal(map[string]interface{}{"channel": "agent-secret-ops", "name": "secret-ops"})
	reqBytes, _ := json.Marshal(wsRequest{Type: "channel_rename", D: rawRename, Ref: "r1"})
	if err := aliceConn.WriteMessage(websocket.TextMessage, reqBytes); err != nil {
		t.Fatalf("write channel_rename: %v", err)
	}

	var gotReply bool
	var uA, oldA, newA string
	aliceConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for !gotReply || uA == "" {
		envMsg := readWSEnvelope(t, aliceConn)
		if envMsg.Ref == "r1" {
			if envMsg.OK == nil || !*envMsg.OK {
				t.Fatalf("channel_rename failed: %+v", envMsg)
			}
			gotReply = true
		} else if envMsg.Type == "channel.renamed" {
			rawD, _ := json.Marshal(envMsg.D)
			var d struct {
				UUID    string `json:"uuid"`
				OldName string `json:"old_name"`
				NewName string `json:"new_name"`
			}
			_ = json.Unmarshal(rawD, &d)
			uA, oldA, newA = d.UUID, d.OldName, d.NewName
		}
	}
	aliceConn.SetReadDeadline(time.Time{})

	// Bob also receives channel.renamed broadcast.
	readRenamed := func(conn *websocket.Conn) (string, string, string) {
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		defer conn.SetReadDeadline(time.Time{})
		for {
			envMsg := readWSEnvelope(t, conn)
			if envMsg.Type == "channel.renamed" {
				rawD, _ := json.Marshal(envMsg.D)
				var d struct {
					UUID    string `json:"uuid"`
					OldName string `json:"old_name"`
					NewName string `json:"new_name"`
				}
				_ = json.Unmarshal(rawD, &d)
				return d.UUID, d.OldName, d.NewName
			}
		}
	}

	if uA != ch.UUID || oldA != "agent-secret-ops" || newA != "secret-ops" {
		t.Fatalf("alice got (%s, %s -> %s), want (%s, agent-secret-ops -> secret-ops)", uA, oldA, newA, ch.UUID)
	}
	uB, oldB, newB := readRenamed(bobConn)
	if uB != ch.UUID || oldB != "agent-secret-ops" || newB != "secret-ops" {
		t.Fatalf("bob got (%s, %s -> %s), want (%s, agent-secret-ops -> secret-ops)", uB, oldB, newB, ch.UUID)
	}

	// Carol is not a member of the private channel and must NOT receive channel.renamed.
	carolConn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	for {
		var raw map[string]interface{}
		if err := carolConn.ReadJSON(&raw); err != nil {
			break
		}
		if raw["type"] == "channel.renamed" {
			t.Fatalf("non-member carol received private channel.renamed broadcast: %+v", raw)
		}
	}
	carolConn.SetReadDeadline(time.Time{})

	// Alice can also rename the channel by its immutable UUID.
	byUUIDResp := wsReq(t, aliceConn, "channel_rename", map[string]interface{}{
		"channel": ch.UUID, "name": "ops",
	}, "r2")
	if byUUIDResp.OK == nil || !*byUUIDResp.OK {
		t.Fatalf("channel_rename by UUID failed: %+v", byUUIDResp)
	}
	renamedCh, err := env.store.GetChannelByUUID(ch.UUID)
	if err != nil {
		t.Fatalf("GetChannelByUUID: %v", err)
	}
	if renamedCh.ID != ch.ID || renamedCh.Name != "ops" {
		t.Fatalf("after UUID rename got id=%d name=%q, want id=%d name=ops", renamedCh.ID, renamedCh.Name, ch.ID)
	}
}

func TestWSChannelNotify(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")

	// Set to mentions on public channel #general.
	resp := wsReq(t, aliceConn, "channel_notify", map[string]interface{}{
		"channel": "general", "level": "Mentions",
	}, "n1")
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("channel_notify mentions failed: %+v", resp)
	}
	rawD, _ := json.Marshal(resp.D)
	var nr struct {
		Channel     string `json:"channel"`
		NotifyLevel string `json:"notify_level"`
	}
	_ = json.Unmarshal(rawD, &nr)
	if nr.Channel != "general" || nr.NotifyLevel != "mentions" {
		t.Fatalf("reply = %+v, want general/mentions", nr)
	}

	// Verify channel_list reflects mentions level.
	listResp := wsReq(t, aliceConn, "channel_list", map[string]interface{}{}, "cl1")
	if listResp.OK == nil || !*listResp.OK {
		t.Fatalf("channel_list failed: %+v", listResp)
	}
	listRaw, _ := json.Marshal(listResp.D)
	var lr struct {
		Channels []struct {
			Name        string `json:"name"`
			NotifyLevel string `json:"notify_level"`
		} `json:"channels"`
	}
	_ = json.Unmarshal(listRaw, &lr)
	var genLevel string
	for _, ch := range lr.Channels {
		if ch.Name == "general" {
			genLevel = ch.NotifyLevel
		}
	}
	if genLevel != "mentions" {
		t.Fatalf("channel_list general notify_level = %q, want mentions", genLevel)
	}

	// The critical flag alone keeps the level, and lists return it.
	critical := func(kind, list, name string) (level string, on bool) {
		t.Helper()
		res := wsReq(t, aliceConn, kind, map[string]interface{}{}, "l-"+kind)
		raw, _ := json.Marshal(res.D)
		var lists map[string][]struct {
			Name           string `json:"name"`
			Channel        string `json:"channel"`
			NotifyLevel    string `json:"notify_level"`
			NotifyCritical bool   `json:"notify_critical"`
		}
		if err := json.Unmarshal(raw, &lists); err != nil {
			t.Fatal(err)
		}
		for _, c := range lists[list] {
			if c.Name == name || c.Channel == name {
				return c.NotifyLevel, c.NotifyCritical
			}
		}
		t.Fatalf("%s has no %s: %s", kind, name, raw)
		return "", false
	}
	connectUser(t, env, "bob")
	dm := wsReq(t, aliceConn, "dm_open", map[string]interface{}{"username": "bob"}, "dm").D.(map[string]interface{})["channel"].(string)
	for _, c := range []struct{ kind, list, name, level string }{
		{"channel_list", "channels", "general", "mentions"},
		{"dm_list", "dms", dm, "all"},
	} {
		if level, on := critical(c.kind, c.list, c.name); level != c.level || on {
			t.Fatalf("%s before: %s %v", c.name, level, on)
		}
		r := wsReq(t, aliceConn, "channel_notify", map[string]interface{}{"channel": c.name, "notify_critical": true}, "c-"+c.kind)
		if r.OK == nil || !*r.OK {
			t.Fatalf("channel_notify notify_critical failed: %+v", r)
		}
		if level, on := critical(c.kind, c.list, c.name); level != c.level || !on {
			t.Fatalf("%s after: %s %v", c.name, level, on)
		}
	}

	// Update back to none, then all.
	for _, lvl := range []string{"none", "all"} {
		r := wsReq(t, aliceConn, "channel_notify", map[string]interface{}{
			"channel": "general", "level": lvl,
		}, "n-"+lvl)
		if r.OK == nil || !*r.OK {
			t.Fatalf("channel_notify %s failed: %+v", lvl, r)
		}
	}

	// Invalid level rejected.
	badLvl := wsReq(t, aliceConn, "channel_notify", map[string]interface{}{
		"channel": "general", "level": "loud",
	}, "n-bad")
	if badLvl.OK == nil || *badLvl.OK {
		t.Fatalf("expected invalid level error, got %+v", badLvl)
	}

	// Unknown channel rejected.
	badCh := wsReq(t, aliceConn, "channel_notify", map[string]interface{}{
		"channel": "does-not-exist", "level": "all",
	}, "n-missing")
	if badCh.OK == nil || *badCh.OK {
		t.Fatalf("expected missing channel error, got %+v", badCh)
	}
}
