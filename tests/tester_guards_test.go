// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

// Outside testers tess (team t1) and tim (team t2) only have access through
// their teams. ops-agent and kaz are in ordinary groups. visitor is an agent
// outside t1 that joined t1's channel.
const testerPolicy = `{
	"groups": {
		"human": ["kaz"],
		"agent-operations": ["ops-agent", "visitor"]
	},
	"channels": [
		{"channel": "t1-room", "read": ["team:t1", "group:agent-operations"], "write": ["team:t1", "group:agent-operations"]},
		{"channel": "t2-room", "read": ["team:t2"], "write": ["team:t2"]}
	]%s
}`

// openPolicy lets everyone use every channel, as an install without outsiders may.
const openPolicy = `{"channels": [{"channel": "*", "read": ["*"], "write": ["*"], "manage": ["*"]}]}`

func testerServer(extraPolicy string) configureServer {
	return teamsServer(testerPolicyWith(extraPolicy))
}

func teamsServer(pol string) configureServer {
	return func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
		ids := map[string]string{}
		for _, i := range []struct{ sub, name, kind string }{
			{"sub-tess", "tess", "user"}, {"sub-tim", "tim", "user"}, {"sub-kaz", "kaz", "user"},
			{"mtls:t1-agent", "t1-agent", "agent"}, {"mtls:t2-agent", "t2-agent", "agent"},
			{"mtls:ops-agent", "ops-agent", "agent"}, {"mtls:visitor", "visitor", "agent"},
		} {
			ident, err := store.UpsertIdentity(i.sub, i.name, i.name, i.kind, i.kind)
			require.NoError(t, err)
			ids[i.name] = ident.ID
		}
		for name, members := range map[string][]string{
			"t1-room": {"tess", "t1-agent", "visitor"}, "t2-room": {"tim", "t2-agent"},
			"lobby": {"kaz", "ops-agent"},
		} {
			var m []string
			for _, n := range members {
				m = append(m, ids[n])
			}
			_, err := store.CreateChannel(name, true, m, "channel")
			require.NoError(t, err)
		}
		for slug, holder := range map[string]string{"ops-role": "ops-agent", "t1-role": "t1-agent"} {
			id, err := store.CreateMentionGroupWithMode(slug, ids[holder], domain.MentionGroupModeExclusive)
			require.NoError(t, err)
			require.NoError(t, store.AddMentionGroupMember(id, ids[holder]))
		}
		for slug, members := range map[string][]string{"ops-crew": {"ops-agent", "kaz"}, "mixed-crew": {"ops-agent", "t1-agent"}} {
			id, err := store.CreateMentionGroup(slug, ids["ops-agent"])
			require.NoError(t, err)
			for _, m := range members {
				require.NoError(t, store.AddMentionGroupMember(id, ids[m]))
			}
		}
		_, err := store.SavePolicyRevision(pol, "test", "")
		require.NoError(t, err)

		hive := teamstest.New(t)
		hive.SetTeams(
			domain.Team{ID: "1", Slug: "t1", Members: []domain.TeamMember{
				{Kind: "user", Principal: "sub-tess", Username: "tess"}, {Kind: "agent", Principal: "mtls:t1-agent", Username: "t1-agent"}}},
			domain.Team{ID: "2", Slug: "t2", Members: []domain.TeamMember{
				{Kind: "user", Principal: "sub-tim", Username: "tim"}, {Kind: "agent", Principal: "mtls:t2-agent", Username: "t2-agent"}}},
		)
		cfg.Hive = &hive.Config
	}
}

// person signs in with a token; it waits until the team list has loaded.
func (s *signInServer) person(name string) credential {
	s.t.Helper()
	c := s.byToken(s.issuer.sign(s.t, "sub-"+name, name, "app-client", nil))
	require.Eventually(s.t, func() bool {
		code, _, err := c.do(http.MethodGet, "/api/v1/channels", "")
		return err == nil && code == http.StatusOK
	}, 5*time.Second, 20*time.Millisecond, "%s has no access", name)
	return c
}

type wsConn struct {
	t    *testing.T
	conn *websocket.Conn
}

func (c credential) ws(t *testing.T) wsConn {
	t.Helper()
	d := websocket.Dialer{TLSClientConfig: c.tls}
	scheme, hdr := "ws", http.Header{}
	if c.tls != nil {
		scheme = "wss"
	}
	if c.token != "" {
		hdr.Set("Authorization", "Bearer "+c.token)
	}
	conn, _, err := d.Dial(scheme+"://"+c.base+"/ws", hdr)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	return wsConn{t: t, conn: conn}
}

// call sends a request and returns the reply's ok flag and data, skipping
// broadcasts.
func (w wsConn) call(typ string, d any) (bool, string) {
	w.t.Helper()
	require.NoError(w.t, w.conn.WriteJSON(map[string]any{"type": typ, "ref": "r", "d": d}))
	require.NoError(w.t, w.conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	for {
		var env struct {
			Ref string          `json:"ref"`
			OK  bool            `json:"ok"`
			D   json.RawMessage `json:"d"`
		}
		require.NoError(w.t, w.conn.ReadJSON(&env))
		if env.Ref == "r" {
			return env.OK, string(env.D)
		}
	}
}

func (c credential) mcp(t *testing.T) func(tool string, args map[string]any) (bool, string) {
	t.Helper()
	scheme := "http"
	if c.tls != nil {
		scheme = "https"
	}
	hdr := map[string]string{}
	if c.token != "" {
		hdr["Authorization"] = "Bearer " + c.token
	}
	cl, err := mcpclient.NewStreamableHttpClient(scheme+"://"+c.base+"/mcp",
		transport.WithHTTPHeaders(hdr), transport.WithHTTPBasicClient(c.client))
	require.NoError(t, err)
	t.Cleanup(func() { cl.Close() })
	var init mcp.InitializeRequest
	init.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcp.Implementation{Name: "test", Version: "1"}
	_, err = cl.Initialize(t.Context(), init)
	require.NoError(t, err)
	return func(tool string, args map[string]any) (bool, string) {
		t.Helper()
		var req mcp.CallToolRequest
		req.Params.Name, req.Params.Arguments = tool, args
		res, err := cl.CallTool(t.Context(), req)
		require.NoError(t, err)
		return !res.IsError, res.Content[0].(mcp.TextContent).Text
	}
}

// field returns the sorted values of key in a JSON list, which may be wrapped
// in an object.
func field(t *testing.T, body, wrapper, key string) []string {
	t.Helper()
	raw := json.RawMessage(body)
	if wrapper != "" {
		var obj map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(raw, &obj), body)
		raw = obj[wrapper]
	}
	var list []map[string]any
	require.NoError(t, json.Unmarshal(raw, &list), body)
	out := []string{}
	for _, item := range list {
		out = append(out, item[key].(string))
	}
	slices.Sort(out)
	return out
}

func TestTester_DirectMessages(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		tess := s.person("tess")
		ws, tool := tess.ws(t), tess.mcp(t)
		openers := map[string]func(name string) (bool, string){
			"ws":  func(name string) (bool, string) { return ws.call("dm_open", map[string]string{"username": name}) },
			"mcp": func(name string) (bool, string) { return tool("dm_open", map[string]any{"username": name}) },
		}
		for via, open := range openers {
			for _, name := range []string{"tim", "t2-agent", "ops-agent", "kaz", "visitor", "nobody"} {
				ok, body := open(name)
				require.False(t, ok, "%s: tess must not DM %s", via, name)
				require.Contains(t, body, "permission denied by policy", "%s: %s", via, name)
			}
			ok, body := open("t1-agent")
			require.True(t, ok, "%s: teammates may talk: %s", via, body)
		}
		for _, name := range []string{"tim", "ops-agent"} {
			dms, err := s.store.ListDMsForUser(s.identity(name).ID)
			require.NoError(t, err)
			require.Empty(t, dms, "no DM was made for %s", name)
		}

		// Question cards follow the same rule.
		ask := func(name string) int {
			code, _, err := tess.do(http.MethodPost, "/api/v1/channels/t1-room/ask",
				`{"question":"ok?","options":[{"id":"A","label":"yes"},{"id":"B","label":"no"}],"for":["`+name+`"]}`)
			require.NoError(t, err)
			return code
		}
		require.Equal(t, http.StatusForbidden, ask("kaz"))
		require.Equal(t, http.StatusForbidden, ask("nobody"))
		require.Equal(t, http.StatusCreated, ask("t1-agent"))

		// People with their own grants are not limited.
		kaz := s.person("kaz").ws(t)
		for _, name := range []string{"tess", "t2-agent", "visitor"} {
			ok, body := kaz.call("dm_open", map[string]string{"username": name})
			require.True(t, ok, body)
		}
		// Agents with their own grants reach the people who may message them.
		ops := s.byCert("ops-agent").ws(t)
		ok, body := ops.call("dm_open", map[string]string{"username": "kaz"})
		require.True(t, ok, body)
		for _, name := range []string{"tess", "t2-agent"} {
			ok, body := ops.call("dm_open", map[string]string{"username": name})
			require.False(t, ok, name)
			require.Contains(t, body, "permission denied by policy")
		}
		for _, open := range []wsConn{kaz, ops} {
			ok, body := open.call("dm_open", map[string]string{"username": "nobody"})
			require.False(t, ok)
			require.Contains(t, body, "user not found")
		}
	}, testerServer(""))
}

func TestTester_Directory(t *testing.T) {
	everyone := []string{"kaz", "ops-agent", "owner", "sharkfin-bot", "t1-agent", "t2-agent", "tess", "tim", "visitor"}
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		tess := s.person("tess")
		ws, tool := tess.ws(t), tess.mcp(t)
		get := func(c credential, path string) string {
			code, body, err := c.do(http.MethodGet, path, "")
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, code, "%s: %s", path, body)
			return body
		}
		status := func(c credential, path string) int {
			code, _, err := c.do(http.MethodGet, path, "")
			require.NoError(t, err)
			return code
		}
		call := func(w wsConn, typ string, d any) string {
			ok, body := w.call(typ, d)
			require.True(t, ok, body)
			return body
		}
		run := func(name string, args map[string]any) string {
			ok, body := tool(name, args)
			require.True(t, ok, body)
			return body
		}
		// Team groups appear once the team list has been applied.
		require.Eventually(t, func() bool {
			g, err := s.store.GetMentionGroup("t2-team")
			return err == nil && len(g.Members) == 2
		}, 5*time.Second, 20*time.Millisecond)

		mine := []string{"t1-agent", "tess", "visitor"}
		require.Equal(t, mine, field(t, call(ws, "user_list", nil), "users", "username"))
		require.Equal(t, mine, field(t, get(tess, "/api/v1/presence"), "users", "username"))
		require.Equal(t, mine, field(t, run("user_list", nil), "", "username"))

		require.Equal(t, http.StatusOK, status(tess, "/api/v1/presence/t1-agent"))
		require.Equal(t, http.StatusOK, status(tess, "/api/v1/presence/t1-role"))
		for _, hidden := range []string{"tim", "@tim", "ops-agent", "ops-role", "@ops-role"} {
			require.Equal(t, http.StatusNotFound, status(tess, "/api/v1/presence/"+hidden), hidden)
		}

		require.Equal(t, []string{"t1-role"}, field(t, get(tess, "/api/v1/handles"), "", "slug"))
		require.Equal(t, []string{"t1-role"}, field(t, call(ws, "handle_list", nil), "handles", "slug"))
		require.Equal(t, []string{"t1-role"}, field(t, run("handle_list", nil), "", "slug"))
		require.Equal(t, http.StatusOK, status(tess, "/api/v1/handles/t1-role"))
		require.Equal(t, http.StatusNotFound, status(tess, "/api/v1/handles/ops-role"))

		groups := []string{"mixed-crew", "t1-role", "t1-team"}
		wsGroups := call(ws, "mention_group_list", nil)
		for via, body := range map[string]string{"ws": wsGroups, "mcp": `{"groups":` + run("mention_group_list", nil) + `}`} {
			require.Equal(t, groups, field(t, body, "groups", "slug"), via)
			for _, name := range []string{"ops-agent", "kaz", "tim"} {
				require.NotContains(t, body, name, via)
			}
		}
		for _, slug := range []string{"ops-crew", "t2-team"} {
			ok, _ := ws.call("mention_group_get", map[string]string{"slug": slug})
			require.False(t, ok, slug)
			ok, _ = tool("mention_group_get", map[string]any{"slug": slug})
			require.False(t, ok, slug)
		}

		// Unchanged for people and agents with their own grants.
		for _, c := range []credential{s.person("kaz"), s.byCert("ops-agent")} {
			w := c.ws(t)
			require.Equal(t, everyone, field(t, call(w, "user_list", nil), "users", "username"))
			require.Equal(t, everyone, field(t, get(c, "/api/v1/presence"), "users", "username"))
			require.Equal(t, []string{"ops-role", "t1-role"}, field(t, get(c, "/api/v1/handles"), "", "slug"))
			require.Contains(t, call(w, "mention_group_list", nil), "ops-crew")
		}
	}, testerServer(""))
}

// Live events must not reveal people the lists hide.
func TestTester_LiveEvents(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		tess := s.person("tess").ws(t)
		kaz := s.person("kaz").ws(t)
		kaz.call("ping", nil)
		tess.call("ping", nil)

		read := func(w wsConn, until string) []string {
			var seen []string
			require.NoError(t, w.conn.SetReadDeadline(time.Now().Add(5*time.Second)))
			for {
				var env struct {
					Type string `json:"type"`
					D    struct {
						Username string `json:"username"`
					} `json:"d"`
				}
				require.NoError(t, w.conn.ReadJSON(&env))
				if env.Type == "presence" || env.Type == "user.updated" {
					seen = append(seen, env.D.Username)
				}
				if env.D.Username == until {
					return seen
				}
			}
		}
		for _, name := range []string{"ops-agent", "t2-agent", "t1-agent"} {
			c := s.byCert(name)
			code, body, err := c.do(http.MethodPatch, "/api/v1/me/metadata", `{"runtime":"claude"}`)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, code, body)
		}
		require.Contains(t, read(kaz, "t1-agent"), "ops-agent")
		require.Equal(t, []string{"t1-agent"}, read(tess, "t1-agent"))
	}, testerServer(""))
}

func TestTester_Channels(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		tess := s.person("tess")
		code, body, err := tess.do(http.MethodGet, "/api/v1/channels", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, []string{"t1-room"}, field(t, body, "", "name"))
		ok, body := tess.ws(t).call("channel_list", nil)
		require.True(t, ok, body)
		require.Equal(t, []string{"t1-room"}, field(t, body, "channels", "name"))
		ok, body = tess.mcp(t)("channel_list", nil)
		require.True(t, ok, body)
		require.Equal(t, []string{"t1-room"}, field(t, body, "", "name"))
	}, testerServer(""))
}

func TestTester_ExplicitGrants(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		tess := s.person("tess").ws(t)
		for name, want := range map[string]bool{"kaz": true, "ops-agent": false, "tim": false, "t1-agent": true} {
			ok, body := tess.call("dm_open", map[string]string{"username": name})
			require.Equal(t, want, ok, "%s: %s", name, body)
		}
		// Sections replace the defaults, so ops-agent is limited too.
		ops := s.byCert("ops-agent").ws(t)
		ok, _ := ops.call("dm_open", map[string]string{"username": "tim"})
		require.False(t, ok)
		_, body := ops.call("user_list", nil)
		require.NotContains(t, body, "t2-agent")
		_, body = s.person("kaz").ws(t).call("user_list", nil)
		require.Contains(t, body, "t2-agent")
	}, testerServer(`,
		"dms": [{"from": ["team:t1"], "to": ["group:human"]}],
		"directory": {"read": ["group:human"]}`))
}

// An install open to all limits nobody, team member or not.
func TestTester_OpenToAll(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		ws := s.person("tess").ws(t)
		ok, body := ws.call("dm_open", map[string]string{"username": "tim"})
		require.True(t, ok, body)
		ok, body = ws.call("user_list", nil)
		require.True(t, ok, body)
		names := field(t, body, "users", "username")
		for _, name := range []string{"tim", "t2-agent", "ops-agent", "kaz"} {
			require.Contains(t, names, name)
		}
	}, teamsServer(openPolicy))
}

// Testers from the second issuer are matched to their team by their prefixed
// subject, and their login-token groups are no grant of their own.
func TestTester_SecondIssuer(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, "", testerServer(""), func(t *testing.T, _ domain.Store, cfg *pkgdaemon.ServerConfig) {
			hive := teamstest.New(t)
			hive.SetTeams(
				domain.Team{ID: "1", Slug: "t1", Members: []domain.TeamMember{
					{Kind: "user", Principal: "tester:sub-ann"}, {Kind: "agent", Principal: "mtls:t1-agent", Username: "t1-agent"}}},
				domain.Team{ID: "2", Slug: "t2", Members: []domain.TeamMember{
					{Kind: "user", Principal: "tester:sub-bob"}, {Kind: "user", Principal: "sub-tim", Username: "tim"},
					{Kind: "agent", Principal: "mtls:t2-agent", Username: "t2-agent"}}},
			)
			cfg.Hive = &hive.Config
		})
		signIn := func(idp *testIdP, name string) credential {
			c := s.as(idp.sign(map[string]any{
				"sub": "sub-" + name, "preferred_username": name, "groups": []string{"human", "agent-operations"},
			}))
			require.Eventually(t, func() bool {
				code, _, err := c.do(http.MethodGet, "/api/v1/channels", "")
				return err == nil && code == http.StatusOK
			}, 5*time.Second, 20*time.Millisecond, "%s has no access", name)
			return c
		}
		ann := signIn(s.testers, "ann")
		signIn(s.testers, "bob")
		info := s.session(http.MethodGet, ann.token, http.StatusOK)
		require.Equal(t, "t-ann", info.Identity.Username)
		require.Equal(t, []string{"tester:agent-operations", "tester:human"}, info.Identity.Groups)
		ident, err := s.store.GetIdentityByUsername("t-ann")
		require.NoError(t, err)
		require.Equal(t, "tester:sub-ann", ident.AuthID)

		ws := ann.ws(t)
		others := []string{"kaz", "ops-agent", "tim", "t2-agent", "t-bob"}
		for _, name := range others {
			ok, body := ws.call("dm_open", map[string]string{"username": name})
			require.False(t, ok, "t-ann must not DM %s", name)
			require.Contains(t, body, "permission denied by policy", name)
		}
		ok, body := ws.call("dm_open", map[string]string{"username": "t1-agent"})
		require.True(t, ok, body)

		code, rest, err := ann.do(http.MethodGet, "/api/v1/presence", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code, rest)
		ok, list := ws.call("user_list", nil)
		require.True(t, ok, list)
		for via, body := range map[string]string{"rest": rest, "ws": list} {
			names := field(t, body, "users", "username")
			require.Contains(t, names, "t-ann", via)
			require.Contains(t, names, "t1-agent", via)
			for _, name := range others {
				require.NotContains(t, names, name, via)
			}
		}

		// The same groups from the primary issuer are a grant, so it is the
		// prefix that limits t-ann.
		nia := signIn(s.internal, "nia").ws(t)
		for _, name := range []string{"kaz", "t-ann"} {
			ok, body := nia.call("dm_open", map[string]string{"username": name})
			require.True(t, ok, "%s: %s", name, body)
		}
		_, list = nia.call("user_list", nil)
		require.Subset(t, field(t, list, "users", "username"), append(others, "t-ann"))
	})
}

func TestRequirePolicy_NoPolicyDeniesEveryone(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		pat := s.byToken(s.issuer.sign(t, "sub-pat", "pat", "app-client", []string{"human", "admin"}))
		for _, c := range []credential{pat, s.byCert("some-agent")} {
			code, err := c.presence()
			require.NoError(t, err)
			require.Equal(t, http.StatusForbidden, code)
			for _, path := range []string{"/ws", "/api/v1/channels", "/api/v1/presence"} {
				code, _, err := c.do(http.MethodGet, path, "")
				require.NoError(t, err)
				require.Equal(t, http.StatusForbidden, code, path)
			}
		}
		// boss is a bootstrap super admin and owner a stored one; either can
		// set the policy that lets the others in.
		require.NoError(t, s.store.SetUserRole("owner", domain.RoleSuperAdmin))
		owner := s.byToken(s.issuer.sign(t, "sub-owner", "owner", "app-client", nil))
		boss := s.byToken(s.issuer.sign(t, "sub-boss", "boss", "app-client", nil))
		for _, c := range []credential{owner, boss} {
			code, body, err := c.do(http.MethodGet, "/api/v1/admin/policy", "")
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, code, body)
			require.Contains(t, body, `"source":"none"`)
		}
		code, body, err := boss.do(http.MethodPut, "/api/v1/admin/policy",
			`{"policy":"{\"groups\":{\"human\":[\"pat\"]},\"channels\":[]}"}`)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code, body)
		code, body, err = pat.do(http.MethodGet, "/api/v1/channels", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code, body)
	}, func(_ *testing.T, _ domain.Store, cfg *pkgdaemon.ServerConfig) { cfg.DenyWithoutPolicy = true })
}

func TestAuthRateLimit(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		pat := s.byToken(s.issuer.sign(t, "sub-pat", "pat", "app-client", nil))
		for _, path := range []string{"/auth/login", "/auth/callback", "/api/v1/auth/session"} {
			code, _, err := pat.do(http.MethodGet, path, "")
			require.NoError(t, err)
			require.NotEqual(t, http.StatusTooManyRequests, code, path)
		}
		for _, path := range []string{"/auth/login", "/auth/callback", "/api/v1/auth/session"} {
			code, _, err := pat.do(http.MethodGet, path, "")
			require.NoError(t, err)
			require.Equal(t, http.StatusTooManyRequests, code, path)
		}
		code, _, err := pat.do(http.MethodGet, "/api/v1/channels", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code, "only sign-in is limited")
		code, _, err = s.byCert("agent-1").do(http.MethodGet, "/api/v1/auth/session", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code, "the certificate listener is not limited")
	}, func(_ *testing.T, _ domain.Store, cfg *pkgdaemon.ServerConfig) { cfg.AuthRateLimit = 3 })
}

func testerPolicyWith(extra string) string { return fmt.Sprintf(testerPolicy, extra) }
