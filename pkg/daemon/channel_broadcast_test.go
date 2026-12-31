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

// broadcastEnv has root (admin), peer and chief (super_admin) on two devices
// each. chief, deputy (a delegated admin) and bob are in no channel. builder is
// an agent. The policy denies outcast every channel; peer is in team core, and
// of the others only root and chief may see all teams.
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
		"groups": {"super_admin": ["chief"], "admin": ["root", "deputy"], "staff": ["root", "peer", "bob", "deputy", "builder"]},
		"directory": {"read": ["root", "chief"]},
		"channels": [{"channel": "*", "read": ["group:staff"], "write": ["group:staff"], "manage": ["root", "builder"]}]
	}`)
	pol, err := policy.Parse(raw)
	require.NoError(t, err)
	rel := policy.NewDynamicReloader(pol, raw)
	rel.SetTeams(dir)

	hub := NewHub(nil)
	hub.SetPolicy(rel)
	hub.SetTeams(dir)
	e := &broadcastEnv{t: t, store: store, hub: hub, idents: map[string]*domain.Identity{}, conns: map[string][]*WSClient{}}
	for _, name := range []string{"root", "peer", "chief", "deputy", "bob", "builder", "outcast"} {
		role, devices := domain.RoleUser, 1
		switch name {
		case "root", "deputy":
			role = domain.RoleAdmin
		case "chief":
			role = domain.RoleSuperAdmin
		case "builder":
			role = domain.RoleAgent
		}
		if name == "root" || name == "peer" || name == "chief" {
			devices = 2
		}
		ident, err := store.UpsertIdentity("mtls:"+name, name, name, e.auth(name).Type, role)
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
	kind := "user"
	if name == "builder" {
		kind = "agent"
	}
	return auth.Identity{ID: "mtls:" + name, Username: name, DisplayName: name, Type: kind}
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

// creators creates a channel as the user over each transport.
func (e *broadcastEnv) creators(user string) map[string]func(args map[string]any) {
	return map[string]func(args map[string]any){
		"rest": func(args map[string]any) { e.callREST(user, "/api/v1/channels", args) },
		"ws": func(args map[string]any) {
			e.callWS(func(reply chan<- []byte, raw json.RawMessage) {
				e.ws.handleWSChannelCreate(reply, "r", raw, e.auth(user), user, e.idents[user].ID)
			}, args)
		},
		"mcp": func(args map[string]any) { e.callMCP(user, e.mcp.handleChannelCreate, args) },
	}
}

// readers are the users the policy lets read every public channel.
var readers = []string{"root", "peer", "chief", "deputy", "bob", "builder"}

func TestChannelCreateBroadcast(t *testing.T) {
	for _, transport := range []string{"rest", "ws", "mcp"} {
		t.Run(transport, func(t *testing.T) {
			e := newBroadcastEnv(t)
			create := e.creators("root")[transport]
			e.events()

			create(map[string]any{"name": "news", "public": true})
			for _, ev := range e.requireReached("news", readers...) {
				require.True(t, ev.GetPublic())
			}

			// Without "public", a top-level channel is public.
			create(map[string]any{"name": "plain"})
			for _, ev := range e.requireReached("plain", readers...) {
				require.True(t, ev.GetPublic())
			}

			// A private channel reaches admins and super admins too, but not other non-members.
			create(map[string]any{"name": "secret", "public": false})
			e.requireReached("secret", "root", "chief", "deputy")
			create(map[string]any{"name": "duo", "public": false, "members": []string{"peer"}})
			for _, ev := range e.requireReached("duo", "root", "peer", "chief", "deputy") {
				require.False(t, ev.GetPublic())
			}

			parent, err := e.store.GetChannelByName("news")
			require.NoError(t, err)
			create(map[string]any{"name": "desk", "public": true, "parent": "news"})
			for _, ev := range e.requireReached("news-desk", readers...) {
				require.Equal(t, parent.ID, ev.GetParentId())
				require.Equal(t, parent.UUID, ev.GetParentUuid())
				require.Equal(t, "news", ev.GetParentName())
			}

			create(map[string]any{"name": "core-room", "public": true, "display_name": "Core Room", "team": "core"})
			got := e.requireReached("core-room", readers...)
			for name, ev := range got {
				require.Equal(t, "Core Room", ev.GetDisplayName(), name)
			}
			require.Equal(t, "core", got["root"].GetTeam().GetSlug())
			require.Equal(t, "core", got["peer"].GetTeam().GetSlug())
			require.Nil(t, got["bob"].GetTeam(), "bob may not see the team")

			// One an agent makes, and a private sub-channel of it.
			create = e.creators("builder")[transport]
			create(map[string]any{"name": "lab", "public": false})
			for _, ev := range e.requireReached("lab", "builder", "chief", "root", "deputy") {
				require.False(t, ev.GetPublic())
			}
			create(map[string]any{"name": "bench", "parent": "lab"})
			for _, ev := range e.requireReached("lab-bench", "builder", "chief", "root", "deputy") {
				require.False(t, ev.GetPublic())
				require.Equal(t, "lab", ev.GetParentName())
			}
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
	e.requireReached("alerts", readers...)
	post()
	e.requireReached("alerts")
}
