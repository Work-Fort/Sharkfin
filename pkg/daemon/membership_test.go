// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// membershipFixture seeds a public channel, a private channel and a DM, all
// with alice and bob as members, and leaves eve outside.
func membershipFixture(t *testing.T, store domain.Store) map[string]int64 {
	t.Helper()
	var members []string
	for _, name := range []string{"alice", "bob", "eve", "root"} {
		ident, err := store.UpsertIdentity("uuid-"+name, name, name, "user", "user")
		require.NoError(t, err)
		if name == "alice" || name == "bob" {
			members = append(members, ident.ID)
		}
	}
	require.NoError(t, store.SetUserRole("root", domain.RoleSuperAdmin))

	ids := map[string]int64{}
	for _, c := range []struct {
		name, typ string
		public    bool
	}{
		{"open", "channel", true},
		{"secret", "channel", false},
		{"dm-alice-bob", "dm", false},
	} {
		id, err := store.CreateChannel(c.name, c.public, members, c.typ)
		require.NoError(t, err)
		ids[c.name] = id
	}
	return ids
}

// permissivePolicy grants everyone read and write on every channel, and root
// break-glass through the super_admin group.
func permissivePolicy(t *testing.T) *policy.Reloader {
	t.Helper()
	path := filepath.Join(t.TempDir(), "permissions.hujson")
	require.NoError(t, os.WriteFile(path, []byte(`{
		"groups": {"super_admin": ["root"]},
		"channels": [{"channel": "*", "read": ["alice", "bob", "eve", "root"], "write": ["alice", "bob", "eve", "root"], "manage": ["alice", "bob", "eve", "root"]}]
	}`), 0600))
	polRel, err := policy.NewReloader(t.Context(), path, 0)
	require.NoError(t, err)
	t.Cleanup(func() { polRel.Close() })
	return polRel
}

func requireMember(t *testing.T, store domain.Store, channelID int64, username string, want bool) {
	t.Helper()
	ident, err := store.GetIdentityByUsername(username)
	require.NoError(t, err)
	got, err := store.IsChannelMember(channelID, ident.ID)
	require.NoError(t, err)
	require.Equal(t, want, got, "membership of %s", username)
}

func TestRESTSendAndJoinMembership(t *testing.T) {
	for _, withPolicy := range []bool{false, true} {
		name := "no policy"
		if withPolicy {
			name = "active policy"
		}
		t.Run(name, func(t *testing.T) {
			store, hub, _ := notifTestSetup(t)
			ids := membershipFixture(t, store)

			rest := NewRESTHandler(store, hub, nil)
			if withPolicy {
				rest.SetPolicy(permissivePolicy(t))
			}
			mux := http.NewServeMux()
			mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
			mux.HandleFunc("POST /api/v1/channels/{channel}/join", rest.handleJoinChannel)

			post := func(user, path, body string) int {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/channels/"+path, strings.NewReader(body))
				req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
					ID: "uuid-" + user, Username: user, DisplayName: user, Type: "user",
				}))
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				return rec.Code
			}
			send := func(user, ch string) int { return post(user, ch+"/messages", `{"body":"hi"}`) }
			join := func(user, ch string) int { return post(user, ch+"/join", "") }

			// Members can send everywhere; public channels need no membership.
			for ch := range ids {
				require.Equal(t, http.StatusCreated, send("alice", ch), ch)
				require.Equal(t, http.StatusOK, join("alice", ch), "idempotent join %s", ch)
			}
			require.Equal(t, http.StatusCreated, send("eve", "open"))

			// Nobody outside a DM can post to it, super_admin included.
			require.Equal(t, http.StatusForbidden, send("eve", "dm-alice-bob"))
			require.Equal(t, http.StatusForbidden, send("root", "dm-alice-bob"))

			// Posting to a private channel is for members only, whatever the policy
			// grants. A super admin has to join first, which they can do below.
			require.Equal(t, http.StatusForbidden, send("eve", "secret"))
			require.Equal(t, http.StatusForbidden, send("root", "secret"))

			// Self-join is for public channels only, except for a super admin.
			for _, user := range []string{"eve", "root"} {
				for _, ch := range []string{"secret", "dm-alice-bob"} {
					super := user == "root" && ch == "secret"
					want := http.StatusForbidden
					if super {
						want = http.StatusOK
					}
					require.Equal(t, want, join(user, ch), "%s joins %s", user, ch)
					requireMember(t, store, ids[ch], user, super)
				}
			}
			require.Equal(t, http.StatusCreated, send("root", "secret"), "after joining")
			require.Equal(t, http.StatusOK, join("eve", "open"))
			requireMember(t, store, ids["open"], "eve", true)
		})
	}
}

// A write rule never replaces membership of a private channel or DM: sending,
// uploading and asking over REST need both in every policy mode.
func TestRESTPrivateWritesNeedMembership(t *testing.T) {
	for _, mode := range []string{"no policy", "active policy", "activated rules"} {
		t.Run(mode, func(t *testing.T) {
			f := newMediaFixture(t, nil, MediaConfig{})
			f.mux.HandleFunc("POST /api/v1/channels/{channel}/ask", f.rest.handleAsk)
			switch mode {
			case "active policy":
				f.rest.SetPolicy(permissivePolicy(t))
			case "activated rules":
				raw := []byte(`{
					"groups": {"super_admin": ["root"]},
					"channels": [{"channel": "*", "read": ["*"], "write": ["*"]}],
					"sharkfin": [{"id": "post", "principals": ["*"], "capabilities": ["sharkfin:message:send", "sharkfin:media:upload"]}]
				}`)
				pol, err := policy.Parse(raw)
				require.NoError(t, err)
				rel := policy.NewDynamicReloader(pol, raw)
				rel.SetUnified(true)
				f.rest.SetPolicy(rel)
			}

			writes := []struct{ name, path, body string }{
				{"message", "/messages", `{"body":"hi"}`},
				{"upload", "/attachments?filename=a.txt", "hello"},
				{"question", "/ask", `{"question":"Pick","options":[{"label":"A"},{"label":"B"}]}`},
			}
			check := func(user, ch string, want int) {
				t.Helper()
				for _, w := range writes {
					rec := f.do(user, http.MethodPost, "/api/v1/channels/"+ch+w.path, strings.NewReader(w.body), nil)
					require.Equal(t, want, rec.Code, "%s by %s in %s: %s", w.name, user, ch, rec.Body)
					if want == http.StatusForbidden {
						require.Contains(t, rec.Body.String(), errJoinNotParticipant.Error(), "%s by %s in %s", w.name, user, ch)
					}
				}
			}
			for ch := range f.ids {
				check("alice", ch, http.StatusCreated)
			}
			for _, user := range []string{"eve", "root"} {
				check(user, "open", http.StatusCreated)
				check(user, "secret", http.StatusForbidden)
				check(user, "dm-alice-bob", http.StatusForbidden)

				ident, err := f.store.GetIdentityByUsername(user)
				require.NoError(t, err)
				require.NoError(t, f.store.AddChannelMember(f.ids["secret"], ident.ID))
				check(user, "secret", http.StatusCreated)
			}
		})
	}
}

func TestWSJoinAndInviteMembership(t *testing.T) {
	for _, withPolicy := range []bool{false, true} {
		name := "no policy"
		if withPolicy {
			name = "active policy"
		}
		t.Run(name, func(t *testing.T) {
			env := newWSTestEnv(t)
			ids := membershipFixture(t, env.store)
			if withPolicy {
				env.wh.SetPolicy(permissivePolicy(t))
			}
			grantAdmin(t, env, "alice")
			alice := connectUser(t, env, "alice")
			eve := connectUser(t, env, "eve")

			join := func(ref, ch string) wsEnvelope {
				return wsReq(t, eve, "channel_join", map[string]any{"channel": ch}, ref)
			}
			for ch, wantErr := range map[string]error{"secret": errJoinPrivate, "dm-alice-bob": errJoinNotParticipant} {
				res := join(ch, ch)
				require.False(t, res.OK != nil && *res.OK, ch)
				require.Contains(t, fmt.Sprint(res.D), wantErr.Error(), ch)
				requireMember(t, env.store, ids[ch], "eve", false)
			}
			res := join("open", "open")
			require.True(t, res.OK != nil && *res.OK, fmt.Sprint(res.D))
			requireMember(t, env.store, ids["open"], "eve", true)

			// A participant cannot bring a third party into a DM.
			res = wsReq(t, alice, "channel_invite", map[string]any{"channel": "dm-alice-bob", "username": "eve"}, "inv-dm")
			require.Contains(t, fmt.Sprint(res.D), errInviteDM.Error())
			requireMember(t, env.store, ids["dm-alice-bob"], "eve", false)

			// Inviting into a private channel still works.
			res = wsReq(t, alice, "channel_invite", map[string]any{"channel": "secret", "username": "eve"}, "inv")
			require.True(t, res.OK != nil && *res.OK, fmt.Sprint(res.D))
			requireMember(t, env.store, ids["secret"], "eve", true)
		})
	}
}

func TestMCPInviteRejectsDM(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	ids := membershipFixture(t, store)
	srv := NewSharkfinMCP(store, hub, nil, "test")

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"channel": "dm-alice-bob", "username": "eve"}
	res, err := srv.handleChannelInvite(context.WithValue(t.Context(), usernameKey, "alice"), req)
	require.NoError(t, err)
	require.True(t, res.IsError)
	requireMember(t, store, ids["dm-alice-bob"], "eve", false)
}

// forBothPolicyModes runs fn without a policy and again with permissivePolicy.
func forBothPolicyModes(t *testing.T, fn func(t *testing.T, withPolicy bool)) {
	t.Helper()
	t.Run("no policy", func(t *testing.T) { fn(t, false) })
	t.Run("active policy", func(t *testing.T) { fn(t, true) })
}

// seedMessages posts one message from alice into every fixture channel.
func seedMessages(t *testing.T, store domain.Store, ids map[string]int64) {
	t.Helper()
	alice, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	for name, id := range ids {
		_, _, err := store.SendMessage(id, alice.ID, "hello "+name, nil, nil, nil)
		require.NoError(t, err)
	}
}

func requireNoReadCursor(t *testing.T, store domain.Store, channelID int64, username string) {
	t.Helper()
	ident, err := store.GetIdentityByUsername(username)
	require.NoError(t, err)
	cursors, err := store.GetChannelReadCursors(channelID)
	require.NoError(t, err)
	for _, c := range cursors {
		require.NotEqual(t, ident.ID, c.IdentityID, "read cursor advanced for %s", username)
	}
}

func TestWSUnreadListAndNotifyMembership(t *testing.T) {
	forBothPolicyModes(t, func(t *testing.T, withPolicy bool) {
		env := newWSTestEnv(t)
		ids := membershipFixture(t, env.store)
		seedMessages(t, env.store, ids)
		if withPolicy {
			env.wh.SetPolicy(permissivePolicy(t))
		}
		alice := connectUser(t, env, "alice")
		bob := connectUser(t, env, "bob")
		eve := connectUser(t, env, "eve")
		root := connectUser(t, env, "root")

		for user, conn := range map[string]*websocket.Conn{"eve": eve, "root": root} {
			for _, ch := range []string{"secret", "dm-alice-bob"} {
				if user == "root" && ch == "secret" {
					continue // a super admin reads it like a public channel
				}
				res := wsReq(t, conn, "unread_messages", map[string]any{"channel": ch}, "unread-"+ch)
				require.False(t, res.OK != nil && *res.OK, "%s reads %s", user, ch)
				require.NotContains(t, fmt.Sprint(res.D), "hello", "%s reads %s", user, ch)
				requireNoReadCursor(t, env.store, ids[ch], user)

				res = wsReq(t, conn, "channel_notify", map[string]any{"channel": ch, "level": "all"}, "notify-"+ch)
				require.False(t, res.OK != nil && *res.OK, "%s notify %s", user, ch)
				requireMember(t, env.store, ids[ch], user, false)
			}
		}
		for ch := range ids {
			res := wsReq(t, bob, "unread_messages", map[string]any{"channel": ch}, "member-"+ch)
			require.Contains(t, fmt.Sprint(res.D), "hello "+ch)
		}
		res := wsReq(t, eve, "unread_messages", map[string]any{"channel": "open"}, "public")
		require.Contains(t, fmt.Sprint(res.D), "hello open")
		res = wsReq(t, root, "unread_messages", map[string]any{"channel": "secret"}, "super")
		require.Contains(t, fmt.Sprint(res.D), "hello secret")

		// Private channels are listed to their members and super admins only.
		res = wsReq(t, eve, "channel_list", nil, "list-eve")
		require.Contains(t, fmt.Sprint(res.D), "open")
		require.NotContains(t, fmt.Sprint(res.D), "secret")
		res = wsReq(t, alice, "channel_list", nil, "list-alice")
		require.Contains(t, fmt.Sprint(res.D), "secret")
	})
}

func TestMCPUnreadMembership(t *testing.T) {
	forBothPolicyModes(t, func(t *testing.T, withPolicy bool) {
		store, hub, _ := notifTestSetup(t)
		ids := membershipFixture(t, store)
		seedMessages(t, store, ids)
		srv := NewSharkfinMCP(store, hub, nil, "test")
		if withPolicy {
			srv.SetPolicy(permissivePolicy(t))
		}
		unread := func(user, ch string) *mcp.CallToolResult {
			req := mcp.CallToolRequest{}
			req.Params.Arguments = map[string]any{"channel": ch}
			ctx := context.WithValue(t.Context(), usernameKey, user)
			ctx = context.WithValue(ctx, callerKey, auth.Identity{ID: "uuid-" + user, Username: user, Type: "user"})
			res, err := srv.handleUnreadMessages(ctx, req)
			require.NoError(t, err)
			return res
		}

		for _, ch := range []string{"secret", "dm-alice-bob"} {
			require.True(t, unread("eve", ch).IsError, ch)
			requireNoReadCursor(t, store, ids[ch], "eve")
			require.False(t, unread("alice", ch).IsError, ch)
		}
		require.False(t, unread("eve", "open").IsError)
	})
}

func TestRESTListAndNotifyMembership(t *testing.T) {
	forBothPolicyModes(t, func(t *testing.T, withPolicy bool) {
		store, hub, _ := notifTestSetup(t)
		ids := membershipFixture(t, store)
		rest := NewRESTHandler(store, hub, nil)
		if withPolicy {
			rest.SetPolicy(permissivePolicy(t))
		}
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
		mux.HandleFunc("PUT /api/v1/channels/{channel}/notify", rest.handleSetChannelNotify)

		do := func(user, method, path, body string) (int, string) {
			req := httptest.NewRequest(method, path, strings.NewReader(body))
			req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
				ID: "uuid-" + user, Username: user, DisplayName: user, Type: "user",
			}))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			return rec.Code, rec.Body.String()
		}

		for _, user := range []string{"eve", "root"} {
			for _, ch := range []string{"secret", "dm-alice-bob"} {
				super := user == "root" && ch == "secret"
				want := http.StatusForbidden
				if super {
					want = http.StatusOK
				}
				code, _ := do(user, http.MethodPut, "/api/v1/channels/"+ch+"/notify", `{"level":"all"}`)
				require.Equal(t, want, code, "%s notify %s", user, ch)
				requireMember(t, store, ids[ch], user, super)
			}
			code, body := do(user, http.MethodGet, "/api/v1/channels", "")
			require.Equal(t, http.StatusOK, code)
			require.Contains(t, body, `"open"`)
			require.Equal(t, user == "root", strings.Contains(body, `"secret"`), "%s lists secret", user)
		}
		_, body := do("alice", http.MethodGet, "/api/v1/channels", "")
		require.Contains(t, body, `"secret"`)
	})
}
