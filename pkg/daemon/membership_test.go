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

			// Without a policy private channels are members only. An active
			// policy decides instead, which keeps super_admin break-glass.
			wantPrivate := http.StatusForbidden
			if withPolicy {
				wantPrivate = http.StatusCreated
			}
			require.Equal(t, wantPrivate, send("eve", "secret"))
			require.Equal(t, wantPrivate, send("root", "secret"))

			// Self-join is for public channels only.
			for _, user := range []string{"eve", "root"} {
				for _, ch := range []string{"secret", "dm-alice-bob"} {
					require.Equal(t, http.StatusForbidden, join(user, ch), "%s joins %s", user, ch)
					requireMember(t, store, ids[ch], user, false)
				}
			}
			require.Equal(t, http.StatusOK, join("eve", "open"))
			requireMember(t, store, ids["open"], "eve", true)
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
