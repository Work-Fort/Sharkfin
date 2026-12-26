// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestSuperAdminBootstrapAndProtectionInvariants(t *testing.T) {
	store, hub, _ := notifTestSetup(t)

	ownerSub := "11111111-2222-3333-4444-555555555555"
	boot := auth.ParseBootstrapSuperAdmins(ownerSub)

	// Active policy does NOT list ownerSub at all (and lists owner under "human" by username if present),
	// plus denies everyone on #vault.
	polDir := t.TempDir()
	polPath := filepath.Join(polDir, "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"groups": {
			"admin": ["infra"],
			"human": ["owner", "bob"]
		},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "vault", "read": ["nobody"]}
		]
	}`), 0600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer polRel.Close()

	_, err = store.CreateChannel("vault", false, nil, "channel")
	require.NoError(t, err)

	sessions := auth.NewSessionManager(store, 24*time.Hour)
	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(polRel)
	rest.SetSessions(sessions)
	rest.SetBootstrapSuperAdmins(boot)

	mcpSrv := NewSharkfinMCP(store, hub, nil, "test")
	mcpSrv.SetPolicy(polRel)
	mcpSrv.SetBootstrapSuperAdmins(boot)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/roles", rest.handleAdminListRoles)
	mux.HandleFunc("PUT /api/v1/admin/identities/{username}/role", rest.handleAdminSetUserRole)
	mux.HandleFunc("PUT /api/v1/admin/identities/{username}/type", rest.handleAdminSetUserType)
	mux.HandleFunc("DELETE /api/v1/admin/identities/{username}/sessions", rest.handleAdminRevokeUserSessions)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	mux.HandleFunc("POST /api/v1/channels/{channel}/join", rest.handleJoinChannel)
	mux.HandleFunc("POST /api/v1/auth/session", rest.handleCreateSession)

	doReq := func(method, target, body string, ident auth.Identity) *httptest.ResponseRecorder {
		rBody := bytes.NewReader([]byte(body))
		if body == "" {
			rBody = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, target, rBody)
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), ident))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	ownerAuth := auth.Identity{ID: ownerSub, Username: "owner", DisplayName: "Owner", Type: "user", AuthMethod: "oidc"}
	infraAuth := auth.Identity{ID: "uuid-infra", Username: "infra", DisplayName: "Infra", Type: "user", AuthMethod: "oidc"}
	bobAuth := auth.Identity{ID: "uuid-bob", Username: "bob", DisplayName: "Bob", Type: "user", AuthMethod: "oidc"}
	spoofAuth := auth.Identity{ID: "uuid-attacker", Username: ownerSub, DisplayName: "Spoof", Type: "user", AuthMethod: "oidc"}

	// 1. Spoofing ownerSub as a username must NOT match bootstrap super_admin (denied by policy too).
	require.Equal(t, http.StatusForbidden, doReq(http.MethodGet, "/api/v1/admin/roles", "", spoofAuth).Code)

	// 2. Bootstrap super_admin breaks glass even without explicit policy rules, gets role=super_admin, and accesses #vault.
	rolesRec := doReq(http.MethodGet, "/api/v1/admin/roles", "", ownerAuth)
	require.Equal(t, http.StatusOK, rolesRec.Code)
	ownerIdent, err := store.GetIdentityByUsername("owner")
	require.NoError(t, err)
	require.Equal(t, domain.RoleSuperAdmin, ownerIdent.Role)
	require.Equal(t, http.StatusOK, doReq(http.MethodGet, "/api/v1/channels/vault/messages", "", ownerAuth).Code)
	// Reading breaks glass; to post to a private channel, a super admin joins first.
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPost, "/api/v1/channels/vault/messages", `{"body":"owner note"}`, ownerAuth).Code)
	require.Equal(t, http.StatusOK, doReq(http.MethodPost, "/api/v1/channels/vault/join", "", ownerAuth).Code)
	require.Equal(t, http.StatusCreated, doReq(http.MethodPost, "/api/v1/channels/vault/messages", `{"body":"owner note"}`, ownerAuth).Code)

	// Create sf_sess_ / sfk_ style session for owner and confirm session auth retains super_admin group & #vault access.
	sessRec := doReq(http.MethodPost, "/api/v1/auth/session", "", ownerAuth)
	require.Equal(t, http.StatusCreated, sessRec.Code)
	var sessBody struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(sessRec.Body.Bytes(), &sessBody))
	validatedIdent, _, err := sessions.Validate(sessBody.Token)
	require.NoError(t, err)
	require.Contains(t, validatedIdent.Groups, domain.RoleSuperAdmin)
	require.Equal(t, http.StatusOK, doReq(http.MethodGet, "/api/v1/channels/vault/messages", "", validatedIdent).Code)

	// Provision infra (admin) and bob (user + a session to test admin revocation on normal user).
	require.Equal(t, http.StatusOK, doReq(http.MethodGet, "/api/v1/admin/roles", "", infraAuth).Code)
	infraIdent, err := store.GetIdentityByUsername("infra")
	require.NoError(t, err)
	require.Equal(t, domain.RoleAdmin, infraIdent.Role)
	require.Equal(t, http.StatusCreated, doReq(http.MethodPost, "/api/v1/auth/session", "", bobAuth).Code)

	// Also verify provisionCaller never downgrades a non-bootstrap DB super_admin even when policy says "human".
	_, err = store.UpsertIdentity("uuid-coowner", "coowner", "CoOwner", "user", domain.RoleUser)
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("coowner", domain.RoleSuperAdmin))
	coownerAuth := auth.Identity{ID: "uuid-coowner", Username: "coowner", Type: "user", AuthMethod: "mtls"}
	coownerCaller, coownerIdent, err := provisionCaller(auth.ContextWithIdentity(t.Context(), coownerAuth), store, polRel, boot)
	require.NoError(t, err)
	require.Equal(t, domain.RoleSuperAdmin, coownerIdent.Role)
	require.Contains(t, coownerCaller.Groups, domain.RoleSuperAdmin)

	// Spoofing a stored super_admin username with a mismatched AuthID must STILL be rejected.
	spoofCoowner := auth.Identity{ID: "uuid-attacker", Username: "coowner", Type: "user", AuthMethod: "oidc"}
	_, _, err = provisionCaller(auth.ContextWithIdentity(t.Context(), spoofCoowner), store, polRel, boot)
	require.ErrorIs(t, err, domain.ErrIdentityConflict)

	// 3. Admin ("infra") CANNOT modify/demote/escalate/type-edit/revoke-sessions for any super_admin, nor delete/revoke super_admin role.
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/admin/identities/owner/role", `{"role":"user"}`, infraAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/admin/identities/coowner/role", `{"role":"admin"}`, infraAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/admin/identities/bob/role", `{"role":"super_admin"}`, infraAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/admin/identities/infra/role", `{"role":"super_admin"}`, infraAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/admin/identities/owner/type", `{"type":"agent"}`, infraAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodDelete, "/api/v1/admin/identities/owner/sessions", "", infraAuth).Code)

	// Owner's session must still validate cleanly after admin's rejected revocation attempt.
	_, _, err = sessions.Validate(sessBody.Token)
	require.NoError(t, err)

	// MCP guards for admin ("infra"): set_role, delete_role, revoke_permission targeting super_admin must all fail cleanly.
	infraMCPCtx := context.WithValue(t.Context(), usernameKey, "infra")
	setReq := mcp.CallToolRequest{}
	setReq.Params.Arguments = map[string]any{"username": "owner", "role": "user"}
	setRes, err := mcpSrv.handleSetRole(infraMCPCtx, setReq)
	require.NoError(t, err)
	require.True(t, setRes.IsError)

	delRoleReq := mcp.CallToolRequest{}
	delRoleReq.Params.Arguments = map[string]any{"name": domain.RoleSuperAdmin}
	delRes, err := mcpSrv.handleDeleteRole(infraMCPCtx, delRoleReq)
	require.NoError(t, err)
	require.True(t, delRes.IsError)

	revPermReq := mcp.CallToolRequest{}
	revPermReq.Params.Arguments = map[string]any{"role": domain.RoleSuperAdmin, "permission": "manage_roles"}
	revRes, err := mcpSrv.handleRevokePermission(infraMCPCtx, revPermReq)
	require.NoError(t, err)
	require.True(t, revRes.IsError)

	// 4. Admin CAN still manage non-super_admin users/agents (role, type, session revocation).
	require.Equal(t, http.StatusOK, doReq(http.MethodPut, "/api/v1/admin/identities/bob/role", `{"role":"agent"}`, infraAuth).Code)
	require.Equal(t, http.StatusOK, doReq(http.MethodPut, "/api/v1/admin/identities/bob/type", `{"type":"agent"}`, infraAuth).Code)
	require.Equal(t, http.StatusNoContent, doReq(http.MethodDelete, "/api/v1/admin/identities/bob/sessions", "", infraAuth).Code)

	// 5. super_admin ("owner") CAN demote non-bootstrap "coowner", CANNOT demote bootstrap "owner" or the last super_admin.
	require.Equal(t, http.StatusOK, doReq(http.MethodPut, "/api/v1/admin/identities/coowner/role", `{"role":"admin"}`, ownerAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/admin/identities/owner/role", `{"role":"admin"}`, ownerAuth).Code)

	// Last non-bootstrap super_admin protection (without bootstrap allowlist on handler):
	restNoBoot := NewRESTHandler(store, hub, nil)
	restNoBoot.SetPolicy(polRel)
	muxNoBoot := http.NewServeMux()
	muxNoBoot.HandleFunc("PUT /api/v1/admin/identities/{username}/role", restNoBoot.handleAdminSetUserRole)
	reqLast := httptest.NewRequest(http.MethodPut, "/api/v1/admin/identities/owner/role", bytes.NewReader([]byte(`{"role":"admin"}`)))
	reqLast = reqLast.WithContext(auth.ContextWithIdentity(reqLast.Context(), ownerAuth))
	recLast := httptest.NewRecorder()
	muxNoBoot.ServeHTTP(recLast, reqLast)
	require.Equal(t, http.StatusBadRequest, recLast.Code)
}
