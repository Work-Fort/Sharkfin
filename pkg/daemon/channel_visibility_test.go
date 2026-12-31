// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestRESTChannelVisibility(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()
	alice, err := store.UpsertIdentity("auth-alice", "alice", "Alice", "user", "admin")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("alice", "admin"))
	bob, err := store.UpsertIdentity("auth-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("bob", "user"))

	create := func(name string, public bool) int64 {
		id, err := store.CreateChannel(name, public, []string{alice.ID}, "channel")
		require.NoError(t, err)
		return id
	}
	opsID := create("ops", false)
	create("locked", false)
	oldID := create("old", false)
	_, err = store.SetChannelArchived(oldID, true, "alice")
	require.NoError(t, err)
	parentID := create("parent", false)
	childID, err := store.CreateSubChannel(parentID, "parent-child", "child", false, alice.ID, nil)
	require.NoError(t, err)

	polPath := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"groups": {"admin": ["alice"], "human": ["bob"]},
		"channels": [
			{"channel": "ops", "manage": ["group:admin"]},
			{"channel": "old", "manage": ["group:admin"]},
			{"channel": "parent*", "manage": ["group:admin"]}
		]
	}`), 0600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer polRel.Close()

	hub := NewHub(nil)
	hub.SetPolicy(polRel)
	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(polRel)
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /api/v1/channels/{channel}", rest.handleUpdateChannel)
	patch := func(user, channel, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/channels/"+channel, strings.NewReader(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "auth-" + user, Username: user, Type: map[bool]string{true: "agent", false: "user"}[user == "helper"]}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	isPublic := func(id int64) bool {
		ch, err := store.GetChannelByID(id)
		require.NoError(t, err)
		return ch.Public
	}
	dm, _, err := store.OpenDM(alice.ID, bob.ID, "bob")
	require.NoError(t, err)

	// An agent may change it by role, but no channel rule lets this one.
	_, err = store.UpsertIdentity("auth-helper", "helper", "Helper", "agent", "agent")
	require.NoError(t, err)
	require.NoError(t, store.GrantPermission("agent", "change_channel_visibility"))

	for _, tc := range []struct {
		name, user, channel, body string
		code                      int
		contains                  string
	}{
		{"role without the permission", "bob", "ops", `{"public":true}`, http.StatusForbidden, "change_channel_visibility"},
		{"policy without manage", "helper", "locked", `{"public":true}`, http.StatusForbidden, "by policy"},
		{"unknown channel", "alice", "nope", `{"public":true}`, http.StatusNotFound, "not found"},
		{"direct message", "alice", dm, `{"public":true}`, http.StatusBadRequest, "direct message"},
		{"archived", "alice", "old", `{"public":true}`, http.StatusConflict, "archived"},
		{"sub-channel of a private channel", "alice", "parent-child", `{"public":true}`, http.StatusBadRequest, "sub-channel"},
		{"name and public together", "alice", "ops", `{"name":"x","public":true}`, http.StatusBadRequest, "separate requests"},
		{"not a boolean", "alice", "ops", `{"public":"yes"}`, http.StatusBadRequest, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := patch(tc.user, tc.channel, tc.body)
			require.Equal(t, tc.code, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), tc.contains)
		})
	}
	for _, id := range []int64{opsID, oldID, childID} {
		require.False(t, isPublic(id), "refused requests change nothing")
	}

	rec := patch("alice", "ops", `{"public":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res sharkfinv1.SetChannelVisibilityResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Equal(t, "ops", res.Name)
	require.True(t, res.Public)
	require.True(t, isPublic(opsID))

	// Sub-channels keep their own visibility in both directions.
	require.Equal(t, http.StatusOK, patch("alice", "parent", `{"public":true}`).Code)
	require.False(t, isPublic(childID))
	require.Equal(t, http.StatusOK, patch("alice", "parent-child", `{"public":true}`).Code)
	require.Equal(t, http.StatusOK, patch("alice", "parent", `{"public":false}`).Code)
	require.False(t, isPublic(parentID))
	require.True(t, isPublic(childID))
}

func TestMCPChannelSetVisibility(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()
	alice, err := store.UpsertIdentity("auth-alice", "alice", "Alice", "user", "admin")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("alice", "admin"))
	id, err := store.CreateChannel("ops", false, []string{alice.ID}, "channel")
	require.NoError(t, err)

	s := &SharkfinMCP{store: store, hub: NewHub(nil)}
	ctx := context.WithValue(t.Context(), usernameKey, "alice")
	call := func(args map[string]any) *mcp.CallToolResult {
		var req mcp.CallToolRequest
		req.Params.Arguments = args
		res, err := s.handleChannelSetVisibility(ctx, req)
		require.NoError(t, err)
		return res
	}

	require.True(t, call(map[string]any{"channel": "ops"}).IsError, "public is required")
	require.False(t, call(map[string]any{"channel": "ops", "public": true}).IsError)
	ch, err := store.GetChannelByID(id)
	require.NoError(t, err)
	require.True(t, ch.Public)
}

func TestWSChannelSetVisibilityBroadcast(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	carolConn := connectUser(t, env, "carol")

	created := wsReq(t, aliceConn, "channel_create", map[string]any{"name": "ops", "public": false}, "c1")
	require.True(t, created.OK != nil && *created.OK, "%+v", created)

	readUpdated := func(conn *websocket.Conn) (string, bool) {
		t.Helper()
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
		defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
		for {
			msg := readWSEnvelope(t, conn)
			if msg.Type != "channel.updated" {
				continue
			}
			raw, _ := json.Marshal(msg.D)
			var d struct {
				Name   string `json:"name"`
				Public bool   `json:"public"`
			}
			require.NoError(t, json.Unmarshal(raw, &d))
			return d.Name, d.Public
		}
	}

	denied := wsReq(t, carolConn, "channel_set_visibility", map[string]any{"channel": "ops", "public": true}, "v0")
	require.True(t, denied.OK != nil && !*denied.OK, "%+v", denied)

	// Carol is not a member, yet hears about both changes: the channel appears
	// in, then leaves, their sidebar.
	for i, public := range []bool{true, false} {
		raw, _ := json.Marshal(map[string]any{"channel": "ops", "public": public})
		req, _ := json.Marshal(wsRequest{Type: "channel_set_visibility", D: raw, Ref: "v" + string(rune('1'+i))})
		require.NoError(t, aliceConn.WriteMessage(websocket.TextMessage, req))
		for _, conn := range []*websocket.Conn{aliceConn, carolConn} {
			name, got := readUpdated(conn)
			require.Equal(t, "ops", name)
			require.Equal(t, public, got)
		}
	}
}
