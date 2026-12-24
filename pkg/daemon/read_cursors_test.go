// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
)

func TestRESTReadCursorsAndMarkReadBroadcast(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()

	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "admin")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	agent, err := store.UpsertIdentity("uuid-agent-ops", "agent-ops", "Agent Ops", "agent", "agent")
	require.NoError(t, err)

	chID, err := store.CreateChannel("ops", true, []string{alice.ID, bob.ID, agent.ID}, "channel")
	require.NoError(t, err)
	ch, err := store.GetChannelByID(chID)
	require.NoError(t, err)

	m1, _, err := store.SendMessage(ch.ID, agent.ID, "first update", nil, nil, nil)
	require.NoError(t, err)
	m2, _, err := store.SendMessage(ch.ID, agent.ID, "second update", nil, nil, nil)
	require.NoError(t, err)

	hub := NewHub(nil)
	presence := NewPresenceHandler(20 * time.Second)
	wh := NewWSHandler(store, hub, presence, 20*time.Second, "test")

	// Connect agent over WS to observe live read_cursor.updated broadcast.
	agentSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{
			ID: "uuid-agent-ops", Username: "agent-ops", DisplayName: "Agent Ops", Type: "agent",
		})
		wh.ServeHTTP(w, r.WithContext(ctx))
	}))
	defer agentSrv.Close()

	agentConn, _, err := websocket.DefaultDialer.Dial(wsURL(agentSrv), nil)
	require.NoError(t, err)
	defer agentConn.Close()
	time.Sleep(30 * time.Millisecond)

	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels/{channel}/read-cursors", rest.handleGetReadCursors)
	mux.HandleFunc("POST /api/v1/channels/{channel}/read", rest.handleMarkRead)

	// Bob marks message 1 read via REST POST /read.
	bobReq := httptest.NewRequest(http.MethodPost, "/api/v1/channels/"+ch.Name+"/read",
		bytes.NewReader([]byte(`{"message_id":`+jsonInt(m1)+`}`)))
	bobReq = bobReq.WithContext(auth.ContextWithIdentity(bobReq.Context(), auth.Identity{
		ID: "uuid-bob", Username: "bob", DisplayName: "Bob", Type: "user",
	}))
	bobRec := httptest.NewRecorder()
	mux.ServeHTTP(bobRec, bobReq)
	require.Equal(t, http.StatusOK, bobRec.Code, bobRec.Body.String())

	// Agent receives read_cursor.updated broadcast for bob.
	var gotEv map[string]any
	agentConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		var raw map[string]any
		require.NoError(t, agentConn.ReadJSON(&raw))
		if raw["type"] == "read_cursor.updated" {
			gotEv = raw
			break
		}
	}
	agentConn.SetReadDeadline(time.Time{})
	d := gotEv["d"].(map[string]any)
	require.Equal(t, "ops", d["channel"])
	require.Equal(t, ch.UUID, d["channel_uuid"])
	require.Equal(t, "bob", d["username"])
	require.Equal(t, float64(m1), d["last_read_message_id"])

	// Agent queries REST GET /read-cursors (even using UUID) and sees latest_message_id=m2 and bob=m1.
	agentReq := httptest.NewRequest(http.MethodGet, "/api/v1/channels/"+ch.UUID+"/read-cursors", nil)
	agentReq = agentReq.WithContext(auth.ContextWithIdentity(agentReq.Context(), auth.Identity{
		ID: "uuid-agent-ops", Username: "agent-ops", DisplayName: "Agent Ops", Type: "agent",
	}))
	agentRec := httptest.NewRecorder()
	mux.ServeHTTP(agentRec, agentReq)
	require.Equal(t, http.StatusOK, agentRec.Code, agentRec.Body.String())

	var cursorsResp sharkfinv1.ListReadCursorsResponse
	require.NoError(t, json.Unmarshal(agentRec.Body.Bytes(), &cursorsResp))
	require.Equal(t, "ops", cursorsResp.Channel)
	require.Equal(t, m2, cursorsResp.LatestMessageId)
	require.Len(t, cursorsResp.Cursors, 1)
	require.Equal(t, "bob", cursorsResp.Cursors[0].Username)
	require.Equal(t, m1, cursorsResp.Cursors[0].LastReadMessageId)
	require.NotEmpty(t, cursorsResp.Cursors[0].UpdatedAt)
}

func TestWSAndMCPReadCursors(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	bobConn := connectUser(t, env, "bob")

	ch, err := env.store.GetChannelByName("general")
	require.NoError(t, err)
	aliceIdent, err := env.store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	bobIdent, err := env.store.GetIdentityByUsername("bob")
	require.NoError(t, err)

	m1, _, err := env.store.SendMessage(ch.ID, aliceIdent.ID, "ping bob", nil, nil, nil)
	require.NoError(t, err)

	// Bob marks general read over WS -> Alice receives read_cursor.updated.
	resp := wsReq(t, bobConn, "mark_read", map[string]any{"channel": "general", "message_id": m1}, "mr1")
	require.NotNil(t, resp.OK)
	require.True(t, *resp.OK)

	aliceConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		envMsg := readWSEnvelope(t, aliceConn)
		if envMsg.Type == "read_cursor.updated" {
			break
		}
	}
	aliceConn.SetReadDeadline(time.Time{})

	// Alice queries read_cursors over WS.
	rcResp := wsReq(t, aliceConn, "read_cursors", map[string]any{"channel": "general"}, "rc1")
	require.NotNil(t, rcResp.OK)
	require.True(t, *rcResp.OK)
	rawBytes, _ := json.Marshal(rcResp.D)
	var parsed sharkfinv1.ListReadCursorsResponse
	require.NoError(t, json.Unmarshal(rawBytes, &parsed))
	require.Equal(t, m1, parsed.LatestMessageId)
	require.Len(t, parsed.Cursors, 1)
	require.Equal(t, bobIdent.Username, parsed.Cursors[0].Username)
	require.Equal(t, m1, parsed.Cursors[0].LastReadMessageId)

	// MCP read_cursors returns the same data cleanly.
	s := NewSharkfinMCP(env.store, env.hub, env.presence, "test")
	ctx := context.WithValue(t.Context(), usernameKey, "alice")
	ctx = context.WithValue(ctx, callerKey, auth.Identity{ID: "uuid-alice", Username: "alice", Type: "user"})
	req := mcp.CallToolRequest{}
	req.Params.Name = "read_cursors"
	req.Params.Arguments = map[string]any{"channel": "general"}
	toolRes, err := s.handleReadCursors(ctx, req)
	require.NoError(t, err)
	require.False(t, toolRes.IsError)
	text := toolRes.Content[0].(mcp.TextContent).Text
	require.Contains(t, text, `"username":"bob"`)
	require.Contains(t, text, `"last_read_message_id":`+jsonInt(m1))
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestReadCursorSyncAcrossSessionsOfSameIdentity guards the server side of
// multi-device unread sync (#sharkfin#2181): when one session of an identity
// marks channels read, every other /ws session of that identity receives
// read_cursor.updated, and a dismiss-enabled /notifications/subscribe stream
// receives NotificationDismissed, for each channel.
func TestReadCursorSyncAcrossSessionsOfSameIdentity(t *testing.T) {
	store, _, wh := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)

	latest := map[string]int64{}
	uuids := map[string]string{}
	for _, name := range []string{"sync-x", "sync-y"} {
		chID, err := store.CreateChannel(name, true, []string{alice.ID, bob.ID}, "channel")
		require.NoError(t, err)
		ch, err := store.GetChannelByID(chID)
		require.NoError(t, err)
		uuids[name] = ch.UUID
		for _, body := range []string{"one", "two"} {
			id, _, err := store.SendMessage(chID, bob.ID, body+" in "+name, nil, nil, nil)
			require.NoError(t, err)
			latest[name] = id
		}
	}

	asAlice := func(next http.HandlerFunc) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{
				ID: "uuid-alice", Username: "alice", DisplayName: "Alice", Type: "user",
			})
			next(w, r.WithContext(ctx))
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	wsSrv := asAlice(wh.ServeHTTP)
	notifSrv := asAlice(wh.handleNotificationSubscribe)

	dial := func(url string) *websocket.Conn {
		conn, _, err := websocket.DefaultDialer.Dial(url, nil)
		require.NoError(t, err)
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	connA := dial(wsURL(wsSrv))
	connB := dial(wsURL(wsSrv))
	notif := dial("ws" + strings.TrimPrefix(notifSrv.URL, "http") + "?dismiss=true")
	time.Sleep(50 * time.Millisecond)

	// Session A marks both channels read.
	for i, name := range []string{"sync-x", "sync-y"} {
		resp := wsReq(t, connA, "mark_read", map[string]any{"channel": name}, "sync-mr-"+jsonInt(int64(i)))
		require.NotNil(t, resp.OK)
		require.True(t, *resp.OK, "mark_read %s: %v", name, resp.D)
	}

	// Session B receives read_cursor.updated for both channels.
	gotCursor := map[string]int64{}
	deadline := time.Now().Add(3 * time.Second)
	for len(gotCursor) < 2 {
		connB.SetReadDeadline(deadline)
		var raw map[string]any
		require.NoError(t, connB.ReadJSON(&raw), "session B missed read_cursor.updated (got %v)", gotCursor)
		if raw["type"] != "read_cursor.updated" {
			continue
		}
		d := raw["d"].(map[string]any)
		require.Equal(t, "alice", d["username"])
		gotCursor[d["channel"].(string)] = int64(d["last_read_message_id"].(float64))
	}
	require.Equal(t, latest, gotCursor)

	// The dismiss-enabled notification stream receives NotificationDismissed for both.
	gotDismiss := map[string]dismissPayload{}
	for len(gotDismiss) < 2 {
		notif.SetReadDeadline(deadline)
		d := readDismiss(t, notif)
		gotDismiss[d.Channel] = d
	}
	for name, d := range gotDismiss {
		require.Equal(t, "dismiss", d.Type)
		require.Equal(t, uuids[name], d.ChannelUUID)
		require.Equal(t, latest[name], d.UpToID)
	}
}
