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
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestValidatePresenceState(t *testing.T) {
	for _, s := range []string{"active", "idle", "waking", "working", " working "} {
		got, _, err := ValidatePresenceState(s, "")
		require.NoError(t, err, s)
		require.Equal(t, strings.TrimSpace(s), got)
	}
	for _, s := range []string{"", "busy", "Active"} {
		_, _, err := ValidatePresenceState(s, "")
		require.Error(t, err, s)
	}
	_, wi, err := ValidatePresenceState("working", "  wi_e15decb7 ")
	require.NoError(t, err)
	require.Equal(t, "wi_e15decb7", wi)

	_, _, err = ValidatePresenceState("working", strings.Repeat("x", 129))
	require.Error(t, err)
	_, _, err = ValidatePresenceState("working", strings.Repeat("x", 128))
	require.NoError(t, err)
	for _, bad := range []string{"wi\n1", "wi\t1", "wi\x001", "wi\u00851"} {
		_, _, err = ValidatePresenceState("working", bad)
		require.Error(t, err, "%q", bad)
	}
}

// drainPresence returns the presence events currently queued on c.
func drainPresence(t *testing.T, c *WSClient) []map[string]any {
	t.Helper()
	var out []map[string]any
	for {
		select {
		case raw, ok := <-c.send:
			if !ok {
				return out
			}
			var env struct {
				Type string         `json:"type"`
				D    map[string]any `json:"d"`
			}
			require.NoError(t, json.Unmarshal(raw, &env))
			if env.Type == "presence" {
				out = append(out, env.D)
			}
		default:
			return out
		}
	}
}

func TestHubPresenceLifecycle(t *testing.T) {
	hub := NewHub(nil)
	observer := &WSClient{username: "observer", send: make(chan []byte, 64), hub: hub}
	hub.Register(observer)

	// Unknown user: offline, no state, never seen.
	snap := hub.PresenceSnapshot("agent", false)
	require.False(t, snap.Online)
	require.Empty(t, snap.State)
	require.Nil(t, snap.LastSeen)

	// A wake is requested while the agent is offline: "waking" is surfaced.
	hub.SetPresenceState("agent", PresenceStateWaking, "wi_1")
	snap = hub.PresenceSnapshot("agent", false)
	require.False(t, snap.Online)
	require.Equal(t, PresenceStateWaking, snap.State)
	require.Equal(t, "wi_1", snap.WorkItem)
	require.NotNil(t, snap.LastSeen)

	// Watcher connects: online, waking resets to idle, broadcast.
	untrack := hub.TrackWatcher("agent")
	snap = hub.PresenceSnapshot("agent", false)
	require.True(t, snap.Online)
	require.Equal(t, PresenceStateIdle, snap.State)
	require.Empty(t, snap.WorkItem)
	require.Equal(t, PresenceConnections{Watch: 1}, snap.Connections)
	evs := drainPresence(t, observer)
	require.Len(t, evs, 1)
	require.Equal(t, "online", evs[0]["status"])
	require.Equal(t, "idle", evs[0]["state"])

	// A WS connection joins: no state reset, no duplicate online broadcast.
	hub.SetPresenceState("agent", PresenceStateWorking, "wi_2")
	ws := &WSClient{username: "agent", send: make(chan []byte, 64), hub: hub}
	hub.Register(ws)
	require.Empty(t, drainPresence(t, observer))
	snap = hub.PresenceSnapshot("agent", true)
	require.Equal(t, PresenceStateWorking, snap.State)
	require.Equal(t, "wi_2", snap.WorkItem)
	require.Equal(t, PresenceConnections{WS: 1, Watch: 1, Presence: true}, snap.Connections)

	// Work item is included in presence broadcasts.
	hub.BroadcastPresence("agent", true, PresenceStateWorking, "wi_2")
	evs = drainPresence(t, observer)
	require.Len(t, evs, 1)
	require.Equal(t, "wi_2", evs[0]["work_item"])

	// WS closes but the watcher remains: still online with state kept.
	require.True(t, hub.Unregister(ws))
	require.True(t, hub.Connected("agent"))
	require.Equal(t, PresenceStateWorking, hub.GetState("agent"))

	// Last connection closes: offline broadcast, state cleared.
	untrack()
	untrack() // idempotent
	require.False(t, hub.Connected("agent"))
	require.Empty(t, hub.GetState("agent"))
	evs = drainPresence(t, observer)
	require.Len(t, evs, 1)
	require.Equal(t, "offline", evs[0]["status"])
	require.NotContains(t, evs[0], "state")
	snap = hub.PresenceSnapshot("agent", false)
	require.False(t, snap.Online)
	require.NotNil(t, snap.LastSeen)

	// "waking" survives the last disconnect.
	untrack = hub.TrackPresence("agent")
	hub.SetPresenceState("agent", PresenceStateWaking, "")
	untrack()
	require.Equal(t, PresenceStateWaking, hub.GetState("agent"))
	evs = drainPresence(t, observer)
	require.Equal(t, "offline", evs[len(evs)-1]["status"])
	require.Equal(t, "waking", evs[len(evs)-1]["state"])
}

func TestWSSetStateWorkItemAndUserList(t *testing.T) {
	env := newWSTestEnv(t)
	alice := connectUser(t, env, "alice")
	bob := connectUser(t, env, "bob")

	resp := wsReq(t, alice, "set_state", map[string]any{"state": "working", "work_item": "wi_e15decb7"}, "s1")
	require.NotNil(t, resp.OK)
	require.True(t, *resp.OK)

	// Bob sees alice's structured presence.
	var got map[string]any
	for got == nil {
		ev := readWSEnvelope(t, bob)
		if ev.Type != "presence" {
			continue
		}
		d := ev.D.(map[string]any)
		if d["username"] == "alice" && d["state"] == "working" {
			got = d
		}
	}
	require.Equal(t, "wi_e15decb7", got["work_item"])
	require.Equal(t, "online", got["status"])

	resp = wsReq(t, alice, "set_state", map[string]any{"state": "sleeping"}, "s2")
	require.NotNil(t, resp.OK)
	require.False(t, *resp.OK)
	resp = wsReq(t, alice, "set_state", map[string]any{"state": "working", "work_item": "a\nb"}, "s3")
	require.False(t, *resp.OK)

	// A watcher-only identity counts as online in user_list.
	_, err := env.store.UpsertIdentity("uuid-watcher", "watcher", "Watcher", "agent", "user")
	require.NoError(t, err)
	untrack := env.hub.TrackWatcher("watcher")
	defer untrack()

	resp = wsReq(t, bob, "user_list", map[string]any{}, "u1")
	require.True(t, *resp.OK)
	raw, _ := json.Marshal(resp.D)
	byName := map[string]*sharkfinv1.ChatUser{}
	for _, u := range decodeUserList(t, string(raw)) {
		byName[u.Username] = u
	}
	require.True(t, byName["alice"].Online)
	require.Equal(t, "working", byName["alice"].State)
	require.Equal(t, "wi_e15decb7", byName["alice"].WorkItem)
	require.NotNil(t, byName["alice"].LastSeen)
	require.True(t, byName["watcher"].Online)
	require.Equal(t, "idle", byName["watcher"].State)
}

func TestMCPSetStateWorkItem(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	_, err := store.UpsertIdentity("uuid-a", "alice", "Alice", "agent", "user")
	require.NoError(t, err)
	s := NewSharkfinMCP(store, hub, nil, "test")
	ctx := context.WithValue(t.Context(), usernameKey, "alice")

	call := func(args map[string]any) *mcp.CallToolResult {
		req := mcp.CallToolRequest{}
		req.Params.Name = "set_state"
		req.Params.Arguments = args
		res, err := s.handleSetState(ctx, req)
		require.NoError(t, err)
		return res
	}
	res := call(map[string]any{"state": "working", "work_item": "wi_9"})
	require.False(t, res.IsError)
	require.Equal(t, PresenceState{State: "working", WorkItem: "wi_9", UpdatedAt: hub.GetPresenceState("alice").UpdatedAt}, hub.GetPresenceState("alice"))
	require.True(t, call(map[string]any{"state": "busy"}).IsError)

	// user_list (MCP) reports watcher-only users as online with the work item.
	untrack := hub.TrackWatcher("alice")
	defer untrack()
	hub.SetPresenceState("alice", "working", "wi_9")
	listRes, err := s.handleUserList(ctx, mcp.CallToolRequest{})
	require.NoError(t, err)
	list := decodeUserList(t, `{"users":`+listRes.Content[0].(mcp.TextContent).Text+`}`)
	require.Len(t, list, 1)
	require.True(t, list[0].Online)
	require.Equal(t, "wi_9", list[0].WorkItem)
}

func TestRESTPresence(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	kaz, err := store.UpsertIdentity("uuid-kaz", "kazw", "Kaz", "user", "user")
	require.NoError(t, err)
	claude, err := store.UpsertIdentity("uuid-claude", "agent-sharkfin-claude", "Claude", "agent", "user")
	require.NoError(t, err)
	gone, err := store.UpsertIdentity("uuid-gone", "gone", "Gone", "agent", "user")
	require.NoError(t, err)
	_, err = store.SetIdentityDeactivated(gone.Username, true)
	require.NoError(t, err)
	_, err = store.UpsertIdentity("uuid-svc", "svc", "Svc", "service", "user")
	require.NoError(t, err)

	_, _, err = store.ClaimHandle("sharkfin", claude.ID)
	require.NoError(t, err)
	_, _, err = store.ClaimHandle("flow", claude.ID)
	require.NoError(t, err)
	_, err = store.ReleaseHandle("flow")
	require.NoError(t, err)

	presence := NewPresenceHandler(20 * time.Second)
	presence.SetHub(hub)
	rest := NewRESTHandler(store, hub, nil)
	rest.SetPresence(presence)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/presence", rest.handleListPresence)
	mux.HandleFunc("GET /api/v1/presence/{target}", rest.handleGetPresence)
	mux.HandleFunc("PUT /api/v1/me/state", rest.handleSetMyState)

	do := func(caller *domain.Identity, method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: caller.AuthID, Username: caller.Username, Type: caller.Type}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	list := func(caller *domain.Identity, target string) []*sharkfinv1.UserPresence {
		t.Helper()
		rec := do(caller, http.MethodGet, target, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var out sharkfinv1.ListUserPresenceResponse
		requireProtoAnswer(t, rec.Body.Bytes(), &out)
		return out.GetUsers()
	}
	names := func(es []*sharkfinv1.UserPresence) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.Username)
		}
		return out
	}

	// Claude is online via a watcher and sets a structured state over REST.
	untrack := hub.TrackWatcher("agent-sharkfin-claude")
	defer untrack()
	rec := do(claude, http.MethodPut, "/api/v1/me/state", `{"state":"working","work_item":"wi_e15decb7"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var me sharkfinv1.UserPresence
	requireProtoAnswer(t, rec.Body.Bytes(), &me)
	require.Equal(t, "agent-sharkfin-claude", me.Username)
	require.True(t, me.Online)
	require.Equal(t, "working", me.State)
	require.Equal(t, "wi_e15decb7", me.WorkItem)
	require.EqualValues(t, 1, me.GetConnections().GetWatch())
	require.Contains(t, rec.Body.String(), `"connections":{"ws":0,"watch":1,"presence":false}`)

	require.Equal(t, http.StatusBadRequest, do(claude, http.MethodPut, "/api/v1/me/state", `{"state":"nap"}`).Code)
	require.Equal(t, http.StatusBadRequest, do(claude, http.MethodPut, "/api/v1/me/state", `{"state":"idle","work_item":"a\u0007"}`).Code)
	require.Equal(t, http.StatusBadRequest, do(claude, http.MethodPut, "/api/v1/me/state", `nope`).Code)

	// List: deactivated identities omitted, sorted by username, filters work.
	all := list(kaz, "/api/v1/presence")
	require.Equal(t, []string{"agent-sharkfin-claude", "kazw", "svc"}, names(all))
	require.Equal(t, "wi_e15decb7", all[0].WorkItem)
	require.NotNil(t, all[0].LastSeen)
	require.Equal(t, []string{"agent-sharkfin-claude"}, names(list(kaz, "/api/v1/presence?online=true")))
	require.Equal(t, []string{"kazw", "svc"}, names(list(kaz, "/api/v1/presence?online=false")))
	require.Equal(t, []string{"svc"}, names(list(kaz, "/api/v1/presence?type=service")))
	require.Equal(t, http.StatusBadRequest, do(kaz, http.MethodGet, "/api/v1/presence?type=robot", "").Code)
	require.Equal(t, http.StatusBadRequest, do(kaz, http.MethodGet, "/api/v1/presence?online=maybe", "").Code)

	// Lookup by username, by handle (with or without @), and misses.
	get := func(target string) (int, *sharkfinv1.UserPresence) {
		rec := do(kaz, http.MethodGet, "/api/v1/presence/"+target, "")
		e := &sharkfinv1.UserPresence{}
		if rec.Code == http.StatusOK {
			requireProtoAnswer(t, rec.Body.Bytes(), e)
		}
		return rec.Code, e
	}
	code, e := get("kazw")
	require.Equal(t, http.StatusOK, code)
	require.False(t, e.Online)
	require.Empty(t, e.ResolvedHandle)
	code, e = get("sharkfin")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "agent-sharkfin-claude", e.Username)
	require.Equal(t, "sharkfin", e.ResolvedHandle)
	require.Equal(t, "working", e.State)
	code, e = get("@sharkfin")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "sharkfin", e.ResolvedHandle)
	code, _ = get("flow") // unclaimed
	require.Equal(t, http.StatusNotFound, code)
	code, _ = get("nobody")
	require.Equal(t, http.StatusNotFound, code)
	code, _ = get("gone") // deactivated
	require.Equal(t, http.StatusNotFound, code)

	// Permission gate: user_list.
	require.NoError(t, store.RevokePermission("user", "user_list"))
	// (kazw, the first identity, is auto-promoted to admin; claude is a plain user.)
	require.Equal(t, http.StatusForbidden, do(claude, http.MethodGet, "/api/v1/presence", "").Code)
	require.Equal(t, http.StatusForbidden, do(claude, http.MethodGet, "/api/v1/presence/kazw", "").Code)
}

func TestPresenceHandlerCountsTowardHub(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	_, err := store.UpsertIdentity("uuid-a", "alice", "Alice", "agent", "user")
	require.NoError(t, err)
	presence := NewPresenceHandler(20 * time.Second)
	presence.SetHub(hub)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: "uuid-a", Username: "alice", Type: "agent"})
		presence.ServeHTTP(w, r.WithContext(ctx))
	}))
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	require.NoError(t, err)

	require.Eventually(t, func() bool { return hub.Connected("alice") }, 2*time.Second, 10*time.Millisecond)
	snap := hub.PresenceSnapshot("alice", presence.IsOnline("alice"))
	require.True(t, snap.Online)
	require.True(t, snap.Connections.Presence)
	require.Equal(t, PresenceStateIdle, snap.State)

	conn.Close()
	require.Eventually(t, func() bool { return !hub.Connected("alice") }, 2*time.Second, 10*time.Millisecond)
	require.False(t, hub.PresenceSnapshot("alice", presence.IsOnline("alice")).Online)
}
