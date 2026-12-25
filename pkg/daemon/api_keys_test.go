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
	rest.SetPolicy(policy.NewDynamicReloader(pol, []byte(`{}`)))
	rest.SetSessions(sessions)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/auth/session", rest.handleGetSession)
	mux.HandleFunc("POST /api/v1/api-keys", rest.handleCreateAPIKey)
	mux.HandleFunc("GET /api/v1/api-keys", rest.handleListAPIKeys)
	mux.HandleFunc("DELETE /api/v1/api-keys/{id}", rest.handleRevokeAPIKey)
	handler := auth.NewMiddleware(auth.MiddlewareOptions{Sessions: sessions})(mux)

	f := keyFixture{store: store, sessions: sessions}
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
	_, err := f.store.UpsertIdentity("auth-boss", "boss", "boss", "user", domain.RoleAdmin)
	require.NoError(t, err)
	require.NoError(t, f.store.SetUserRole("boss", domain.RoleAdmin))

	for _, scope := range []string{"super_admin", "admin", "agent-operations", "anything"} {
		code, _ := f.create(t, f.flow, "w", scope)
		require.Equal(t, http.StatusForbidden, code, scope)
	}

	// Privileged by stored role, or only by policy membership with no identity row.
	for _, principal := range []string{"root", "boss", "human-sub", "listed-admin"} {
		code, _ := f.create(t, f.flow, principal, "agent-build")
		require.Equal(t, http.StatusForbidden, code, principal)
	}
	_, err = f.store.GetIdentityByUsername("human-sub")
	require.Error(t, err, "a refused request must not create the identity")

	// An admin may mint for itself, and super_admin may mint anything.
	code, _ := f.create(t, f.flow, "flow", "agent-build")
	require.Equal(t, http.StatusCreated, code)
	code, rootMinted := f.create(t, f.root, "boss", "admin")
	require.Equal(t, http.StatusCreated, code)
	code, _ = f.do(f.flow, http.MethodDelete, "/api/v1/api-keys/"+rootMinted.Id, "")
	require.Equal(t, http.StatusForbidden, code)
	code, _ = f.do(f.root, http.MethodDelete, "/api/v1/api-keys/"+rootMinted.Id, "")
	require.Equal(t, http.StatusNoContent, code)
}

func TestAPIKeyExistingIdentityUnchanged(t *testing.T) {
	f := newKeyFixture(t)
	before, err := f.store.UpsertIdentity("oidc-sub", "carol", "Carol C", "user", domain.RoleUser)
	require.NoError(t, err)

	// A key signs in as its principal, so a delegated admin gets none for carol.
	code, _ := f.create(t, f.flow, "carol", "agent-build")
	require.Equal(t, http.StatusForbidden, code)
	require.Empty(t, f.list(t, "carol"))
	code, _ = f.create(t, f.root, "carol", "agent-build")
	require.Equal(t, http.StatusCreated, code)
	after, err := f.store.GetIdentityByUsername("carol")
	require.NoError(t, err)
	require.Equal(t, before, after)

	_, err = f.store.SetIdentityDeactivated("carol", true)
	require.NoError(t, err)
	code, _ = f.create(t, f.root, "carol", "agent-build")
	require.Equal(t, http.StatusForbidden, code)
}

func TestAPIKeyDelegatedOnlyFirstKey(t *testing.T) {
	f := newKeyFixture(t)
	code, first := f.create(t, f.flow, "worker", "agent-build")
	require.Equal(t, http.StatusCreated, code)
	code, _ = f.create(t, f.flow, "worker", "agent-build")
	require.Equal(t, http.StatusForbidden, code, "a second key for the same identity")

	// Revoking the key does not make the identity new again.
	code, _ = f.do(f.flow, http.MethodDelete, "/api/v1/api-keys/"+first.Id, "")
	require.Equal(t, http.StatusNoContent, code)
	code, _ = f.create(t, f.flow, "worker", "agent-build")
	require.Equal(t, http.StatusForbidden, code)
	require.Len(t, f.list(t, "worker"), 1)

	code, _ = f.create(t, f.root, "worker", "agent-build")
	require.Equal(t, http.StatusCreated, code)
	for range 2 {
		code, _ = f.create(t, f.flow, "flow", "agent-build")
		require.Equal(t, http.StatusCreated, code, "own keys")
	}

	// Of concurrent requests for one new name, one wins.
	codes := make(chan int, 8)
	for range cap(codes) {
		go func() {
			code, _ := f.do(f.flow, http.MethodPost, "/api/v1/api-keys", `{"name":"r","principal":"raced","scopes":["agent-build"]}`)
			codes <- code
		}()
	}
	created := 0
	for range cap(codes) {
		if code := <-codes; code == http.StatusCreated {
			created++
		} else {
			require.Equal(t, http.StatusForbidden, code)
		}
	}
	require.Equal(t, 1, created)
}

func TestSettingsReserveLocalOIDC(t *testing.T) {
	for _, key := range []string{domain.SettingLocalOIDCIssuer, domain.SettingLocalOIDCJWKSURL, domain.SettingLocalOIDCAudience} {
		_, err := validateAndNormalizeSetting(key, "http://attacker.invalid")
		require.Error(t, err, key)
	}
}
