// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Joining or being invited, over any transport, starts at the level the new
// member chose for new channels.
func TestJoinsUseDefaultNotifyLevel(t *testing.T) {
	env := newWSTestEnv(t)
	ids := membershipFixture(t, env.store)
	hub := NewHub(nil)
	rest := NewRESTHandler(env.store, hub, nil)
	srv := NewSharkfinMCP(env.store, hub, nil, "test")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/join", rest.handleJoinChannel)
	mux.HandleFunc("PUT /api/v1/me/notification-preferences", rest.handlePutMyNotificationPreferences)

	do := func(user, method, path, body string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
			ID: "uuid-" + user, Username: user, DisplayName: user, Type: "user",
		}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}
	callMCP := func(user string, handle func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error), args map[string]any) {
		t.Helper()
		req := mcp.CallToolRequest{}
		req.Params.Arguments = args
		ctx := context.WithValue(t.Context(), usernameKey, user)
		ctx = context.WithValue(ctx, callerKey, auth.Identity{ID: "uuid-" + user, Username: user, Type: "user"})
		res, err := handle(ctx, req)
		require.NoError(t, err)
		require.False(t, res.IsError, fmt.Sprint(res.Content))
	}
	grantAdmin(t, env, "alice")
	alice, eveConn := connectUser(t, env, "alice"), connectUser(t, env, "eve")
	callWS := func(conn string, typ string, args map[string]any) {
		t.Helper()
		c := eveConn
		if conn == "alice" {
			c = alice
		}
		res := wsReq(t, c, typ, args, typ+fmt.Sprint(args["channel"]))
		require.True(t, res.OK != nil && *res.OK, fmt.Sprint(res.D))
	}

	eve, err := env.store.GetIdentityByUsername("eve")
	require.NoError(t, err)
	owner, err := env.store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	enter := map[string]func(ch string){
		"REST join": func(ch string) { do("eve", http.MethodPost, "/api/v1/channels/"+ch+"/join", "") },
		"WS join":   func(ch string) { callWS("eve", "channel_join", map[string]any{"channel": ch}) },
		"WS invite": func(ch string) { callWS("alice", "channel_invite", map[string]any{"channel": ch, "username": "eve"}) },
		"MCP join":  func(ch string) { callMCP("eve", srv.handleChannelJoin, map[string]any{"channel": ch}) },
		"MCP invite": func(ch string) {
			callMCP("alice", srv.handleChannelInvite, map[string]any{"channel": ch, "username": "eve"})
		},
	}
	n := 0
	for _, want := range []string{"", domain.NotifyAll, domain.NotifyNone, domain.NotifyMentions} {
		if want != "" {
			do("eve", http.MethodPut, "/api/v1/me/notification-preferences", `{"default_channel_notify_level":"`+want+`"}`)
		} else {
			want = domain.NotifyMentions // never chosen
		}
		for how, join := range enter {
			n++
			name := fmt.Sprintf("room-%d", n)
			id, err := env.store.CreateChannel(name, true, []string{owner.ID}, "channel")
			require.NoError(t, err)
			join(name)
			member, level, err := env.store.GetChannelNotifyLevel(id, eve.ID)
			require.NoError(t, err)
			require.True(t, member, how)
			require.Equal(t, want, level, how)
		}
	}
	// None of that touched a DM.
	_, level, err := env.store.GetChannelNotifyLevel(ids["dm-alice-bob"], owner.ID)
	require.NoError(t, err)
	require.Equal(t, domain.NotifyAll, level)
}

// An administrator's default channels keep the level set for the channel,
// whatever the person chose for channels they join.
func TestDefaultChannelsIgnorePersonalDefaultLevel(t *testing.T) {
	store := defaultChannelStore(t)
	levels := map[string]string{"loud": domain.NotifyAll, "calm": domain.NotifyMentions, "hushed": domain.NotifyNone}
	ids := map[string]int64{}
	for name, level := range levels {
		id, err := store.CreateChannel(name, true, nil, "channel")
		require.NoError(t, err)
		require.NoError(t, store.SetChannelDefault(id, level))
		ids[name] = id
	}
	for _, personal := range []string{domain.NotifyAll, domain.NotifyMentions, domain.NotifyNone} {
		who := "new-" + personal
		// The account exists, with its preference, before it first connects.
		ident, err := store.UpsertIdentity("sub-"+who, who, who, "user", "user")
		require.NoError(t, err)
		prefs := domain.DefaultNotificationPreferences()
		prefs.DefaultChannelNotifyLevel = personal
		require.NoError(t, store.SetNotificationPreferences(ident.ID, prefs))
		connect(t, store, who)
		for name, want := range levels {
			member, got, err := store.GetChannelNotifyLevel(ids[name], ident.ID)
			require.NoError(t, err)
			require.True(t, member, name)
			require.Equal(t, want, got, name)
		}
	}
}
