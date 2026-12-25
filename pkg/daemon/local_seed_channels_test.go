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

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/localseed"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// TestLocalSeedGeneralAndChannelCreate boots from a local-mode seed: every
// seeded identity is a member of #general before its first request, the
// seeded human signs in by OIDC subject and keeps that membership,
// the admin onboarding agent may create project channels and a local worker
// may not.
func TestLocalSeedGeneralAndChannelCreate(t *testing.T) {
	dir := t.TempDir()
	store, err := sqlitetest.OpenAt(filepath.Join(dir, "s.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	seedPath := filepath.Join(dir, "seed.json")
	require.NoError(t, os.WriteFile(seedPath, []byte(`{
		"schema": "workfort.local-seed/v1", "service": "sharkfin",
		"oidc": {"issuer": "http://127.0.0.1:1", "jwks_url": "http://127.0.0.1:1/jwks", "audience": "workfort-local"},
		"human": {"sub": "human-sub", "username": "localuser", "role": "super_admin"},
		"identities": [
			{"username": "onboarding", "type": "agent", "role": "admin", "keys": ["sfk_`+strings.Repeat("ab", 32)+`"]},
			{"username": "builder", "type": "agent", "role": "local-worker", "keys": ["sfk_`+strings.Repeat("cd", 32)+`"]}
		],
		"worker_policy": {"principal_prefix": "local-worker-", "role": "local-worker"}
	}`), 0o400))
	require.NoError(t, localseed.Apply(store, seedPath))

	rev, err := store.GetLatestPolicyRevision()
	require.NoError(t, err)
	polPath := filepath.Join(dir, "policy.json")
	require.NoError(t, os.WriteFile(polPath, []byte(rev.PolicyJSON), 0o600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	t.Cleanup(func() { polRel.Close() })

	// Before anyone connects, every seeded identity is already in #general
	// (so seeded agents are mentionable there without a first request).
	general, err := store.GetChannelByName("general")
	require.NoError(t, err)
	members, err := store.ChannelMemberUsernames(general.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"localuser", "onboarding", "builder"}, members)

	hub := NewHub(nil)
	hub.SetPolicy(polRel)
	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(polRel)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
	mux.HandleFunc("POST /api/v1/channels", rest.handleCreateChannel)

	do := func(ident auth.Identity, method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), ident))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	human := auth.Identity{ID: "human-sub", Username: "localuser", DisplayName: "Local User", Type: auth.TypeUser, AuthMethod: "oidc"}
	rec := do(human, http.MethodGet, "/api/v1/channels", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var channels []struct {
		Name   string `json:"name"`
		Public bool   `json:"public"`
		Member bool   `json:"member"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &channels))
	var found bool
	for _, ch := range channels {
		if ch.Name == "general" {
			found = true
			require.True(t, ch.Public)
			require.True(t, ch.Member, "seeded human must already be a member of #general")
		}
	}
	require.True(t, found, "general missing: %s", rec.Body.String())
	ident, err := store.GetIdentityByUsername("localuser")
	require.NoError(t, err)
	require.Equal(t, "human-sub", ident.AuthID, "OIDC login claims the seeded identity")

	onboarding := auth.Identity{ID: "key:onboarding", Username: "onboarding", Type: auth.TypeAgent, Groups: []string{"admin"}, Granted: []string{"admin"}, AuthMethod: "session"}
	builder := auth.Identity{ID: "key:builder", Username: "builder", Type: auth.TypeAgent, Groups: []string{"agent-build"}, Granted: []string{"agent-build"}, AuthMethod: "session"}
	rec = do(onboarding, http.MethodPost, "/api/v1/channels", `{"name":"new-project","public":true}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	rec = do(builder, http.MethodPost, "/api/v1/channels", `{"name":"worker-project","public":true}`)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}
