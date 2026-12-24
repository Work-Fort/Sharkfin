// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
)

// requireNoStarPush pings and checks that no channel.starred arrived first.
func requireNoStarPush(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	data, _ := json.Marshal(wsRequest{Type: "ping", Ref: "sync"})
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, data))
	for {
		env := readWSEnvelope(t, conn)
		require.NotEqual(t, "channel.starred", env.Type)
		if env.Type == "pong" {
			return
		}
	}
}

func readStarPush(t *testing.T, conn *websocket.Conn) *sharkfinv1.ChannelStar {
	t.Helper()
	for {
		env := readWSEnvelope(t, conn)
		if env.Type != "channel.starred" {
			continue
		}
		raw, _ := json.Marshal(env.D)
		var star sharkfinv1.ChannelStar
		require.NoError(t, json.Unmarshal(raw, &star))
		return &star
	}
}

func TestWSChannelStar(t *testing.T) {
	env := newWSTestEnv(t)
	alice := connectUser(t, env, "alice")
	aliceTab := connectUser(t, env, "alice")
	bob := connectUser(t, env, "bob")
	time.Sleep(30 * time.Millisecond)

	star := func(conn *websocket.Conn, channel string, starred bool) wsEnvelope {
		return wsReq(t, conn, "channel_star", map[string]any{"channel": channel, "starred": starred}, "s")
	}
	flags := func(conn *websocket.Conn, typ, key string) map[string]bool {
		resp := wsReq(t, conn, typ, map[string]any{}, "l")
		raw, _ := json.Marshal(resp.D)
		var d map[string][]struct {
			Name    string `json:"name"`
			Channel string `json:"channel"`
			Starred bool   `json:"starred"`
		}
		require.NoError(t, json.Unmarshal(raw, &d))
		out := map[string]bool{}
		for _, item := range d[key] {
			out[item.Name+item.Channel] = item.Starred
		}
		return out
	}

	resp := star(alice, "general", true)
	require.True(t, *resp.OK, "%+v", resp)
	push := readStarPush(t, aliceTab)
	require.Equal(t, "general", push.Channel)
	require.True(t, push.Starred)
	require.NotEmpty(t, push.Uuid)
	requireNoStarPush(t, bob)
	require.True(t, flags(alice, "channel_list", "channels")["general"])
	require.False(t, flags(bob, "channel_list", "channels")["general"])

	resp = wsReq(t, alice, "dm_open", map[string]any{"username": "bob"}, "d")
	dmName := resp.D.(map[string]any)["channel"].(string)
	require.True(t, *star(alice, dmName, true).OK)
	require.True(t, flags(alice, "dm_list", "dms")[dmName])
	require.False(t, flags(bob, "dm_list", "dms")[dmName])

	// Private channels and other users' DMs are off limits to non-members.
	eve := connectUser(t, env, "eve")
	aliceID, err := env.store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	_, err = env.store.CreateChannel("secret", false, []string{aliceID.ID}, "channel")
	require.NoError(t, err)
	require.False(t, *star(eve, "secret", true).OK)
	require.False(t, *star(eve, dmName, true).OK)
	require.False(t, *star(eve, "missing", true).OK)
	require.False(t, *wsReq(t, eve, "channel_star", map[string]any{"channel": "general"}, "s").OK)

	// Archived channels reject new stars but can still be unstarred.
	opsID, err := env.store.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	require.True(t, *star(alice, "ops", true).OK)
	_, err = env.store.SetChannelArchived(opsID, true, "alice")
	require.NoError(t, err)
	require.False(t, *star(bob, "ops", true).OK)
	require.True(t, *star(alice, "ops", false).OK)
}

func TestRESTChannelStar(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	rest := NewRESTHandler(store, hub, nil)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	_, err = store.UpsertIdentity("uuid-eve", "eve", "Eve", "user", "user")
	require.NoError(t, err)
	opsID, err := store.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("secret", false, []string{alice.ID}, "channel")
	require.NoError(t, err)

	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v1/channels/{channel}/star", rest.handleSetChannelStar)
	mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
	do := func(username, method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "uuid-" + username, Username: username, DisplayName: username, Type: "user"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	put := func(username, channel, body string) int {
		return do(username, http.MethodPut, "/api/v1/channels/"+channel+"/star", body).Code
	}

	require.Equal(t, http.StatusOK, put("eve", "ops", `{"starred":true}`))
	require.Contains(t, do("eve", http.MethodGet, "/api/v1/channels", "").Body.String(), `"starred":true`)
	require.NotContains(t, do("alice", http.MethodGet, "/api/v1/channels", "").Body.String(), `"starred"`)
	require.Equal(t, http.StatusBadRequest, put("eve", "ops", `{}`))
	require.Equal(t, http.StatusNotFound, put("eve", "missing", `{"starred":true}`))
	require.Equal(t, http.StatusForbidden, put("eve", "secret", `{"starred":true}`))

	_, err = store.SetChannelArchived(opsID, true, "alice")
	require.NoError(t, err)
	require.Equal(t, http.StatusConflict, put("alice", "ops", `{"starred":true}`))
	require.Equal(t, http.StatusOK, put("eve", "ops", `{"starred":false}`))
}
