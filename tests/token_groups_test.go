// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const tokenGroupsPolicy = `{
	"groups": {"super_admin": ["sub-root"], "admin": ["ada"], "human": ["kaz"], "flow": ["flow-svc"]},
	"channels": [{"channel": "vault", "read": ["kaz"], "manage": ["group:flow"]}],
	"wake": {"subscribers": ["group:flow"], "callers": ["group:human"]}
}`

// Whoever runs the identity provider chooses the groups in a login token, so
// they must not make anyone an administrator.
func TestTokenGroupsMakeNobodyAdmin(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		status := func(c credential, method, path, body string) int {
			t.Helper()
			code, _, err := c.do(method, path, body)
			require.NoError(t, err)
			return code
		}
		exchange := func(c credential) credential {
			t.Helper()
			code, body, err := c.do(http.MethodPost, "/api/v1/auth/session", "")
			require.NoError(t, err)
			require.Equal(t, http.StatusCreated, code, body)
			var out struct{ Token string }
			require.NoError(t, json.Unmarshal([]byte(body), &out))
			return s.byToken(out.Token)
		}
		sign := func(name string, groups ...string) credential {
			return s.byToken(s.issuer.sign(t, "sub-"+name, name, "app-client", groups))
		}
		sessions := auth.NewSessionManager(s.store, time.Hour)

		eve := sign("eve", "super_admin", "admin", "flow", "human")
		require.Equal(t, http.StatusOK, status(eve, http.MethodGet, "/api/v1/channels", ""), "ordinary access")
		// A session keeps a copy of the token's groups.
		old, _, err := sessions.Create(s.identity("eve").ID, "oidc", []string{"super_admin", "admin", "flow"})
		require.NoError(t, err)
		for via, c := range map[string]credential{"token": eve, "exchanged session": exchange(eve), "older session": s.byToken(old)} {
			require.Equal(t, http.StatusForbidden, status(c, http.MethodGet, "/api/v1/api-keys", ""), via)
			require.Equal(t, http.StatusForbidden, status(c, http.MethodPut, "/api/v1/admin/policy", `{"policy":"{}"}`), via)
			require.Equal(t, http.StatusForbidden, status(c, http.MethodGet, "/api/v1/channels/vault/messages", ""), via)
			require.Equal(t, http.StatusForbidden, status(c, http.MethodGet, "/api/v1/wake/events", ""), via)
			require.Equal(t, domain.RoleUser, s.identity("eve").Role, via)
		}

		// The policy, the bootstrap setting and the stored role still do.
		require.NoError(t, s.store.SetUserRole("owner", domain.RoleSuperAdmin))
		for name, role := range map[string]string{
			"root": domain.RoleSuperAdmin, "boss": domain.RoleSuperAdmin, "owner": domain.RoleSuperAdmin, "ada": domain.RoleAdmin,
		} {
			jwt := sign(name)
			for via, c := range map[string]credential{"token": jwt, "session": exchange(jwt)} {
				require.Equal(t, http.StatusOK, status(c, http.MethodGet, "/api/v1/api-keys", ""), "%s %s", name, via)
				if role == domain.RoleSuperAdmin {
					require.Equal(t, http.StatusOK, status(c, http.MethodGet, "/api/v1/channels/vault/messages", ""), "%s %s", name, via)
				}
			}
			require.Equal(t, role, s.identity(name).Role, name)
		}

		// So do the scopes an administrator gave an API key.
		bot, err := s.store.UpsertIdentity("key:bot", "bot", "Bot", "agent", "agent")
		require.NoError(t, err)
		key, _, err := sessions.CreateKey(bot.ID, "api_key", []string{"admin"})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, status(s.byToken(key), http.MethodGet, "/api/v1/api-keys", ""))
	}, func(t *testing.T, store domain.Store, _ *pkgdaemon.ServerConfig) {
		_, err := store.SavePolicyRevision(tokenGroupsPolicy, "test", "")
		require.NoError(t, err)
		_, err = store.CreateChannel("vault", true, nil, "channel")
		require.NoError(t, err)
	})
}
