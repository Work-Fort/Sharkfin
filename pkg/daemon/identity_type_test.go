// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestProvisionCallerIdentityType(t *testing.T) {
	const polDoc = `{
		"groups": {"agent-operations": ["flow-bot"], "crew": ["lone-bot", "kaz"]},
		"channels": [{"channel": "*", "read": ["*"], "write": ["*"]}]
	}`
	polPath := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(polDoc), 0600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer polRel.Close()

	tests := []struct {
		name, username, method, asserted string
		pol                              *policy.Reloader
		wantType, wantRole               string
	}{
		{"mtls keeps service, role untouched without a policy", "flow-bot", auth.AuthMethodMTLS, "agent", nil, "service", "agent"},
		{"mtls keeps service, policy group decides the role", "flow-bot", auth.AuthMethodMTLS, "agent", polRel, "service", "agent"},
		{"mtls keeps service, bot role without a role group", "lone-bot", auth.AuthMethodMTLS, "agent", polRel, "service", "bot"},
		{"oidc type still wins", "kaz", "oidc", "user", polRel, "user", "user"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, _, _ := notifTestSetup(t)
			_, err := store.UpsertIdentity("first", "first", "First", "user", "admin") // first identity becomes admin
			require.NoError(t, err)
			ctx := auth.ContextWithIdentity(t.Context(), auth.Identity{
				ID: "id:" + tt.username, Username: tt.username, Type: tt.asserted, AuthMethod: tt.method,
			})

			_, ident, err := provisionCaller(ctx, store, tt.pol)
			require.NoError(t, err)
			require.Equal(t, tt.asserted, ident.Type, "a new identity gets the asserted type")

			require.NoError(t, store.SetUserType(tt.username, domain.IdentityTypeService))
			for range 2 {
				caller, ident, err := provisionCaller(ctx, store, tt.pol)
				require.NoError(t, err)
				require.Equal(t, tt.wantType, caller.Type)
				require.Equal(t, tt.wantType, ident.Type)
				require.Equal(t, tt.wantRole, ident.Role)
				for _, perm := range []string{"send_message", "history", "channel_list", "join_channel"} {
					ok, err := store.HasPermission(tt.username, perm)
					require.NoError(t, err)
					require.True(t, ok, perm)
				}
			}

			require.NoError(t, store.SetUserType(tt.username, domain.IdentityTypeAgent))
			_, ident, err = provisionCaller(ctx, store, tt.pol)
			require.NoError(t, err)
			require.Equal(t, tt.asserted, ident.Type, "the bot mark can be removed")
		})
	}
}

func TestProvisionCallerTypeNeverGrantsAdmin(t *testing.T) {
	polPath := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{"channels": [{"channel": "*", "read": ["*"], "write": ["*"]}]}`), 0600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer polRel.Close()

	for polName, pol := range map[string]*policy.Reloader{"no policy": nil, "policy": polRel} {
		for _, method := range []string{"oidc", "session", auth.AuthMethodMTLS, auth.AuthMethodPassportJWT, auth.AuthMethodPassportAPIKey} {
			for _, typ := range []string{"admin", "super_admin"} {
				t.Run(polName+"/"+method+"/"+typ, func(t *testing.T) {
					store, _, _ := notifTestSetup(t)
					_, err := store.UpsertIdentity("first", "first", "First", "user", "admin") // first identity becomes admin
					require.NoError(t, err)
					ctx := auth.ContextWithIdentity(t.Context(), auth.Identity{
						ID: "id:mallory", Username: "mallory", Type: typ, AuthMethod: method,
					})
					for range 2 {
						caller, ident, err := provisionCaller(ctx, store, pol)
						require.NoError(t, err)
						require.Equal(t, domain.RoleUser, ident.Role)
						require.Empty(t, caller.Groups)
					}
				})
			}
		}
	}
}

func TestAdminSetUserTypeValidatesAndBroadcasts(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	_, err := store.UpsertIdentity("id-admin", "admin", "Admin", "user", "admin")
	require.NoError(t, err)
	_, err = store.UpsertIdentity("mtls:flow-bot", "flow-bot", "flow-bot", "agent", "agent")
	require.NoError(t, err)
	observer := &WSClient{username: "admin", send: make(chan []byte, 64), hub: hub}
	hub.Register(observer)

	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v1/admin/identities/{username}/type", rest.handleAdminSetUserType)
	put := func(typ string) int {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/identities/flow-bot/type", strings.NewReader(`{"type":"`+typ+`"}`))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "id-admin", Username: "admin", Type: "user", AuthMethod: "oidc"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}

	for _, bad := range []string{"", "bot", "Service", "id-token"} {
		require.Equal(t, http.StatusBadRequest, put(bad), "%q", bad)
	}
	require.Empty(t, drainPresence(t, observer))

	require.Equal(t, http.StatusOK, put("service"))
	evs := drainPresence(t, observer)
	require.Equal(t, []map[string]any{{"username": "flow-bot", "status": "offline", "type": "service"}}, evs)

	require.Equal(t, http.StatusOK, put("service"))
	require.Empty(t, drainPresence(t, observer), "no event when nothing changed")
}
