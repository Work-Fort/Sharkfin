// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// A policy stored before outside users were refused in channel rules still
// loads, but gives them nothing; the API refuses to save it again.
func TestOutsideUsersInChannelRules(t *testing.T) {
	const stored = `{
		"groups": {"super_admin": ["kazw"], "human": ["kazw"]},
		"channels": [
			{"channel": "beta", "read": ["ext-ann", "nia"], "write": ["ext:sub-ann", "group:extg:beta"]},
			{"channel": "*", "manage": ["group:admin"]}
		],
		"public_channels": {"read": ["group:human", "group:extg:beta"]}
	}`
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, stored, func(_ *testing.T, _ domain.Store, cfg *pkgdaemon.ServerConfig) {
			cfg.ExtraOIDC[0].Namespace = &auth.Namespace{PrincipalPrefix: "ext:", UsernamePrefix: "ext-", GroupPrefix: "extg:"}
		})
		s.session(http.MethodGet, s.internal.sign(map[string]any{"sub": "sub-nia", "preferred_username": "nia"}), http.StatusOK)
		admin := s.as(s.internal.sign(claimsOf("sub-1", "kazw")))
		ann := s.as(s.testers.sign(map[string]any{"sub": "sub-ann", "preferred_username": "ann", "groups": []string{"beta"}}))
		nia := s.as(s.internal.sign(claimsOf("sub-nia", "nia")))

		_, err := s.store.CreateChannel("open", true, nil, "channel")
		require.NoError(t, err)
		for _, channel := range []string{"beta", "open"} {
			code, body, err := ann.do(http.MethodGet, "/api/v1/channels/"+channel+"/messages", "")
			require.NoError(t, err)
			require.Equal(t, http.StatusForbidden, code, body)
		}
		// Other entries of the same rule keep working.
		code, body, err := nia.do(http.MethodGet, "/api/v1/channels/beta/messages", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code, body)

		send := func(method, path, pol string) (int, string) {
			req, err := json.Marshal(map[string]string{"policy": pol})
			require.NoError(t, err)
			code, body, err := admin.do(method, path, string(req))
			require.NoError(t, err)
			return code, body
		}
		endpoints := map[string]string{
			"/api/v1/admin/policy/validate": http.MethodPost,
			"/api/v1/admin/policy/import":   http.MethodPost,
			"/api/v1/admin/policy":          http.MethodPut,
		}
		const base = `{"groups": {"super_admin": ["kazw"], "human": ["kazw"]}, `
		for path, method := range endpoints {
			for _, entry := range []string{"ext-ann", "ext:sub-ann", "group:extg:beta"} {
				for _, section := range []string{
					`"channels": [{"channel": "beta", "manage": ["` + entry + `"]}]}`,
					`"public_channels": {"read": ["` + entry + `"]}}`,
				} {
					code, body := send(method, path, base+section)
					require.Equal(t, http.StatusBadRequest, code, "%s %s: %s", path, section, body)
					require.Contains(t, body, entry+": outside users get channels only through team:")
				}
			}
		}
		// Import without a body takes the active document.
		code, body, err = admin.do(http.MethodPost, "/api/v1/admin/policy/import", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusBadRequest, code, body)
		rev, err := s.store.GetLatestPolicyRevision()
		require.NoError(t, err)
		require.Equal(t, stored, rev.PolicyJSON)

		for path, method := range endpoints {
			code, body := send(method, path, base+`"channels": [{"channel": "beta", "read": ["t-ann"]}],
				"dms": [{"from": ["ext-ann"], "to": ["group:human"]}], "directory": {"read": ["ext:sub-ann", "group:extg:beta"]}}`)
			require.Less(t, code, 300, "%s: %s", path, body)
		}
	})
}

// The same for outside users who are members of a policy group, and for
// patterns broad enough to match them.
func TestOutsideUsersInGroupsAndPatterns(t *testing.T) {
	const stored = `{
		"groups": {"super_admin": ["kazw"], "admin": ["kazw", "t-ann"], "staff": ["agent-*", "nia", "t*"]},
		"channels": [
			{"channel": "beta", "read": ["t*", "group:staff"]},
			{"channel": "*", "manage": ["group:admin"]}
		]
	}`
	// Only a super_admin may drop t-ann from groups.admin.
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, stored)
		admin := s.as(s.internal.sign(claimsOf("sub-1", "kazw")))
		ann := s.as(s.testers.sign(claimsOf("sub-ann", "ann")))
		nia := s.as(s.internal.sign(claimsOf("sub-nia", "nia")))

		get := func(c credential, path string, want int) {
			t.Helper()
			code, body, err := c.do(http.MethodGet, path, "")
			require.NoError(t, err)
			require.Equal(t, want, code, body)
		}
		get(ann, "/api/v1/channels/beta/messages", http.StatusForbidden)
		get(ann, "/api/v1/admin/policy", http.StatusForbidden)
		get(nia, "/api/v1/channels/beta/messages", http.StatusOK)

		send := func(method, path, pol string) (int, string) {
			req, err := json.Marshal(map[string]string{"policy": pol})
			require.NoError(t, err)
			code, body, err := admin.do(method, path, string(req))
			require.NoError(t, err)
			return code, body
		}
		policyWith := func(member, reader string) string {
			return `{"groups": {"super_admin": ["kazw"], "admin": ["kazw"], "staff": ["nia", "` + member + `"]},
				"channels": [{"channel": "beta", "read": ["group:staff", "` + reader + `"]}]}`
		}
		endpoints := map[string]string{
			"/api/v1/admin/policy/validate": http.MethodPost,
			"/api/v1/admin/policy/import":   http.MethodPost,
			"/api/v1/admin/policy":          http.MethodPut,
		}
		for path, method := range endpoints {
			for _, entry := range []string{"t-ann", "tester:sub-ann", "t-*", "t*"} {
				for _, pol := range []string{policyWith(entry, "agent-*"), policyWith("agent-*", entry)} {
					code, body := send(method, path, pol)
					require.Equal(t, http.StatusBadRequest, code, "%s %s: %s", path, pol, body)
					require.Contains(t, body, entry+": outside users get channels only through team:")
				}
			}
		}
		rev, err := s.store.GetLatestPolicyRevision()
		require.NoError(t, err)
		require.Equal(t, stored, rev.PolicyJSON)
		for path, method := range endpoints {
			code, body := send(method, path, policyWith("agent-*", "agent-*"))
			require.Less(t, code, 300, "%s: %s", path, body)
		}
	})
}

// The same for a policy group named like the groups in outside users' tokens.
func TestOutsideUsersInGroupNames(t *testing.T) {
	const stored = `{
		"groups": {"super_admin": ["kazw"], "staff": ["nia"], "tester:beta": ["kazw"]},
		"channels": [{"channel": "*", "manage": ["group:super_admin"]}]
	}`
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, stored)
		adminToken := s.internal.sign(claimsOf("sub-1", "kazw"))
		s.session(http.MethodGet, adminToken, http.StatusOK)
		admin := s.as(adminToken)
		ann := s.as(s.testers.sign(map[string]any{"sub": "sub-ann", "preferred_username": "ann", "groups": []string{"beta"}}))
		nia := s.as(s.internal.sign(claimsOf("sub-nia", "nia")))

		code, body, err := nia.do(http.MethodGet, "/api/v1/presence", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code, body)
		require.Contains(t, body, `"kazw"`, "a normal group still opens the directory")
		code, body, err = ann.do(http.MethodGet, "/api/v1/presence", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code, body)
		require.NotContains(t, body, `"kazw"`)

		for path, method := range map[string]string{
			"/api/v1/admin/policy/validate": http.MethodPost,
			"/api/v1/admin/policy/import":   http.MethodPost,
			"/api/v1/admin/policy":          http.MethodPut,
		} {
			send := func(group string) (int, string) {
				req, err := json.Marshal(map[string]string{"policy": `{"groups": {"super_admin": ["kazw"], "` + group + `": ["nia"]}}`})
				require.NoError(t, err)
				code, body, err := admin.do(method, path, string(req))
				require.NoError(t, err)
				return code, body
			}
			code, body := send("tester:beta")
			require.Equal(t, http.StatusBadRequest, code, "%s: %s", path, body)
			require.Contains(t, body, "group:tester:beta: outside users get channels only through team:")
			code, body = send("beta")
			require.Less(t, code, 300, "%s: %s", path, body)
		}
	})
}

func claimsOf(sub, username string) map[string]any {
	return map[string]any{"sub": sub, "preferred_username": username}
}
