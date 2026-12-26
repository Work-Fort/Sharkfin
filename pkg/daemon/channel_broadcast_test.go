// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

// broadcastEnv has root (admin) and peer on two devices each, and bob, who is
// in no channel. The policy denies outcast every channel, and lets only root
// see all teams; peer is in team core.
type broadcastEnv struct {
	t      *testing.T
	store  domain.Store
	hub    *Hub
	idents map[string]*domain.Identity
	conns  map[string][]*WSClient
	rest   *http.ServeMux
	ws     *WSHandler
	mcp    *SharkfinMCP
}

func newBroadcastEnv(t *testing.T) *broadcastEnv {
	t.Helper()
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	hive := teamstest.New(t)
	hive.SetTeams(coreTeam(agentMember("peer", false)))
	dir, err := teams.New(store, hive.Config)
	require.NoError(t, err)
	require.NoError(t, dir.Poll(t.Context()))

	raw := []byte(`{
		"groups": {"admin": ["root"], "staff": ["root", "peer", "bob"]},
		"directory": {"read": ["root"]},
		"channels": [{"channel": "*", "read": ["group:staff"], "write": ["group:staff"], "manage": ["root"]}]
	}`)
	pol, err := policy.Parse(raw)
	require.NoError(t, err)
	rel := policy.NewDynamicReloader(pol, raw)
	rel.SetTeams(dir)

	hub := NewHub(nil)
	hub.SetPolicy(rel)
	hub.SetTeams(dir)
	e := &broadcastEnv{t: t, store: store, hub: hub, idents: map[string]*domain.Identity{}, conns: map[string][]*WSClient{}}
	for _, name := range []string{"root", "peer", "bob", "outcast"} {
		role, devices := "user", 1
		if name == "root" {
			role = "admin"
		}
		if name == "root" || name == "peer" {
			devices = 2
		}
		ident, err := store.UpsertIdentity("mtls:"+name, name, name, "user", role)
		require.NoError(t, err)
		require.NoError(t, store.SetUserRole(name, role))
		e.idents[name] = ident
		for range devices {
			c := &WSClient{username: name, identityID: ident.ID, authIdentity: e.auth(name), send: make(chan []byte, 64), hub: hub}
			hub.Register(c)
			t.Cleanup(func() { hub.Unregister(c) })
			e.conns[name] = append(e.conns[name], c)
		}
	}

	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(rel)
	rest.SetTeams(dir)
	e.rest = http.NewServeMux()
	e.rest.HandleFunc("POST /api/v1/channels", rest.handleCreateChannel)
	e.rest.HandleFunc("POST /api/v1/channels/{channel}/join", rest.handleJoinChannel)
	e.ws = &WSHandler{store: store, hub: hub, policy: rel, teams: dir}
	e.mcp = &SharkfinMCP{store: store, hub: hub, policy: rel, teams: dir}
	return e
}

func (e *broadcastEnv) auth(name string) auth.Identity {
	return auth.Identity{ID: "mtls:" + name, Username: name, DisplayName: name, Type: "user"}
}

// events empties each device's queue and returns its channel.updated events.
func (e *broadcastEnv) events() map[string][][]*sharkfinv1.ChannelUpdated {
	e.t.Helper()
	got := map[string][][]*sharkfinv1.ChannelUpdated{}
	for name, conns := range e.conns {
		for _, c := range conns {
			list := []*sharkfinv1.ChannelUpdated{}
			for len(c.send) > 0 {
				var env struct {
					Type string          `json:"type"`
					D    json.RawMessage `json:"d"`
				}
				require.NoError(e.t, json.Unmarshal(<-c.send, &env))
				if env.Type != domain.EventChannelUpdated {
					continue
				}
				ev := &sharkfinv1.ChannelUpdated{}
				_, err := decodeSocketRequest(env.D, ev)
				require.NoError(e.t, err)
				list = append(list, ev)
			}
			got[name] = append(got[name], list)
		}
	}
	return got
}

// requireReached checks that each device of the named users, and nobody
// else's, got one channel.updated for the channel. It returns them by user.
func (e *broadcastEnv) requireReached(channel string, users ...string) map[string]*sharkfinv1.ChannelUpdated {
	e.t.Helper()
	want := map[string]bool{}
	for _, u := range users {
		want[u] = true
	}
	out := map[string]*sharkfinv1.ChannelUpdated{}
	for name, devices := range e.events() {
		for i, list := range devices {
			if !want[name] {
				require.Empty(e.t, list, "%s device %d", name, i)
				continue
			}
			require.Len(e.t, list, 1, "%s device %d", name, i)
			require.Equal(e.t, channel, list[0].GetName())
			require.NotEmpty(e.t, list[0].GetUuid())
			out[name] = list[0]
		}
	}
	return out
}

func (e *broadcastEnv) callREST(user, path string, args map[string]any) {
	e.t.Helper()
	body, err := json.Marshal(args)
	require.NoError(e.t, err)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), e.auth(user)))
	rec := httptest.NewRecorder()
	e.rest.ServeHTTP(rec, req)
	require.Less(e.t, rec.Code, 300, rec.Body.String())
}

func (e *broadcastEnv) callWS(call func(reply chan<- []byte, raw json.RawMessage), args map[string]any) {
	e.t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(e.t, err)
	reply := make(chan []byte, 1)
	call(reply, raw)
	var env wsEnvelope
	require.NoError(e.t, json.Unmarshal(<-reply, &env))
	require.True(e.t, env.OK != nil && *env.OK, "%+v", env)
}

func (e *broadcastEnv) callMCP(user string, call func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error), args map[string]any) {
	e.t.Helper()
	ctx := context.WithValue(e.t.Context(), usernameKey, user)
	ctx = context.WithValue(ctx, callerKey, e.auth(user))
	var req mcp.CallToolRequest
	req.Params.Arguments = args
	res, err := call(ctx, req)
	require.NoError(e.t, err)
	require.False(e.t, res.IsError, "%+v", res.Content)
}

// creators creates a channel as root over each transport.
func (e *broadcastEnv) creators() map[string]func(args map[string]any) {
	return map[string]func(args map[string]any){
		"rest": func(args map[string]any) { e.callREST("root", "/api/v1/channels", args) },
		"ws": func(args map[string]any) {
			e.callWS(func(reply chan<- []byte, raw json.RawMessage) {
				e.ws.handleWSChannelCreate(reply, "r", raw, e.auth("root"), "root", e.idents["root"].ID)
			}, args)
		},
		"mcp": func(args map[string]any) { e.callMCP("root", e.mcp.handleChannelCreate, args) },
	}
}

func TestChannelCreateBroadcast(t *testing.T) {
	for _, transport := range []string{"rest", "ws", "mcp"} {
		t.Run(transport, func(t *testing.T) {
			e := newBroadcastEnv(t)
			create := e.creators()[transport]
			e.events()

			create(map[string]any{"name": "news", "public": true})
			for _, ev := range e.requireReached("news", "root", "peer", "bob") {
				require.True(t, ev.GetPublic())
			}

			create(map[string]any{"name": "secret", "public": false})
			e.requireReached("secret", "root")
			create(map[string]any{"name": "duo", "public": false, "members": []string{"peer"}})
			for _, ev := range e.requireReached("duo", "root", "peer") {
				require.False(t, ev.GetPublic())
			}

			parent, err := e.store.GetChannelByName("news")
			require.NoError(t, err)
			create(map[string]any{"name": "desk", "public": true, "parent": "news"})
			for _, ev := range e.requireReached("news-desk", "root", "peer", "bob") {
				require.Equal(t, parent.ID, ev.GetParentId())
				require.Equal(t, parent.UUID, ev.GetParentUuid())
				require.Equal(t, "news", ev.GetParentName())
			}

			create(map[string]any{"name": "core-room", "public": true, "display_name": "Core Room", "team": "core"})
			got := e.requireReached("core-room", "root", "peer", "bob")
			for name, ev := range got {
				require.Equal(t, "Core Room", ev.GetDisplayName(), name)
			}
			require.Equal(t, "core", got["root"].GetTeam().GetSlug())
			require.Equal(t, "core", got["peer"].GetTeam().GetSlug())
			require.Nil(t, got["bob"].GetTeam(), "bob may not see the team")
		})
	}
}

func TestChannelInviteBroadcast(t *testing.T) {
	e := newBroadcastEnv(t)
	for transport, invite := range map[string]func(args map[string]any){
		"ws": func(args map[string]any) {
			e.callWS(func(reply chan<- []byte, raw json.RawMessage) {
				e.ws.handleWSChannelInvite(reply, "r", raw, e.auth("root"), e.idents["root"].ID)
			}, args)
		},
		"mcp": func(args map[string]any) { e.callMCP("root", e.mcp.handleChannelInvite, args) },
	} {
		t.Run(transport, func(t *testing.T) {
			name := "private-" + transport
			_, err := e.store.CreateChannel(name, false, []string{e.idents["root"].ID}, "channel")
			require.NoError(t, err)
			e.events()
			invite(map[string]any{"channel": name, "username": "peer"})
			e.requireReached(name, "peer")
			// Membership does not get around a policy that denies reading.
			invite(map[string]any{"channel": name, "username": "outcast"})
			e.requireReached(name)
		})
	}
}

func TestChannelJoinBroadcast(t *testing.T) {
	e := newBroadcastEnv(t)
	for transport, join := range map[string]func(channel string){
		"rest": func(channel string) { e.callREST("peer", "/api/v1/channels/"+channel+"/join", nil) },
		"ws": func(channel string) {
			e.callWS(func(reply chan<- []byte, raw json.RawMessage) {
				e.ws.handleWSChannelJoin(reply, "r", raw, e.auth("peer"), e.idents["peer"].ID)
			}, map[string]any{"channel": channel})
		},
		"mcp": func(channel string) {
			e.callMCP("peer", e.mcp.handleChannelJoin, map[string]any{"channel": channel})
		},
	} {
		t.Run(transport, func(t *testing.T) {
			name := "open-" + transport
			_, err := e.store.CreateChannel(name, true, []string{e.idents["root"].ID}, "channel")
			require.NoError(t, err)
			e.events()
			join(name)
			e.requireReached(name, "peer")
		})
	}
}

func TestAlertmanagerChannelBroadcast(t *testing.T) {
	e := newBroadcastEnv(t)
	h := newAlertmanagerWebhookHandler(e.store, e.hub, "s", "alerts")
	post := func() {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"status":"firing","alerts":[]}`))
		req.Header.Set("Authorization", "Bearer s")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}
	e.events()
	post()
	e.requireReached("alerts", "root", "peer", "bob")
	post()
	e.requireReached("alerts")
}
