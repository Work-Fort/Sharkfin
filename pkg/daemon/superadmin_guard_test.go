// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type guardFixture struct {
	store domain.Store
	rest  func(actor, method, path, body string) *httptest.ResponseRecorder
	tool  func(actor, name string, args map[string]any) *mcp.CallToolResult
}

// newGuardFixture has root (super_admin), infra and boss (admin), keeper (a
// custom role with manage_roles), bob (user), and two administrators whose
// stored role is still user: listed by policy, boot by the bootstrap list.
func newGuardFixture(t *testing.T) guardFixture {
	t.Helper()
	store, hub, _ := notifTestSetup(t)
	pol, err := policy.Parse([]byte(`{"groups": {
		"super_admin": ["root"], "admin": ["infra", "boss", "listed"], "human": ["bob"]
	}}`))
	require.NoError(t, err)
	polRel := policy.NewDynamicReloader(pol, []byte(`{}`))
	const bootSub = "11111111-2222-3333-4444-555555555555"
	boot := auth.ParseBootstrapSuperAdmins(bootSub)

	require.NoError(t, store.CreateRole("keeper"))
	require.NoError(t, store.GrantPermission("keeper", "manage_roles"))
	require.NoError(t, store.CreateRole("helper"))
	require.NoError(t, store.CreateRole("spare"))
	for name, role := range map[string]string{
		"root": domain.RoleSuperAdmin, "infra": domain.RoleAdmin, "boss": domain.RoleAdmin,
		"keeper": "keeper", "listed": domain.RoleUser, "boot": domain.RoleUser, "bob": domain.RoleUser,
	} {
		sub := "sub-" + name
		if name == "boot" {
			sub = bootSub
		}
		_, err := store.UpsertIdentity(sub, name, name, "user", role)
		require.NoError(t, err)
		require.NoError(t, store.SetUserRole(name, role))
	}

	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(polRel)
	rest.SetBootstrapSuperAdmins(boot)
	rest.SetSessions(auth.NewSessionManager(store, time.Hour))
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v1/admin/settings", rest.handleAdminSetSetting)
	mux.HandleFunc("GET /api/v1/admin/settings", rest.handleAdminGetSettings)
	mux.HandleFunc("PUT /api/v1/admin/identities/{username}/role", rest.handleAdminSetUserRole)
	mux.HandleFunc("PUT /api/v1/admin/identities/{username}/type", rest.handleAdminSetUserType)
	mux.HandleFunc("POST /api/v1/admin/identities/{username}/deactivate", rest.handleAdminDeactivateIdentity)
	mux.HandleFunc("POST /api/v1/admin/identities/{username}/reactivate", rest.handleAdminReactivateIdentity)
	mux.HandleFunc("DELETE /api/v1/admin/identities/{username}/sessions", rest.handleAdminRevokeUserSessions)

	srv := NewSharkfinMCP(store, hub, nil, "test")
	srv.SetPolicy(polRel)
	srv.SetBootstrapSuperAdmins(boot)

	ctxFor := func(actor string) context.Context {
		return auth.ContextWithIdentity(t.Context(), auth.Identity{ID: "sub-" + actor, Username: actor, Type: "user"})
	}
	return guardFixture{
		store: store,
		rest: func(actor, method, path, body string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctxFor(actor))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			return rec
		},
		tool: func(actor, name string, args map[string]any) *mcp.CallToolResult {
			t.Helper()
			tool := srv.Server().GetTool(name)
			require.NotNil(t, tool, name)
			req := mcp.CallToolRequest{}
			req.Params.Name = name
			req.Params.Arguments = args
			// Through the middleware, as a real call is.
			res, err := srv.authMiddleware(tool.Handler)(ctxFor(actor), req)
			require.NoError(t, err)
			return res
		},
	}
}

// makeOperator gives username a role with every stored permission of the admin
// role, without making them an admin.
func makeOperator(t *testing.T, store domain.Store, username string) {
	t.Helper()
	perms, err := store.GetRolePermissions(domain.RoleAdmin)
	require.NoError(t, err)
	require.NoError(t, store.CreateRole("operator"))
	for _, p := range perms {
		require.NoError(t, store.GrantPermission("operator", p))
	}
	require.NoError(t, store.SetUserRole(username, "operator"))
}

func TestAdminManagesRoles(t *testing.T) {
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"create_role", map[string]any{"name": "fresh"}},
		{"grant_permission", map[string]any{"role": "helper", "permission": "manage_roles"}},
		{"grant_permission", map[string]any{"role": "helper", "permission": "history"}},
		{"revoke_permission", map[string]any{"role": "helper", "permission": "history"}},
		{"delete_role", map[string]any{"name": "spare"}},
	}
	for _, who := range []string{"infra", "root"} {
		f := newGuardFixture(t)
		for _, c := range calls {
			res := f.tool("bob", c.tool, c.args)
			require.True(t, res.IsError, "%s %v", c.tool, c.args)
			require.Contains(t, res.Content[0].(mcp.TextContent).Text, "permission denied", c.tool)
			res = f.tool(who, c.tool, c.args)
			require.False(t, res.IsError, "%s: %s %v: %v", who, c.tool, c.args, res.Content)
		}
		perms, err := f.store.GetRolePermissions("helper")
		require.NoError(t, err)
		require.Equal(t, []string{"manage_roles"}, perms)
		// The built-in administrator roles stay as they are for everyone.
		for _, role := range []string{domain.RoleAdmin, domain.RoleSuperAdmin} {
			require.True(t, f.tool(who, "delete_role", map[string]any{"name": role}).IsError)
			require.True(t, f.tool(who, "revoke_permission", map[string]any{"role": role, "permission": "manage_roles"}).IsError)
			perms, err := f.store.GetRolePermissions(role)
			require.NoError(t, err)
			require.Contains(t, perms, "manage_roles")
		}
		res := f.tool(who, "grant_permission", map[string]any{"role": domain.RoleSuperAdmin, "permission": "history"})
		require.Equal(t, who == "infra", res.IsError, who)
	}
}

func TestAdminAssignsRolesExceptSuperAdmin(t *testing.T) {
	f := newGuardFixture(t)
	const path = "/api/v1/admin/identities/bob/role"
	for _, role := range []string{domain.RoleAdmin, "keeper", "helper", domain.RoleUser} {
		rec := f.rest("infra", http.MethodPut, path, `{"role":"`+role+`"}`)
		require.Equal(t, http.StatusOK, rec.Code, "%s: %s", role, rec.Body)
		require.False(t, f.tool("infra", "set_role", map[string]any{"username": "bob", "role": role}).IsError, role)
	}
	require.Equal(t, http.StatusForbidden, f.rest("infra", http.MethodPut, path, `{"role":"super_admin"}`).Code)
	require.True(t, f.tool("infra", "set_role", map[string]any{"username": "bob", "role": "super_admin"}).IsError)
	bob, err := f.store.GetIdentityByUsername("bob")
	require.NoError(t, err)
	require.Equal(t, domain.RoleUser, bob.Role)
	require.Equal(t, http.StatusOK, f.rest("root", http.MethodPut, path, `{"role":"super_admin"}`).Code)
}

func TestAdminModifiesEveryoneButSuperAdmins(t *testing.T) {
	f := newGuardFixture(t)
	calls := []struct{ method, action, body string }{
		{http.MethodPut, "role", `{"role":"user"}`},
		{http.MethodPut, "type", `{"type":"agent"}`},
		{http.MethodPost, "deactivate", ""},
		{http.MethodPost, "reactivate", ""},
		{http.MethodDelete, "sessions", ""},
	}
	// keyed is a super admin through the scope of an API key only.
	keyed, err := f.store.UpsertIdentity("sub-keyed", "keyed", "keyed", "agent", domain.RoleAgent)
	require.NoError(t, err)
	_, key, err := auth.NewAPIKey(keyed.ID, "k", []string{"super_admin"}, time.Time{})
	require.NoError(t, err)
	require.NoError(t, f.store.CreateAPIKey(key))

	for _, target := range []string{"root", "boot", "keyed"} {
		before, err := f.store.GetIdentityByUsername(target)
		require.NoError(t, err)
		for _, c := range calls {
			rec := f.rest("infra", c.method, "/api/v1/admin/identities/"+target+"/"+c.action, c.body)
			require.Equal(t, http.StatusForbidden, rec.Code, "%s %s", target, c.action)
		}
		require.True(t, f.tool("infra", "set_role", map[string]any{"username": target, "role": "user"}).IsError, target)
		after, err := f.store.GetIdentityByUsername(target)
		require.NoError(t, err)
		require.Equal(t, before, after)
	}
	for _, target := range []string{"boss", "keeper", "listed", "bob"} {
		for _, c := range calls {
			rec := f.rest("infra", c.method, "/api/v1/admin/identities/"+target+"/"+c.action, c.body)
			require.Less(t, rec.Code, 300, "%s %s: %s", target, c.action, rec.Body)
		}
	}
}

func TestServerSettingsWritesNeedAdmin(t *testing.T) {
	f := newGuardFixture(t)
	const body = `{"key":"session_ttl","value":"2h"}`
	args := map[string]any{"key": domain.SettingSessionTTL, "value": "2h"}

	require.Equal(t, http.StatusForbidden, f.rest("bob", http.MethodPut, "/api/v1/admin/settings", body).Code)
	require.True(t, f.tool("bob", "settings_set", args).IsError)
	settings, err := ServerSettings(f.store)
	require.NoError(t, err)
	require.NotContains(t, settings, domain.SettingSessionTTL)

	for _, who := range []string{"infra", "root"} {
		require.Equal(t, http.StatusOK, f.rest(who, http.MethodPut, "/api/v1/admin/settings", body).Code, who)
		require.False(t, f.tool(who, "settings_set", args).IsError, who)
	}
}
