// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type keyFixture struct {
	store    domain.Store
	rest     *RESTHandler
	policy   *policy.Reloader
	sessions *auth.SessionManager
	do       func(token, method, path, body string) (int, []byte)
	root     string // super_admin key
	flow     string // admin key
}

func newKeyFixture(t *testing.T) keyFixture {
	t.Helper()
	store, hub, _ := notifTestSetup(t)
	sessions := auth.NewSessionManager(store, time.Hour)

	pol, err := policy.Parse([]byte(`{"groups": {
		"super_admin": ["root", "human-sub"],
		"admin": ["listed-admin"],
		"agent-build": ["local-worker-*"]
	}}`))
	require.NoError(t, err)

	rest := NewRESTHandler(store, hub, nil)
	polRel := policy.NewDynamicReloader(pol, []byte(`{}`))
	rest.SetPolicy(polRel)
	rest.SetSessions(sessions)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/auth/session", rest.handleGetSession)
	mux.HandleFunc("POST /api/v1/api-keys", rest.handleCreateAPIKey)
	mux.HandleFunc("GET /api/v1/api-keys", rest.handleListAPIKeys)
	mux.HandleFunc("DELETE /api/v1/api-keys/{id}", rest.handleRevokeAPIKey)
	handler := auth.NewMiddleware(auth.MiddlewareOptions{Sessions: sessions})(mux)

	f := keyFixture{store: store, rest: rest, policy: polRel, sessions: sessions}
	f.do = func(token, method, path, body string) (int, []byte) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}

	mint := func(username, typ, role string, groups ...string) string {
		ident, err := store.UpsertIdentity("auth-"+username, username, username, typ, role)
		require.NoError(t, err)
		require.NoError(t, store.SetUserRole(username, role))
		raw, _, err := sessions.CreateKey(ident.ID, "api_key", groups)
		require.NoError(t, err)
		return raw
	}
	f.root = mint("root", "user", domain.RoleSuperAdmin, "super_admin")
	f.flow = mint("flow", "service", domain.RoleAdmin, "admin")
	return f
}

func (f keyFixture) create(t *testing.T, token, principal string, scopes ...string) (int, *sharkfinv1.SharkfinApiKey) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"name": principal, "principal": principal, "scopes": scopes})
	require.NoError(t, err)
	code, raw := f.do(token, http.MethodPost, "/api/v1/api-keys", string(body))
	var resp *sharkfinv1.SharkfinApiKey
	if code == http.StatusCreated {
		require.NoError(t, json.Unmarshal(raw, &resp))
	}
	return code, resp
}

func (f keyFixture) list(t *testing.T, principal string) []*sharkfinv1.SharkfinApiKey {
	t.Helper()
	code, raw := f.do(f.flow, http.MethodGet, "/api/v1/api-keys?principal="+principal, "")
	require.Equal(t, http.StatusOK, code, string(raw))
	require.True(t, strings.HasPrefix(strings.TrimSpace(string(raw)), "["), "bare array: %s", raw)
	require.NotContains(t, string(raw), `"key":`)
	var keys []*sharkfinv1.SharkfinApiKey
	require.NoError(t, json.Unmarshal(raw, &keys))
	return keys
}

func TestAPIKeyLifecycle(t *testing.T) {
	f := newKeyFixture(t)
	const worker = "local-worker-wi-1"

	require.Empty(t, f.list(t, worker))
	code, created := f.create(t, f.flow, worker, "agent-build")
	require.Equal(t, http.StatusCreated, code)
	require.Regexp(t, `^sfk_[0-9a-f]{64}$`, created.Key)
	require.Equal(t, created.Key[:12], created.KeyPrefix)
	require.Equal(t, worker, created.Principal)
	require.Equal(t, []string{"agent-build"}, created.Scopes)
	require.Empty(t, created.ExpiresAt, "no expiry unless requested")

	ident, err := f.store.GetIdentityByUsername(worker)
	require.NoError(t, err)
	require.Equal(t, "agent", ident.Type)
	require.Equal(t, domain.RoleAgent, ident.Role)

	keys := f.list(t, worker)
	require.Len(t, keys, 1)
	require.Empty(t, keys[0].LastUsedAt)

	code, _ = f.do(created.Key, http.MethodGet, "/api/v1/auth/session", "")
	require.Equal(t, http.StatusOK, code)
	require.NotEmpty(t, f.list(t, worker)[0].LastUsedAt)

	// A worker key cannot manage keys.
	code, _ = f.do(created.Key, http.MethodGet, "/api/v1/api-keys", "")
	require.Equal(t, http.StatusForbidden, code)

	for range 2 {
		code, raw := f.do(f.flow, http.MethodDelete, "/api/v1/api-keys/"+created.Id, "")
		require.Equal(t, http.StatusNoContent, code, string(raw))
	}
	code, _ = f.do(created.Key, http.MethodGet, "/api/v1/auth/session", "")
	require.Equal(t, http.StatusUnauthorized, code)
	require.NotEmpty(t, f.list(t, worker)[0].RevokedAt)

	code, _ = f.do(f.flow, http.MethodDelete, "/api/v1/api-keys/unknown", "")
	require.Equal(t, http.StatusNotFound, code)
}

func TestAPIKeyValidation(t *testing.T) {
	f := newKeyFixture(t)
	past := time.Now().Add(-time.Hour).Format(time.RFC3339)
	for name, body := range map[string]string{
		"missing scopes": `{"name":"a","principal":"a"}`,
		"empty scopes":   `{"name":"a","principal":"a","scopes":[]}`,
		"blank scope":    `{"name":"a","principal":"a","scopes":[" "]}`,
		"missing name":   `{"principal":"a","scopes":["agent-build"]}`,
		"bad principal":  `{"name":"a","principal":"a b","scopes":["agent-build"]}`,
		"past expiry":    `{"name":"a","principal":"a","scopes":["agent-build"],"expires_at":"` + past + `"}`,
	} {
		code, raw := f.do(f.flow, http.MethodPost, "/api/v1/api-keys", body)
		require.Equal(t, http.StatusBadRequest, code, "%s: %s", name, raw)
	}

	future := time.Now().Add(time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)
	code, raw := f.do(f.flow, http.MethodPost, "/api/v1/api-keys",
		`{"name":"a","principal":"a","scopes":["agent-build"],"expires_at":"`+future+`"}`)
	require.Equal(t, http.StatusCreated, code, string(raw))
	require.Contains(t, string(raw), future)
}

func TestAPIKeyEscalationGuards(t *testing.T) {
	f := newKeyFixture(t)
	const doc = `{"groups": {"super_admin": ["root", "human-sub", "key:by-subject"], "admin": ["listed-admin", "flow"], "ops": ["olga"]},
		"sharkfin": [{"id": "x", "principals": ["group:ops", "zoe"], "capabilities": ["sharkfin:policy:admin"]}]}`
	pol, err := policy.Parse([]byte(doc))
	require.NoError(t, err)
	f.policy.SetPolicy(pol, []byte(doc))
	f.rest.SetBootstrapSuperAdmins(auth.ParseBootstrapSuperAdmins("booted"))
	_, err = f.store.UpsertIdentity("auth-stored", "stored", "stored", "user", domain.RoleSuperAdmin)
	require.NoError(t, err)
	require.NoError(t, f.store.SetUserRole("stored", domain.RoleSuperAdmin))

	// Scopes that make a super admin, directly or through a rule.
	for _, scopes := range [][]string{{"super_admin"}, {"agent-build", "super_admin"}, {"ops"}} {
		code, _ := f.create(t, f.flow, "w", scopes...)
		require.Equal(t, http.StatusForbidden, code, scopes)
	}
	// Super admins by stored role, by the policy or by the bootstrap list, most
	// of them without an identity yet.
	for _, principal := range []string{"root", "stored", "human-sub", "by-subject", "olga", "zoe", "booted"} {
		code, _ := f.create(t, f.flow, principal, "agent-build")
		require.Equal(t, http.StatusForbidden, code, principal)
	}
	for _, name := range []string{"w", "human-sub", "zoe"} {
		_, err = f.store.GetIdentityByUsername(name)
		require.Error(t, err, "a refused request must not create the identity %s", name)
	}

	// Anyone else, with any other scope.
	for principal, scope := range map[string]string{"w": "admin", "listed-admin": "agent-operations", "flow": "anything"} {
		code, key := f.create(t, f.flow, principal, scope)
		require.Equal(t, http.StatusCreated, code, principal)
		code, _ = f.do(f.flow, http.MethodDelete, "/api/v1/api-keys/"+key.Id, "")
		require.Equal(t, http.StatusNoContent, code, principal)
	}

	// Keys of a super admin, or that make one, are for super admins to revoke.
	for principal, scope := range map[string]string{"root": "agent-build", "w": "super_admin", "listed-admin": "ops"} {
		code, key := f.create(t, f.root, principal, scope)
		require.Equal(t, http.StatusCreated, code)
		code, _ = f.do(f.flow, http.MethodDelete, "/api/v1/api-keys/"+key.Id, "")
		require.Equal(t, http.StatusForbidden, code, principal)
		code, _ = f.do(f.root, http.MethodDelete, "/api/v1/api-keys/"+key.Id, "")
		require.Equal(t, http.StatusNoContent, code)
	}
}

// A rule for sharkfin:key:admin gives no more than an admin has.
func TestAPIKeyAdminCapabilityMakesNoSuperAdmin(t *testing.T) {
	f := newKeyFixture(t)
	const doc = `{"groups": {"super_admin": ["root"], "human": ["minter"]}, "sharkfin": [{"id": "x", "principals": ["minter"], "capabilities": ["sharkfin:key:admin"]}]}`
	pol, err := policy.Parse([]byte(doc))
	require.NoError(t, err)
	f.policy.SetPolicy(pol, []byte(doc))
	f.policy.SetUnified(true)
	ident, err := f.store.UpsertIdentity("auth-minter", "minter", "minter", "user", domain.RoleUser)
	require.NoError(t, err)
	raw, _, err := f.sessions.CreateKey(ident.ID, "api_key", nil)
	require.NoError(t, err)

	code, _ := f.create(t, raw, "w", "agent-build")
	require.Equal(t, http.StatusCreated, code)
	code, _ = f.create(t, raw, "w", "super_admin")
	require.Equal(t, http.StatusForbidden, code)
	code, _ = f.create(t, raw, "root", "agent-build")
	require.Equal(t, http.StatusForbidden, code)
}

func TestAPIKeyExistingIdentityUnchanged(t *testing.T) {
	f := newKeyFixture(t)
	before, err := f.store.UpsertIdentity("oidc-sub", "carol", "Carol C", "user", domain.RoleUser)
	require.NoError(t, err)
	for _, token := range []string{f.flow, f.root} {
		code, _ := f.create(t, token, "carol", "agent-build")
		require.Equal(t, http.StatusCreated, code)
	}
	after, err := f.store.GetIdentityByUsername("carol")
	require.NoError(t, err)
	require.Equal(t, before, after)

	_, err = f.store.SetIdentityDeactivated("carol", true)
	require.NoError(t, err)
	for _, token := range []string{f.flow, f.root} {
		code, _ := f.create(t, token, "carol", "agent-build")
		require.Equal(t, http.StatusForbidden, code)
	}
}

// Flow makes a further key for a worker that it retries.
func TestAPIKeyWorkerRetry(t *testing.T) {
	f := newKeyFixture(t)
	const worker = "local-worker-wi-1"
	for range 2 {
		code, key := f.create(t, f.flow, worker, "agent-build")
		require.Equal(t, http.StatusCreated, code)
		code, _ = f.do(key.Key, http.MethodGet, "/api/v1/auth/session", "")
		require.Equal(t, http.StatusOK, code)
		code, _ = f.do(f.flow, http.MethodDelete, "/api/v1/api-keys/"+key.Id, "")
		require.Equal(t, http.StatusNoContent, code)
	}
	require.Len(t, f.list(t, worker), 2)
}

func TestSettingsReserveLocalOIDC(t *testing.T) {
	for _, key := range []string{domain.SettingLocalOIDCIssuer, domain.SettingLocalOIDCJWKSURL, domain.SettingLocalOIDCAudience} {
		_, err := validateAndNormalizeSetting(key, "http://attacker.invalid")
		require.Error(t, err, key)
	}
}
