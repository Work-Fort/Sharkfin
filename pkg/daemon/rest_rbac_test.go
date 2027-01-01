// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// REST channel and message endpoints must require the same role permission as
// their WS and MCP counterparts. Each case runs as a channel member whose role
// holds every permission except the one under test, then with it granted.
func TestRESTChannelMessageRBAC(t *testing.T) {
	for _, tc := range []struct {
		name, perm, method, path, body string
		status                         int // once granted
	}{
		{"list channels", "channel_list", "GET", "/api/v1/channels", "", 200},
		{"get channel", "channel_list", "GET", "/api/v1/channels/open", "", 200},
		{"list watches", "channel_list", "GET", "/api/v1/watches", "", 200},
		{"set notify", "channel_list", "PUT", "/api/v1/channels/open/notify", `{"level":"all"}`, 200},
		{"star channel", "channel_list", "PUT", "/api/v1/channels/open/star", `{"starred":true}`, 200},
		{"star dm", "dm_list", "PUT", "/api/v1/channels/dm-test/star", `{"starred":true}`, 200},
		{"create channel", "create_channel", "POST", "/api/v1/channels", `{"name":"fresh","public":true}`, 201},
		{"join", "join_channel", "POST", "/api/v1/channels/joinable/join", "", 200},
		{"send", "send_message", "POST", "/api/v1/channels/open/messages", `{"body":"hi"}`, 201},
		{"list messages", "history", "GET", "/api/v1/channels/open/messages", "", 200},
		{"get message", "history", "GET", "/api/v1/channels/open/messages/1", "", 200},
		{"read cursors", "history", "GET", "/api/v1/channels/open/read-cursors", "", 200},
		{"mark read", "mark_read", "POST", "/api/v1/channels/open/read", "", 200},
		{"list reactions", "history", "GET", "/api/v1/channels/open/messages/1/reactions", "", 200},
		{"post reaction", "send_message", "POST", "/api/v1/channels/open/messages/1/reactions", `{"emoji":"👍"}`, 200},
		{"add reaction", "send_message", "PUT", "/api/v1/channels/open/messages/1/reactions/👍", "", 200},
		{"remove reaction", "send_message", "DELETE", "/api/v1/channels/open/messages/1/reactions/👍", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := sqlitetest.Open(t)
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })

			_, err = store.UpsertIdentity("uuid-owner", "owner", "Owner", "user", "user")
			require.NoError(t, err)
			bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
			require.NoError(t, err)
			openID, err := store.CreateChannel("open", true, []string{bob.ID}, "channel")
			require.NoError(t, err)
			_, err = store.CreateChannel("joinable", true, nil, "channel")
			require.NoError(t, err)
			_, err = store.CreateChannel("dm-test", false, []string{bob.ID}, "dm")
			require.NoError(t, err)
			_, _, err = store.SendMessage(openID, bob.ID, "hello", nil, nil, nil)
			require.NoError(t, err)

			require.NoError(t, store.CreateRole("limited"))
			all, err := store.GetRolePermissions("admin")
			require.NoError(t, err)
			require.Contains(t, all, tc.perm)
			for _, p := range all {
				// rename_channel alone also allows GET /channels/{channel}; see
				// TestRESTGetChannelRenamePermission.
				// manage_roles includes every other permission.
				if p != tc.perm && p != "manage_roles" && (tc.name != "get channel" || p != "rename_channel") {
					require.NoError(t, store.GrantPermission("limited", p))
				}
			}
			require.NoError(t, store.SetUserRole("bob", "limited"))

			mux := restRBACMux(NewRESTHandler(store, NewHub(nil), nil))
			do := func() *httptest.ResponseRecorder {
				return restRBACDo(mux, "bob", "user", tc.method, tc.path, tc.body)
			}

			rec := do()
			require.Equal(t, http.StatusForbidden, rec.Code, "without %s: %s", tc.perm, rec.Body)
			require.Contains(t, rec.Body.String(), fmt.Sprintf("permission denied: %s", tc.perm))

			require.NoError(t, store.GrantPermission("limited", tc.perm))
			rec = do()
			require.Equal(t, tc.status, rec.Code, "with %s: %s", tc.perm, rec.Body)
		})
	}
}

// Without an active policy the role decides who may create channels over REST.
// With one, the policy's channel "manage" grant decides instead (ADR 0047).
func TestRESTCreateChannelRBAC(t *testing.T) {
	const pol = `{
		"groups": {"builders": ["managed"]},
		"channels": [
			{"channel": "*", "read": ["*"], "write": ["*"]},
			{"channel": "proj-*", "manage": ["group:builders"]}
		]
	}`
	for _, tc := range []struct {
		name, user, role, policy, channel string
		status                            int
		body                              string
	}{
		{"no policy, user", "u", "user", "", "proj-a", 403, "permission denied: create_channel"},
		{"no policy, agent", "a", "agent", "", "proj-a", 403, "permission denied: create_channel"},
		{"no policy, bot", "b", "bot", "", "proj-a", 201, "proj-a"},
		{"no policy, admin", "root", "admin", "", "proj-a", 201, "proj-a"},
		{"policy, agent with manage", "managed", "agent", pol, "proj-a", 201, "proj-a"},
		{"policy, agent with manage on other channels", "managed", "agent", pol, "other", 403, "permission denied by policy: manage other"},
		{"policy, agent without manage", "a", "agent", pol, "proj-a", 403, "permission denied by policy: manage proj-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := sqlitetest.Open(t)
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			_, err = store.UpsertIdentity("uuid-owner", "owner", "Owner", "user", "user")
			require.NoError(t, err)
			_, err = store.UpsertIdentity("uuid-"+tc.user, tc.user, tc.user, "agent", tc.role)
			require.NoError(t, err)
			require.NoError(t, store.SetUserRole(tc.user, tc.role))

			rest := NewRESTHandler(store, NewHub(nil), nil)
			if tc.policy != "" {
				path := filepath.Join(t.TempDir(), "permissions.hujson")
				require.NoError(t, os.WriteFile(path, []byte(tc.policy), 0o600))
				rel, err := policy.NewReloader(t.Context(), path, 0)
				require.NoError(t, err)
				t.Cleanup(func() { rel.Close() })
				rest.SetPolicy(rel)
			}

			rec := restRBACDo(restRBACMux(rest), tc.user, "agent", "POST", "/api/v1/channels", fmt.Sprintf(`{"name":%q,"public":true}`, tc.channel))
			require.Equal(t, tc.status, rec.Code, rec.Body)
			require.Contains(t, rec.Body.String(), tc.body)

			ident, err := store.GetIdentityByUsername(tc.user)
			require.NoError(t, err)
			require.Equal(t, tc.role, ident.Role, "the request must run with the role under test")
		})
	}
}

// Rename tooling looks channels up by UUID or name first, so rename_channel is
// enough for GET /channels/{channel}, but not for listing channels.
func TestRESTGetChannelRenamePermission(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	_, err = store.UpsertIdentity("uuid-owner", "owner", "Owner", "user", "user")
	require.NoError(t, err)
	_, err = store.UpsertIdentity("uuid-tool", "tool", "Tool", "user", "user")
	require.NoError(t, err)
	_, err = store.CreateChannel("open", true, nil, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("secret", false, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, store.CreateRole("renamer"))
	require.NoError(t, store.SetUserRole("tool", "renamer"))

	mux := restRBACMux(NewRESTHandler(store, NewHub(nil), nil))
	get := func(path string) int { return restRBACDo(mux, "tool", "user", "GET", path, "").Code }

	require.Equal(t, http.StatusForbidden, get("/api/v1/channels/open"), "neither permission")
	require.NoError(t, store.GrantPermission("renamer", "rename_channel"))
	require.Equal(t, http.StatusOK, get("/api/v1/channels/open"))
	require.Equal(t, http.StatusOK, get("/api/v1/channels/secret"))
	require.Equal(t, http.StatusForbidden, get("/api/v1/channels"))
}

func TestRESTAttachmentReadRBAC(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	f.routeGetAttachment()
	code, att := f.upload(t, "alice", "open", "a.png", "image/png", testPNG(t, 2, 2))
	require.Equal(t, http.StatusCreated, code)

	require.NoError(t, f.store.CreateRole("limited"))
	all, err := f.store.GetRolePermissions("admin")
	require.NoError(t, err)
	for _, p := range all {
		if p != "history" && p != "manage_roles" {
			require.NoError(t, f.store.GrantPermission("limited", p))
		}
	}
	require.NoError(t, f.store.SetUserRole("alice", "limited"))

	check := func(status int, contains string) {
		t.Helper()
		rec := f.do("alice", "POST", "/api/v1/attachments/urls", strings.NewReader(fmt.Sprintf(`{"ids":[%q]}`, att.Id)), nil)
		require.Equal(t, status, rec.Code, "urls: %s", rec.Body)
		require.Contains(t, rec.Body.String(), contains)
		rec = f.do("alice", "GET", "/api/v1/attachments/"+att.Id, nil, nil)
		require.Equal(t, status, rec.Code, "get: %s", rec.Body)
		require.Contains(t, rec.Body.String(), contains)
	}
	check(http.StatusForbidden, "permission denied: history")
	require.NoError(t, f.store.GrantPermission("limited", "history"))
	check(http.StatusOK, att.Id)
}

func restRBACDo(mux *http.ServeMux, user, typ, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
		ID: "uuid-" + user, Username: user, DisplayName: user, Type: typ,
	}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func restRBACMux(rest *RESTHandler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
	mux.HandleFunc("POST /api/v1/channels", rest.handleCreateChannel)
	mux.HandleFunc("GET /api/v1/channels/{channel}", rest.handleGetChannel)
	mux.HandleFunc("GET /api/v1/watches", rest.handleListWatches)
	mux.HandleFunc("POST /api/v1/channels/{channel}/join", rest.handleJoinChannel)
	mux.HandleFunc("PUT /api/v1/channels/{channel}/notify", rest.handleSetChannelNotify)
	mux.HandleFunc("PUT /api/v1/channels/{channel}/star", rest.handleSetChannelStar)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}", rest.handleGetMessageBySeq)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}/reactions", rest.handleListReactions)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/reactions", rest.handlePostReaction)
	mux.HandleFunc("PUT /api/v1/channels/{channel}/messages/{seq}/reactions/{emoji}", rest.handleAddReaction)
	mux.HandleFunc("DELETE /api/v1/channels/{channel}/messages/{seq}/reactions/{emoji}", rest.handleRemoveReaction)
	mux.HandleFunc("GET /api/v1/channels/{channel}/read-cursors", rest.handleGetReadCursors)
	mux.HandleFunc("POST /api/v1/channels/{channel}/read", rest.handleMarkRead)
	return mux
}
