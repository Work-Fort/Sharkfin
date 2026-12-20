// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

// REST channel and message endpoints must require the same role permission as
// their WS and MCP counterparts. Each case runs as a channel member whose role
// holds every permission except the one under test, then with it granted.
//
// Audit repro for wi_cbad8b2e: it fails until the handlers enforce the
// permissions, so it is skipped unless SHARKFIN_RBAC_REPRO=1.
func TestRESTChannelMessageRBAC(t *testing.T) {
	if os.Getenv("SHARKFIN_RBAC_REPRO") == "" {
		t.Skip("wi_cbad8b2e: REST does not enforce these role permissions yet; set SHARKFIN_RBAC_REPRO=1 to reproduce")
	}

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
			store, err := sqlite.Open(":memory:")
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
				if p != tc.perm {
					require.NoError(t, store.GrantPermission("limited", p))
				}
			}
			require.NoError(t, store.SetUserRole("bob", "limited"))

			mux := restRBACMux(NewRESTHandler(store, NewHub(nil), nil))
			do := func() *httptest.ResponseRecorder {
				req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
				req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
					ID: "uuid-bob", Username: "bob", DisplayName: "Bob", Type: "user",
				}))
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				return rec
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
