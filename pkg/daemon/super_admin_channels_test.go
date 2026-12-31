// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// holder has every channel rule there is, but isn't an admin.
const superChannelsPolicy = `{
	"groups": {"super_admin": ["root"], "admin": ["adele"], "human": ["bob", "holder"], "agents": ["builder"]},
	"channels": [
		{"channel": "*", "read": ["group:admin", "holder", "builder"], "write": ["group:admin", "holder", "builder"], "manage": ["group:admin", "holder", "builder"]}
	]
}`

// superChannelsEnv serves one store over REST, WebSocket and MCP. root is a
// super admin, adele an admin, bob an ordinary user and builder an agent.
type superChannelsEnv struct {
	t     *testing.T
	store domain.Store
	rel   *policy.Reloader
	ws    *WSHandler
	mcp   *SharkfinMCP
	mux   *http.ServeMux
	media *MediaService
	ids   map[string]string
}

// superChannelsModes runs a test on SQLite and, when SHARKFIN_DB names one, on
// Postgres: without a policy, with one, and with its rules activated.
func superChannelsModes(t *testing.T, run func(t *testing.T, e *superChannelsEnv)) {
	backends := map[string]func(t *testing.T) string{
		"sqlite": func(t *testing.T) string { return t.TempDir() + "/sharkfin.db" },
		"postgres": func(t *testing.T) string {
			dsn := os.Getenv("SHARKFIN_DB")
			if !strings.HasPrefix(dsn, "postgres") {
				t.Skip("SHARKFIN_DB is not a Postgres DSN")
			}
			return postgresSchema(t, dsn)
		},
	}
	for backend, dsn := range backends {
		for _, mode := range []string{"no policy", "active policy", "activated rules"} {
			t.Run(backend+"/"+mode, func(t *testing.T) {
				store, err := infra.Open(dsn(t))
				require.NoError(t, err)
				t.Cleanup(func() { store.Close() })
				run(t, newSuperChannelsEnv(t, store, mode))
			})
		}
	}
}

func newSuperChannelsEnv(t *testing.T, store domain.Store, mode string) *superChannelsEnv {
	e := &superChannelsEnv{t: t, store: store, rel: policy.NewDynamicReloader(nil, nil), mux: http.NewServeMux(), ids: map[string]string{}}
	for _, who := range [][3]string{
		{"root", "user", domain.RoleSuperAdmin}, {"adele", "user", domain.RoleAdmin},
		{"holder", "user", domain.RoleUser}, {"bob", "user", domain.RoleUser}, {"builder", "agent", domain.RoleAgent},
	} {
		ident, err := store.UpsertIdentity("uuid-"+who[0], who[0], who[0], who[1], who[2])
		require.NoError(t, err)
		require.NoError(t, store.SetUserRole(who[0], who[2]))
		e.ids[who[0]] = ident.ID
	}
	require.NoError(t, store.GrantPermission(domain.RoleAgent, "create_channel"))

	hub := NewHub(domain.NewEventBus())
	e.ws = NewWSHandler(store, hub, NewPresenceHandler(20*time.Second), 20*time.Second, "test")
	e.mcp = NewSharkfinMCP(store, hub, nil, "test")
	rest := NewRESTHandler(store, hub, nil)
	blobs, err := media.NewFSStore(t.TempDir())
	require.NoError(t, err)
	m, err := NewMediaService(store, MediaConfig{Store: blobs, TempDir: t.TempDir()})
	require.NoError(t, err)
	hub.SetMedia(m)
	rest.SetMedia(m)
	e.media = m
	if mode != "no policy" {
		pol, err := policy.Parse([]byte(superChannelsPolicy))
		require.NoError(t, err)
		_, err = store.SavePolicyRevision(superChannelsPolicy, "root", "")
		require.NoError(t, err)
		e.rel.SetPolicy(pol, []byte(superChannelsPolicy))
	}
	hub.SetPolicy(e.rel)
	e.ws.SetPolicy(e.rel)
	e.mcp.SetPolicy(e.rel)
	rest.SetPolicy(e.rel)
	for route, fn := range map[string]http.HandlerFunc{
		"GET /api/v1/channels":                         rest.handleListChannels,
		"POST /api/v1/channels":                        rest.handleCreateChannel,
		"GET /api/v1/channels/{channel}":               rest.handleGetChannel,
		"POST /api/v1/channels/{channel}/join":         rest.handleJoinChannel,
		"POST /api/v1/channels/{channel}/read":         rest.handleMarkRead,
		"GET /api/v1/channels/{channel}/read-cursors":  rest.handleGetReadCursors,
		"GET /api/v1/channels/{channel}/messages":      rest.handleListMessages,
		"POST /api/v1/channels/{channel}/messages":     rest.handleSendMessage,
		"POST /api/v1/channels/{channel}/attachments":  rest.handleUploadAttachment,
		"POST /api/v1/attachments/urls":                rest.handleAttachmentURLs,
		"PUT /api/v1/admin/identities/{username}/role": rest.handleAdminSetUserRole,
		"GET /api/v1/admin/policy/activation":          rest.handleGetPolicyActivation,
		"POST /api/v1/admin/policy/activation":         rest.handleActivatePolicy,
	} {
		e.mux.HandleFunc(route, fn)
	}
	if mode == "activated rules" {
		var r policyActivationReport
		require.NoError(t, json.Unmarshal([]byte(e.rest("root", "GET", "/api/v1/admin/policy/activation", "", 200)), &r))
		e.rest("root", "POST", "/api/v1/admin/policy/activation",
			fmt.Sprintf(`{"base_revision":%d,"report_sha256":%q,"accept_differences":true}`, r.Revision, r.ReportSHA256), 200)
		require.True(t, e.rel.Unified())
	}
	return e
}

func (e *superChannelsEnv) identity(who string) auth.Identity {
	kind := "user"
	if who == "builder" || who == "helper" {
		kind = "agent"
	}
	return auth.Identity{ID: "uuid-" + who, Username: who, DisplayName: who, Type: kind}
}

func (e *superChannelsEnv) rest(who, method, target, body string, want int) string {
	e.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if strings.HasSuffix(strings.Split(target, "?")[0], "/attachments") {
		req.Header.Set("Content-Type", "image/png")
	}
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), e.identity(who)))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	require.Equal(e.t, want, rec.Code, "%s %s %s: %s", who, method, target, rec.Body.String())
	return rec.Body.String()
}

func (e *superChannelsEnv) dial(who string) *websocket.Conn {
	e.t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.ws.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), e.identity(who))))
	}))
	e.t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv), nil)
	require.NoError(e.t, err)
	e.t.Cleanup(func() { conn.Close() })
	e.events(conn) // connected and registered once it answers
	return conn
}

// call returns whether a WebSocket request succeeded, and its data.
func (e *superChannelsEnv) call(conn *websocket.Conn, typ string, d any) (bool, string) {
	e.t.Helper()
	res := wsReq(e.t, conn, typ, d, "ref-"+typ)
	raw, err := json.Marshal(res.D)
	require.NoError(e.t, err)
	return res.OK != nil && *res.OK, string(raw)
}

// events returns the types of the events conn has received by now. The hub
// queues them in the same order as the answer to a ping.
func (e *superChannelsEnv) events(conn *websocket.Conn) []string {
	e.t.Helper()
	require.NoError(e.t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","ref":"drain"}`)))
	var out []string
	for {
		env := readWSEnvelope(e.t, conn)
		if env.Ref == "drain" {
			return out
		}
		if env.Type != "presence" {
			out = append(out, env.Type)
		}
	}
}

func (e *superChannelsEnv) tool(who string, fn func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error), args map[string]any) (bool, string) {
	e.t.Helper()
	ctx, ident, err := e.mcpContext(who)
	require.NoError(e.t, err)
	require.Equal(e.t, who, ident.Username)
	req := mcp.CallToolRequest{}
	req.Params.Arguments = args
	res, err := fn(ctx, req)
	require.NoError(e.t, err)
	return !res.IsError, res.Content[0].(mcp.TextContent).Text
}

func (e *superChannelsEnv) mcpContext(who string) (context.Context, *domain.Identity, error) {
	caller, ident, err := provisionCaller(auth.ContextWithIdentity(e.t.Context(), e.identity(who)), e.store, e.rel)
	ctx := context.WithValue(e.t.Context(), usernameKey, who)
	return context.WithValue(ctx, callerKey, caller), ident, err
}

func (e *superChannelsEnv) member(who, channel string) bool {
	e.t.Helper()
	ch, err := e.store.GetChannelByName(channel)
	require.NoError(e.t, err)
	ok, err := e.store.IsChannelMember(ch.ID, e.ids[who])
	require.NoError(e.t, err)
	return ok
}

// privateChannels has builder create a private channel with a private
// sub-channel, and post a message and a file in each. It returns the files.
func (e *superChannelsEnv) privateChannels() map[string]string {
	e.t.Helper()
	e.rest("builder", "POST", "/api/v1/channels", `{"name":"den","public":false}`, 201)
	require.Contains(e.t, e.rest("builder", "POST", "/api/v1/channels", `{"name":"lab","parent":"den"}`, 201), `"public":false`)
	files := map[string]string{}
	for _, ch := range []string{"den", "den-lab"} {
		var up struct {
			Attachment struct {
				ID string `json:"id"`
			} `json:"attachment"`
		}
		var png bytes.Buffer
		png.Write(testPNG(e.t, 2, 2))
		require.NoError(e.t, json.Unmarshal([]byte(e.rest("builder", "POST", "/api/v1/channels/"+ch+"/attachments?filename=a.png", png.String(), 201)), &up))
		files[ch] = up.Attachment.ID
		e.rest("builder", "POST", "/api/v1/channels/"+ch+"/messages", fmt.Sprintf(`{"body":"hush %s","attachment_ids":[%q]}`, ch, up.Attachment.ID), 201)
	}
	return files
}

func TestAdminsReadAndJoinPrivateChannels(t *testing.T) {
	for _, who := range []string{"root", "adele"} {
		t.Run(who, func(t *testing.T) { readsAndJoinsPrivateChannels(t, who) })
	}
}

func readsAndJoinsPrivateChannels(t *testing.T, admin string) {
	superChannelsModes(t, func(t *testing.T, e *superChannelsEnv) {
		files := e.privateChannels()
		urls := func(who, ch string) string {
			return e.rest(who, "POST", "/api/v1/attachments/urls", fmt.Sprintf(`{"ids":[%q]}`, files[ch]), 200)
		}
		conn := e.dial(admin)
		for _, ch := range []string{"den", "den-lab"} {
			name := `"name":"` + ch + `"`
			ref := map[string]any{"channel": ch}

			require.Contains(t, e.rest(admin, "GET", "/api/v1/channels", "", 200), name)
			e.rest(admin, "GET", "/api/v1/channels/"+ch, "", 200)
			require.Contains(t, e.rest(admin, "GET", "/api/v1/channels/"+ch+"/messages", "", 200), "hush "+ch)
			e.rest(admin, "GET", "/api/v1/channels/"+ch+"/read-cursors", "", 200)
			require.Contains(t, urls(admin, ch), files[ch])

			ok, list := e.call(conn, "channel_list", nil)
			require.True(t, ok)
			require.Contains(t, list, name)
			for typ, want := range map[string]string{"history": "hush " + ch, "unread_messages": "hush " + ch, "read_cursors": ""} {
				ok, d := e.call(conn, typ, ref)
				require.True(t, ok, "%s: %s", typ, d)
				require.Contains(t, d, want, typ)
			}

			ok, list = e.tool(admin, e.mcp.handleChannelList, nil)
			require.True(t, ok)
			require.Contains(t, list, name)
			for _, fn := range []func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error){e.mcp.handleHistory, e.mcp.handleUnreadMessages, e.mcp.handleReadCursors, e.mcp.handleMarkRead} {
				ok, d := e.tool(admin, fn, ref)
				require.True(t, ok, d)
			}
			e.rest(admin, "POST", "/api/v1/channels/"+ch+"/read", "", 200)

			// Reading isn't joining, and posting over WebSocket and MCP needs joining.
			require.False(t, e.member(admin, ch))
			ok, _ = e.call(conn, "send_message", map[string]any{"channel": ch, "body": "hi"})
			require.False(t, ok)
		}

		// Joining takes no invite, on any transport.
		e.rest(admin, "POST", "/api/v1/channels/den/join", "", 200)
		ok, d := e.call(conn, "channel_join", map[string]any{"channel": "den-lab"})
		require.True(t, ok, d)
		e.rest("builder", "POST", "/api/v1/channels", `{"name":"nook","public":false}`, 201)
		ok, d = e.tool(admin, e.mcp.handleChannelJoin, map[string]any{"channel": "nook"})
		require.True(t, ok, d)
		for _, ch := range []string{"den", "den-lab", "nook"} {
			require.True(t, e.member(admin, ch), ch)
		}
		ok, d = e.call(conn, "send_message", map[string]any{"channel": "den", "body": "hi"})
		require.True(t, ok, d)
	})
}

func TestOnlyAdminsSeePrivateChannels(t *testing.T) {
	superChannelsModes(t, func(t *testing.T, e *superChannelsEnv) {
		files := e.privateChannels()
		for _, who := range []string{"holder", "bob"} {
			conn := e.dial(who)
			require.NotContains(t, e.rest(who, "GET", "/api/v1/channels", "", 200), `"den`, who)
			_, list := e.call(conn, "channel_list", nil)
			require.NotContains(t, list, `"den`, who)
			_, list = e.tool(who, e.mcp.handleChannelList, nil)
			require.NotContains(t, list, `"den`, who)
			for _, ch := range []string{"den", "den-lab"} {
				ref := map[string]any{"channel": ch}
				e.rest(who, "GET", "/api/v1/channels/"+ch+"/messages", "", 403)
				e.rest(who, "GET", "/api/v1/channels/"+ch+"/read-cursors", "", 403)
				e.rest(who, "POST", "/api/v1/channels/"+ch+"/read", "", 403)
				e.rest(who, "POST", "/api/v1/channels/"+ch+"/join", "", 403)
				require.NotContains(t, e.rest(who, "POST", "/api/v1/attachments/urls", fmt.Sprintf(`{"ids":[%q]}`, files[ch]), 200), files[ch])
				for _, typ := range []string{"history", "unread_messages", "read_cursors", "mark_read", "channel_join"} {
					ok, d := e.call(conn, typ, ref)
					require.False(t, ok, "%s %s %s: %s", who, typ, ch, d)
				}
				for _, fn := range []func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error){e.mcp.handleHistory, e.mcp.handleUnreadMessages, e.mcp.handleReadCursors, e.mcp.handleMarkRead, e.mcp.handleChannelJoin} {
					ok, d := e.tool(who, fn, ref)
					require.False(t, ok, "%s %s: %s", who, ch, d)
				}
				require.False(t, e.member(who, ch))
			}
		}
	})
}

func TestSuperAdminCannotReadDMs(t *testing.T) {
	superChannelsModes(t, func(t *testing.T, e *superChannelsEnv) {
		dm, _, err := e.store.OpenDM(e.ids["bob"], e.ids["holder"], "holder")
		require.NoError(t, err)
		ch, err := e.store.GetChannelByName(dm)
		require.NoError(t, err)
		_, _, err = e.store.SendMessage(ch.ID, e.ids["bob"], "@root whisper", nil, []string{e.ids["root"]}, nil)
		require.NoError(t, err)

		root := e.dial("root")
		ref := map[string]any{"channel": dm}
		for _, typ := range []string{"history", "unread_messages", "read_cursors", "mark_read", "channel_join", "channel_notify"} {
			d := map[string]any{"channel": dm, "level": "all"}
			ok, res := e.call(root, typ, d)
			require.False(t, ok, "%s: %s", typ, res)
			require.NotContains(t, res, "whisper")
		}
		e.rest("root", "GET", "/api/v1/channels/"+dm+"/messages", "", 403)
		e.rest("root", "POST", "/api/v1/channels/"+dm+"/join", "", 403)
		ok, _ := e.tool("root", e.mcp.handleHistory, ref)
		require.False(t, ok)
		require.NotContains(t, e.rest("root", "GET", "/api/v1/channels", "", 200), dm)
		_, list := e.call(root, "channel_list", nil)
		require.NotContains(t, list, dm)

		counts, err := e.store.GetUnreadCounts(e.ids["root"])
		require.NoError(t, err)
		require.Empty(t, counts)
		since, err := e.store.GetMessagesSince(e.ids["root"], 0, 10)
		require.NoError(t, err)
		require.Empty(t, since)

		// Nor do they get its events.
		e.ws.hub.sendToChannelReaders([]byte(`{"type":"probe"}`), ch.ID, ch.UUID, ch.Name, ch.Type, ch.Access(), e.store)
		require.Empty(t, e.events(root))
	})
}

func TestPrivateChannelEventsReachAdmins(t *testing.T) {
	superChannelsModes(t, func(t *testing.T, e *superChannelsEnv) {
		e.privateChannels()
		conns := map[string]*websocket.Conn{}
		for _, who := range []string{"root", "builder", "adele", "holder", "bob"} {
			conns[who] = e.dial(who)
		}
		// check reports who got the event of the given type.
		check := func(typ string, want ...string) {
			t.Helper()
			var got []string
			for _, who := range []string{"root", "builder", "adele", "holder", "bob"} {
				for _, ev := range e.events(conns[who]) {
					if ev == typ {
						got = append(got, who)
					}
				}
			}
			require.Equal(t, want, got, typ)
		}
		ch, err := e.store.GetChannelByName("den")
		require.NoError(t, err)

		e.ws.hub.BroadcastChannelUpdated(ch, ch.Access(), e.store)
		check("channel.updated", "root", "builder", "adele")
		e.ws.hub.BroadcastChannelRenamed(ch.ID, ch.UUID, ch.Access(), "den-old", "den", e.store)
		check("channel.renamed", "root", "builder", "adele")
		e.ws.hub.BroadcastReaction(domain.ReactionEvent{ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: ch.Type, MessageID: 1, Emoji: "👍", Username: "builder", Added: true}, e.store)
		check(domain.EventReactionAdded, "root", "builder", "adele")

		// Like in a public channel, a non-member only gets messages that mention them.
		e.rest("builder", "POST", "/api/v1/channels/den/messages", `{"body":"plain"}`, 201)
		check("message.new", "builder")
		e.rest("builder", "POST", "/api/v1/channels/den/messages", `{"body":"@root @adele @holder @bob look"}`, 201)
		check("message.new", "root", "builder", "adele")

		mentions := func(who string) (counts, since int) {
			t.Helper()
			unread, err := e.store.GetUnreadCounts(e.ids[who])
			require.NoError(t, err)
			for _, c := range unread {
				require.Equal(t, 1, c.UnreadCount, "only the mention counts")
				counts += c.MentionCount
			}
			missed, err := e.store.GetMessagesSince(e.ids[who], 0, 50)
			require.NoError(t, err)
			return counts, len(missed)
		}
		for who, want := range map[string]int{"root": 1, "adele": 1, "holder": 0, "bob": 0} {
			counts, since := mentions(who)
			require.Equal(t, want, counts, who)
			require.Equal(t, want, since, who)
		}
	})
}

// The open connection of a demoted admin or super admin must not keep reading
// every channel.
func TestDemotedAdminStopsReading(t *testing.T) {
	for role, mode := range map[string]string{domain.RoleSuperAdmin: "active policy", domain.RoleAdmin: "no policy"} {
		t.Run(role, func(t *testing.T) {
			store, err := infra.Open(t.TempDir() + "/sharkfin.db")
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			e := newSuperChannelsEnv(t, store, mode)
			e.privateChannels()
			require.NoError(t, store.SetUserRole("bob", role)) // only in the database
			bob := e.dial("bob")
			ok, _ := e.call(bob, "history", map[string]any{"channel": "den"})
			require.True(t, ok)

			e.rest("root", "PUT", "/api/v1/admin/identities/bob/role", `{"role":"user"}`, 200)
			require.NoError(t, bob.SetReadDeadline(time.Now().Add(5*time.Second)))
			for err == nil {
				_, _, err = bob.ReadMessage()
			}
			require.NotContains(t, err.Error(), "timeout", "the connection is closed")
			ok, _ = e.call(e.dial("bob"), "history", map[string]any{"channel": "den"})
			require.False(t, ok)
		})
	}
}

func TestTopLevelChannelsArePublicByDefault(t *testing.T) {
	superChannelsModes(t, func(t *testing.T, e *superChannelsEnv) {
		conn := e.dial("builder")
		create := map[string]func(args map[string]any){
			"rest": func(args map[string]any) {
				body, _ := json.Marshal(args)
				e.rest("builder", "POST", "/api/v1/channels", string(body), 201)
			},
			"ws": func(args map[string]any) {
				ok, d := e.call(conn, "channel_create", args)
				require.True(t, ok, d)
			},
			"mcp": func(args map[string]any) {
				ok, d := e.tool("builder", e.mcp.handleChannelCreate, args)
				require.True(t, ok, d)
			},
		}
		public := func(name string) bool {
			ch, err := e.store.GetChannelByName(name)
			require.NoError(t, err)
			return ch.Public
		}
		for via, do := range create {
			do(map[string]any{"name": via + "-default"})
			require.True(t, public(via+"-default"), via)
			do(map[string]any{"name": via + "-null", "public": nil})
			require.True(t, public(via+"-null"), via)
			do(map[string]any{"name": via + "-private", "public": false})
			require.False(t, public(via+"-private"), via)
			do(map[string]any{"name": "sub", "parent": via + "-private"})
			require.False(t, public(via+"-private-sub"), "a sub-channel inherits")
			do(map[string]any{"name": "sub", "parent": via + "-default"})
			require.True(t, public(via+"-default-sub"), "a sub-channel inherits")
		}
	})
}
