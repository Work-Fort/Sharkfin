// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestAdminPolicyFileModeAndImportCutover(t *testing.T) {
	store, hub, _ := notifTestSetup(t)

	dir := t.TempDir()
	polPath := filepath.Join(dir, "policy.hujson")
	rawPol := `{
		"groups": {"super_admin": ["owner"], "admin": ["infra"], "human": ["bob"]},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["group:human"]}
		]
	}`
	require.NoError(t, os.WriteFile(polPath, []byte(rawPol), 0600))

	rel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer rel.Close()

	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(rel)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/policy", rest.handleAdminGetPolicy)
	mux.HandleFunc("PUT /api/v1/admin/policy", rest.handleAdminSetPolicy)
	mux.HandleFunc("POST /api/v1/admin/policy/import", rest.handleAdminImportPolicy)
	mux.HandleFunc("GET /api/v1/admin/policy/revisions", rest.handleAdminListPolicyRevisions)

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

	infraAuth := auth.Identity{ID: "uuid-infra", Username: "infra", Type: "user"}

	// File mode returns source="file" and blocks live PUT with 409 Conflict.
	getRec := doReq(http.MethodGet, "/api/v1/admin/policy", "", infraAuth)
	require.Equal(t, http.StatusOK, getRec.Code)
	var getBody struct {
		Source    string `json:"source"`
		PolicyRaw string `json:"policy_raw"`
	}
	require.NoError(t, json.Unmarshal(getRec.Body.Bytes(), &getBody))
	require.Equal(t, "file", getBody.Source)
	require.Contains(t, getBody.PolicyRaw, `"human": ["bob"]`)

	putRec := doReq(http.MethodPut, "/api/v1/admin/policy", `{"policy":"{}"}`, infraAuth)
	require.Equal(t, http.StatusConflict, putRec.Code)

	// Explicit import snapshots file into policy_revisions while file stays authoritative (active_in_memory=false).
	impRec := doReq(http.MethodPost, "/api/v1/admin/policy/import", "", infraAuth)
	require.Equal(t, http.StatusCreated, impRec.Code)
	var impBody struct {
		Source         string `json:"source"`
		ActiveInMemory bool   `json:"active_in_memory"`
		Version        int64  `json:"version"`
	}
	require.NoError(t, json.Unmarshal(impRec.Body.Bytes(), &impBody))
	require.Equal(t, "file", impBody.Source)
	require.False(t, impBody.ActiveInMemory)
	require.Equal(t, int64(1), impBody.Version)

	revsRec := doReq(http.MethodGet, "/api/v1/admin/policy/revisions", "", infraAuth)
	require.Equal(t, http.StatusOK, revsRec.Code)
	require.Contains(t, revsRec.Body.String(), "imported from --policy-file")
}

func TestAdminPolicyDBModeValidationAndSuperAdminGuard(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	ownerSub := "22222222-3333-4444-5555-666666666666"
	boot := auth.ParseBootstrapSuperAdmins(ownerSub)

	// Pre-seed revision 1 in DB before NewServerWithConfig boots in DB mode (PolicyFile == "").
	v1Raw := `{
		"groups": {"super_admin": ["owner"], "admin": ["infra"], "human": ["bob"]},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["group:human"]}
		]
	}`
	_, err := store.SavePolicyRevision(v1Raw, "cli-admin", "initial seed")
	require.NoError(t, err)

	srv, err := NewServerWithConfig(t.Context(), ServerConfig{
		Addr:                 "127.0.0.1:0",
		Store:                store,
		PongTimeout:          20 * time.Second,
		Version:              "test",
		OIDC:                 &auth.OIDCConfig{Issuer: "https://issuer.example.com", ClientID: "test", CacheFile: filepath.Join(t.TempDir(), "oidc-cache.json")},
		BootstrapSuperAdmins: boot,
	})
	require.NoError(t, err)
	defer func() {
		if srv.PolicyReloader() != nil {
			srv.PolicyReloader().Close()
		}
	}()
	// Note: NewServerWithConfig loads the DB revision into srv.PolicyReloader() immediately.
	polRel := srv.PolicyReloader()
	require.NotNil(t, polRel)
	require.Equal(t, "db", polRel.Source())
	require.False(t, polRel.Current().CanChannel(policy.Person{Username: "bob"}, "secret", "read"))

	hub := NewHub(nil)
	hub.SetPolicy(polRel)
	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(polRel)
	rest.SetBootstrapSuperAdmins(boot)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/policy", rest.handleAdminGetPolicy)
	mux.HandleFunc("POST /api/v1/admin/policy/validate", rest.handleAdminValidatePolicy)
	mux.HandleFunc("PUT /api/v1/admin/policy", rest.handleAdminSetPolicy)
	mux.HandleFunc("POST /api/v1/admin/policy/import", rest.handleAdminImportPolicy)
	mux.HandleFunc("GET /api/v1/admin/policy/revisions", rest.handleAdminListPolicyRevisions)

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

	ownerAuth := auth.Identity{ID: ownerSub, Username: "owner", Type: "user"}
	infraAuth := auth.Identity{ID: "uuid-infra", Username: "infra", Type: "user"}

	// Validate passing & failing test assertions without persisting.
	valBody, _ := json.Marshal(map[string]any{
		"policy": `{"groups":{"human":["bob"]},"channels":[{"channel":"secret","read":["group:human"]}]}`,
		"tests":  []map[string]any{{"name": "bob reads secret", "username": "bob", "channel": "secret", "action": "read", "expect": "allow"}},
	})
	valRec := doReq(http.MethodPost, "/api/v1/admin/policy/validate", string(valBody), infraAuth)
	require.Equal(t, http.StatusOK, valRec.Code)
	require.Contains(t, valRec.Body.String(), `"tests_passed":true`)

	failValBody, _ := json.Marshal(map[string]any{
		"policy": `{"groups":{"human":["bob"]},"channels":[]}`,
		"tests":  []map[string]any{{"name": "bob denied secret", "username": "bob", "channel": "secret", "action": "read", "expect": "allow"}},
	})
	require.Equal(t, http.StatusBadRequest, doReq(http.MethodPost, "/api/v1/admin/policy/validate", string(failValBody), infraAuth).Code)

	// Revision in DB is still v1 after validate calls.
	latest, err := store.GetLatestPolicyRevision()
	require.NoError(t, err)
	require.Equal(t, int64(1), latest.Version)

	// Invalid HuJSON on PUT returns 400 and leaves active policy unchanged.
	require.Equal(t, http.StatusBadRequest, doReq(http.MethodPut, "/api/v1/admin/policy", `{"policy":"{"}`, infraAuth).Code)
	require.Equal(t, "db", polRel.Source())

	// Admin CANNOT modify groups.super_admin via PUT or POST /import -> 403.
	hijackRaw, _ := json.Marshal(map[string]string{
		"policy": `{"groups":{"super_admin":["owner","infra"],"admin":["infra"],"human":["bob"]},"channels":[]}`,
		"note":   "escalate",
	})
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/admin/policy", string(hijackRaw), infraAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPost, "/api/v1/admin/policy/import", string(hijackRaw), infraAuth).Code)

	// A delegated admin may only make routine changes: not drop a public channel's rule or
	// name a channel that doesn't exist. A super admin may.
	v2Raw, _ := json.Marshal(map[string]string{
		"policy": `{"groups":{"super_admin":["owner"],"admin":["infra"],"human":["bob"]},"channels":[{"channel":"*","read":["group:admin"],"write":["group:admin"],"manage":["group:admin"]},{"channel":"secret","read":["group:human"]}]}`,
		"note":   "grant bob secret read",
	})
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/admin/policy", string(v2Raw), infraAuth).Code)
	putOK := doReq(http.MethodPut, "/api/v1/admin/policy", string(v2Raw), ownerAuth)
	require.Equal(t, http.StatusOK, putOK.Code)
	require.Contains(t, putOK.Body.String(), `"version":2`)
	// Live active policy swaps atomically without restart.
	require.True(t, polRel.Current().CanChannel(policy.Person{Username: "bob"}, "secret", "read"))

	// super_admin CAN modify groups.super_admin.
	v3Raw, _ := json.Marshal(map[string]string{
		"policy": `{"groups":{"super_admin":["owner","coowner"],"admin":["infra"],"human":["bob"]},"channels":[{"channel":"*","read":["group:admin"]}]}`,
		"note":   "add coowner",
	})
	putSuper := doReq(http.MethodPut, "/api/v1/admin/policy", string(v3Raw), ownerAuth)
	require.Equal(t, http.StatusOK, putSuper.Code)
	require.Contains(t, putSuper.Body.String(), `"version":3`)
	require.Equal(t, domain.RoleSuperAdmin, polRel.Current().ResolvedRole(policy.Person{Username: "coowner"}, "user"))
}

// A delegated admin (manage_roles) may edit the policy, but not the members of
// the groups that confer an administrative role. Only a super_admin may.
func TestAdminPolicyLockedGroupsNeedSuperAdmin(t *testing.T) {
	const base = `{"groups":{"super_admin":["owner","coowner"],"admin":["infra","ops"],"human":["bob"]},"channels":[]}`
	routes := []struct {
		method, path string
		okCode       int
	}{
		{http.MethodPut, "/api/v1/admin/policy", http.StatusOK},
		{http.MethodPost, "/api/v1/admin/policy/import", http.StatusCreated},
	}
	tests := []struct {
		name, groups string
		locked       string // group named in the refusal, "" when an admin may save
	}{
		{"add to admin", `{"super_admin":["owner","coowner"],"admin":["infra","ops","bob"],"human":["bob"]}`, "admin"},
		{"add wildcard to admin", `{"super_admin":["owner","coowner"],"admin":["infra","ops","b*"],"human":["bob"]}`, "admin"},
		{"remove from admin", `{"super_admin":["owner","coowner"],"admin":["infra"],"human":["bob"]}`, "admin"},
		{"swap admin member", `{"super_admin":["owner","coowner"],"admin":["infra","bob"],"human":["bob"]}`, "admin"},
		{"drop admin group", `{"super_admin":["owner","coowner"],"human":["bob"]}`, "admin"},
		{"add to super_admin", `{"super_admin":["owner","coowner","infra"],"admin":["infra","ops"],"human":["bob"]}`, "super_admin"},
		{"remove from super_admin", `{"super_admin":["owner"],"admin":["infra","ops"],"human":["bob"]}`, "super_admin"},
		{"drop super_admin group", `{"admin":["infra","ops"],"human":["bob"]}`, "super_admin"},
		{"reorder and repeat locked members", `{"super_admin":["coowner","owner"],"admin":["ops","infra","ops"],"human":["bob"]}`, ""},
		{"edit other group", `{"super_admin":["owner","coowner"],"admin":["infra","ops"],"human":["bob","carol"]}`, ""},
	}

	for _, route := range routes {
		for _, tc := range tests {
			t.Run(route.method+" "+tc.name, func(t *testing.T) {
				store, hub, _ := notifTestSetup(t)
				_, err := store.UpsertIdentity("uuid-owner", "owner", "Owner", "user", domain.RoleSuperAdmin)
				require.NoError(t, err)
				_, err = store.UpsertIdentity("uuid-infra", "infra", "Infra", "user", domain.RoleAdmin)
				require.NoError(t, err)
				_, err = store.SavePolicyRevision(base, "owner", "base")
				require.NoError(t, err)
				basePol, err := policy.Parse([]byte(base))
				require.NoError(t, err)
				rel := policy.NewDynamicReloader(basePol, []byte(base))
				rest := NewRESTHandler(store, hub, nil)
				rest.SetPolicy(rel)

				mux := http.NewServeMux()
				mux.HandleFunc("PUT /api/v1/admin/policy", rest.handleAdminSetPolicy)
				mux.HandleFunc("POST /api/v1/admin/policy/import", rest.handleAdminImportPolicy)
				body, err := json.Marshal(map[string]string{"policy": `{"groups":` + tc.groups + `,"channels":[]}`})
				require.NoError(t, err)
				save := func(sub, username string) *httptest.ResponseRecorder {
					req := httptest.NewRequest(route.method, route.path, bytes.NewReader(body))
					req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: sub, Username: username, Type: "user"}))
					rec := httptest.NewRecorder()
					mux.ServeHTTP(rec, req)
					return rec
				}

				rec := save("uuid-infra", "infra")
				if tc.locked == "" {
					require.Equal(t, route.okCode, rec.Code, rec.Body.String())
				} else {
					require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
					require.Equal(t, "forbidden: only super_admin can modify groups."+tc.locked, strings.TrimSpace(rec.Body.String()))
					latest, err := store.GetLatestPolicyRevision()
					require.NoError(t, err)
					require.Equal(t, base, latest.PolicyJSON, "a refused save must not store a revision")
					require.Equal(t, base, string(rel.Raw()), "a refused save must not change the live policy")
				}

				rec = save("uuid-owner", "owner")
				require.Equal(t, route.okCode, rec.Code, rec.Body.String())
			})
		}
	}
}
