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

func TestMCPRoleToolsNeedSuperAdmin(t *testing.T) {
	f := newGuardFixture(t)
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
	for _, c := range calls {
		res := f.tool("infra", c.tool, c.args)
		require.True(t, res.IsError, "%s %v", c.tool, c.args)
		require.Contains(t, res.Content[0].(mcp.TextContent).Text, "only super_admin", c.tool)
	}
	perms, err := f.store.GetRolePermissions("helper")
	require.NoError(t, err)
	require.Empty(t, perms)

	for _, c := range calls {
		res := f.tool("root", c.tool, c.args)
		require.False(t, res.IsError, "%s %v: %v", c.tool, c.args, res.Content)
	}
	// The built-in administrator roles stay as they are for everyone.
	for _, role := range []string{domain.RoleAdmin, domain.RoleSuperAdmin} {
		require.True(t, f.tool("root", "delete_role", map[string]any{"name": role}).IsError)
		require.True(t, f.tool("root", "revoke_permission", map[string]any{"role": role, "permission": "manage_roles"}).IsError)
	}
	perms, err = f.store.GetRolePermissions(domain.RoleAdmin)
	require.NoError(t, err)
	require.Contains(t, perms, "manage_roles")
}

func TestDelegatedAdminCannotAssignProtectedRoles(t *testing.T) {
	f := newGuardFixture(t)
	for _, role := range []string{domain.RoleSuperAdmin, domain.RoleAdmin, "keeper"} {
		rec := f.rest("infra", http.MethodPut, "/api/v1/admin/identities/bob/role", `{"role":"`+role+`"}`)
		require.Equal(t, http.StatusForbidden, rec.Code, role)
		require.True(t, f.tool("infra", "set_role", map[string]any{"username": "bob", "role": role}).IsError, role)
	}
	bob, err := f.store.GetIdentityByUsername("bob")
	require.NoError(t, err)
	require.Equal(t, domain.RoleUser, bob.Role)

	require.Equal(t, http.StatusOK, f.rest("infra", http.MethodPut, "/api/v1/admin/identities/bob/role", `{"role":"helper"}`).Code)
	require.False(t, f.tool("infra", "set_role", map[string]any{"username": "bob", "role": "agent"}).IsError)
	require.Equal(t, http.StatusOK, f.rest("root", http.MethodPut, "/api/v1/admin/identities/bob/role", `{"role":"admin"}`).Code)
	require.False(t, f.tool("root", "set_role", map[string]any{"username": "bob", "role": "keeper"}).IsError)
}

func TestDelegatedAdminCannotModifyAdministrators(t *testing.T) {
	f := newGuardFixture(t)
	calls := []struct{ method, action, body string }{
		{http.MethodPut, "role", `{"role":"user"}`},
		{http.MethodPut, "type", `{"type":"agent"}`},
		{http.MethodPost, "deactivate", ""},
		{http.MethodPost, "reactivate", ""},
		{http.MethodDelete, "sessions", ""},
	}
	for _, target := range []string{"root", "boss", "keeper", "listed", "boot"} {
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
	for _, c := range calls {
		path := "/api/v1/admin/identities/%s/" + c.action
		rec := f.rest("infra", c.method, strings.Replace(path, "%s", "bob", 1), c.body)
		require.Less(t, rec.Code, 300, "delegated admin on bob: %s: %s", c.action, rec.Body)
		rec = f.rest("root", c.method, strings.Replace(path, "%s", "boss", 1), c.body)
		require.Less(t, rec.Code, 300, "super_admin on boss: %s: %s", c.action, rec.Body)
	}
}

func TestServerSettingsWritesNeedSuperAdmin(t *testing.T) {
	f := newGuardFixture(t)
	const body = `{"key":"session_ttl","value":"2h"}`
	args := map[string]any{"key": domain.SettingSessionTTL, "value": "2h"}

	require.Equal(t, http.StatusForbidden, f.rest("infra", http.MethodPut, "/api/v1/admin/settings", body).Code)
	require.True(t, f.tool("infra", "settings_set", args).IsError)
	settings, err := ServerSettings(f.store)
	require.NoError(t, err)
	require.NotContains(t, settings, domain.SettingSessionTTL)

	require.Equal(t, http.StatusOK, f.rest("infra", http.MethodGet, "/api/v1/admin/settings", "").Code)
	require.False(t, f.tool("infra", "settings_get", nil).IsError)
	require.Equal(t, http.StatusOK, f.rest("root", http.MethodPut, "/api/v1/admin/settings", body).Code)
	require.False(t, f.tool("root", "settings_set", args).IsError)
}
