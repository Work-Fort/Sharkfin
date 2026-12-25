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

// A policy may name a principal before it exists. Its first key then carries
// that right, so a delegated admin can't make it.
func TestAPIKeyFirstKeyOfProtectedPrincipal(t *testing.T) {
	rule := func(principal, capability string) string {
		return `{"sharkfin": [{"id": "x", "principals": ["` + principal + `"], "capabilities": ["` + capability + `"]}]}`
	}
	for name, doc := range map[string]string{
		"key admin":              rule("infra-bot", "sharkfin:key:admin"),
		"key admin by subject":   rule("key:infra-bot", "sharkfin:key:admin"),
		"settings admin":         rule("infra-bot", "sharkfin:settings:admin"),
		"hold agents":            rule("infra-bot", "sharkfin:agent_control:hold"),
		"share":                  `{"channels": [{"channel": "ops", "share": ["infra-bot"]}]}`,
		"manage":                 `{"channels": [{"channel": "ops", "manage": ["infra-bot"]}]}`,
		"wake subscriber":        `{"wake": {"subscribers": ["infra-bot"]}}`,
		"wake caller":            `{"wake": {"callers": ["infra-bot"]}}`,
		"prompt resolver":        `{"prompts": {"resolvers": ["infra-bot"]}}`,
		"group":                  `{"groups": {"g": ["infra-bot"]}, "sharkfin": [{"id": "x", "principals": ["group:g"], "capabilities": ["sharkfin:key:admin"]}]}`,
		"prefix share":           `{"channels": [{"channel": "ops", "share": ["infra-*"]}]}`,
		"prefix manage":          `{"channels": [{"channel": "ops", "manage": ["infra-*"]}]}`,
		"prefix wake":            `{"wake": {"callers": ["infra-*"]}}`,
		"prefix prompt resolver": `{"prompts": {"resolvers": ["infra-*"]}}`,
		"prefix in group":        `{"groups": {"g": ["infra-*"]}, "wake": {"subscribers": ["group:g"]}}`,
		"scope key admin":        rule("group:agent-build", "sharkfin:key:admin"),
		"scope share":            `{"channels": [{"channel": "ops", "share": ["group:agent-build"]}]}`,
		"scope wake":             `{"wake": {"callers": ["group:agent-build"]}}`,
		"scope wake subscriber":  `{"wake": {"subscribers": ["group:agent-build"]}}`,
		"scope prompt resolver":  `{"prompts": {"resolvers": ["group:agent-build"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newKeyFixture(t)
			pol, err := policy.Parse([]byte(doc))
			require.NoError(t, err)
			f.policy.SetPolicy(pol, []byte(doc))

			code, _ := f.create(t, f.flow, "infra-bot", "agent-build")
			require.Equal(t, http.StatusForbidden, code)
			_, err = f.store.GetIdentityByUsername("infra-bot")
			require.Error(t, err, "a refused request must not create the identity")

			if !strings.HasPrefix(name, "scope ") {
				code, _ = f.create(t, f.flow, "worker", "agent-build")
				require.Equal(t, http.StatusCreated, code, "an ordinary principal")
			}
			code, _ = f.create(t, f.root, "infra-bot", "agent-build")
			require.Equal(t, http.StatusCreated, code, "a super admin")
		})
	}
}

// A policy may give every agent-build key manage on channels. That must not
// stop new agents from getting their first key, but a name that is listed in
// the group already holds the right.
func TestAPIKeyFirstKeyWithScopeManage(t *testing.T) {
	const doc = `{"groups": {"agent-build": ["listed", "infra-*"]}, "channels": [{"channel": "ops", "manage": ["group:agent-build"]}]}`
	f := newKeyFixture(t)
	pol, err := policy.Parse([]byte(doc))
	require.NoError(t, err)
	f.policy.SetPolicy(pol, []byte(doc))

	code, _ := f.create(t, f.flow, "newcomer", "agent-build")
	require.Equal(t, http.StatusCreated, code, "a name the policy doesn't list")
	for _, name := range []string{"listed", "infra-bot"} {
		code, _ = f.create(t, f.flow, name, "agent-build")
		require.Equal(t, http.StatusForbidden, code, name)
		_, err = f.store.GetIdentityByUsername(name)
		require.Error(t, err, "a refused request must not create the identity")
	}
}

func TestAPIKeyLocalWorkerRetry(t *testing.T) {
	const worker = "local-worker-wi-1"
	// retry has the worker's first key made and revoked, as Flow does.
	retry := func(t *testing.T, localMode bool) keyFixture {
		t.Helper()
		f := newKeyFixture(t)
		f.rest.SetLocalMode(localMode)
		code, first := f.create(t, f.flow, worker, "agent-build")
		require.Equal(t, http.StatusCreated, code)
		code, _ = f.do(f.flow, http.MethodDelete, "/api/v1/api-keys/"+first.Id, "")
		require.Equal(t, http.StatusNoContent, code)
		return f
	}
	refused := func(t *testing.T, f keyFixture, principal string, scopes ...string) {
		t.Helper()
		before := len(f.list(t, principal))
		code, _ := f.create(t, f.flow, principal, scopes...)
		require.Equal(t, http.StatusForbidden, code)
		require.Len(t, f.list(t, principal), before)
	}

	t.Run("local mode", func(t *testing.T) {
		f := retry(t, true)
		code, second := f.create(t, f.flow, worker, "agent-build")
		require.Equal(t, http.StatusCreated, code)
		require.Equal(t, worker, second.Principal)
		code, _ = f.do(second.Key, http.MethodGet, "/api/v1/auth/session", "")
		require.Equal(t, http.StatusOK, code)
	})
	t.Run("outside local mode", func(t *testing.T) {
		refused(t, retry(t, false), worker, "agent-build")
	})
	t.Run("scopes", func(t *testing.T) {
		f := retry(t, true)
		for _, scopes := range [][]string{nil, {}, {" "}, {"admin"}, {"super_admin"}, {"agent-build", "admin"}, {"other"}} {
			refused(t, f, worker, scopes...)
		}
	})
	t.Run("other names", func(t *testing.T) {
		f := retry(t, true)
		for _, name := range []string{"local-worker-", "local-worker", "worker", "my-local-worker-1"} {
			code, _ := f.create(t, f.flow, name, "agent-build")
			require.Equal(t, http.StatusCreated, code, name)
			refused(t, f, name, "agent-build")
		}
	})
	t.Run("deactivated", func(t *testing.T) {
		f := retry(t, true)
		_, err := f.store.SetIdentityDeactivated(worker, true)
		require.NoError(t, err)
		refused(t, f, worker, "agent-build")
	})
	t.Run("protected role", func(t *testing.T) {
		f := retry(t, true)
		require.NoError(t, f.store.CreateRole("keeper"))
		require.NoError(t, f.store.GrantPermission("keeper", "manage_roles"))
		for _, role := range []string{domain.RoleAdmin, domain.RoleSuperAdmin, "keeper"} {
			require.NoError(t, f.store.SetUserRole(worker, role))
			refused(t, f, worker, "agent-build")
		}
	})
	for name, doc := range map[string]string{
		"admin group":       `{"groups": {"admin": ["local-worker-*"]}}`,
		"super_admin group": `{"groups": {"super_admin": ["key:local-worker-wi-1"]}}`,
		"manage":            `{"groups": {"g": ["local-worker-*"]}, "channels": [{"channel": "ops-*", "manage": ["group:g"]}]}`,
		"share":             `{"groups": {"g": ["local-worker-*"]}, "channels": [{"channel": "ops", "share": ["group:g"]}]}`,
		"manage by scope":   `{"channels": [{"channel": "*", "manage": ["group:agent-build"]}]}`,
		"wake subscriber":   `{"groups": {"g": ["local-worker-*"]}, "wake": {"subscribers": ["group:g"]}}`,
		"wake caller":       `{"wake": {"callers": ["local-worker-wi-1"]}}`,
		"prompt resolver":   `{"prompts": {"resolvers": ["local-worker-*"]}}`,
	} {
		t.Run("policy "+name, func(t *testing.T) {
			f := retry(t, true)
			pol, err := policy.Parse([]byte(doc))
			require.NoError(t, err)
			f.policy.SetPolicy(pol, []byte(doc))
			refused(t, f, worker, "agent-build")
		})
	}
}

func TestSettingsReserveLocalOIDC(t *testing.T) {
	for _, key := range []string{domain.SettingLocalOIDCIssuer, domain.SettingLocalOIDCJWKSURL, domain.SettingLocalOIDCAudience} {
		_, err := validateAndNormalizeSetting(key, "http://attacker.invalid")
		require.Error(t, err, key)
	}
}
