// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTokenGroupsGiveNoProtectedRight(t *testing.T) {
	pol, err := Parse([]byte(`{
		"groups": {"super_admin": ["root"], "admin": ["ada"], "staff": ["sam"]},
		"channels": [{"channel": "dev", "read": ["group:staff"], "write": ["group:staff"], "share": ["group:staff"], "manage": ["group:admin", "group:staff"]}],
		"wake": {"subscribers": ["group:staff"], "callers": ["group:staff"]},
		"prompts": {"resolvers": ["group:staff"]}
	}`))
	require.NoError(t, err)

	protected := func(p Person) map[string]bool {
		return map[string]bool{
			"share":          pol.CanChannelAccess(p, "", "dev", true, "share"),
			"manage":         pol.CanChannelAccess(p, "", "dev", true, "manage"),
			"subscribe wake": pol.CanSubscribeWake(p),
			"trigger wake":   pol.CanTriggerWake(p),
			"resolve":        pol.CanResolvePrompt(p),
		}
	}
	all := []string{"super_admin", "admin", "staff"}

	token := Person{Subject: "sub-eve", Username: "eve", TokenGroups: all}
	for right, got := range protected(token) {
		require.False(t, got, right)
	}
	require.False(t, pol.IsSuperAdmin(token))
	require.Equal(t, "user", pol.ResolvedRole(token, "user"))
	require.False(t, pol.CanChannel(token, "other", "read"), "no super_admin bypass")

	// Ordinary access still follows them.
	require.True(t, pol.HasAnyAccess(token))
	require.True(t, pol.CanChannel(token, "dev", "read"))
	require.True(t, pol.CanChannel(token, "dev", "write"))
	require.Equal(t, "agent", pol.ResolvedRole(Person{Username: "bot", TokenGroups: []string{"agent-build"}}, "user"))

	// The same groups count from the policy, or when Sharkfin granted them.
	for _, p := range []Person{{Username: "sam"}, {Username: "eve", Granted: []string{"staff"}}} {
		for right, got := range protected(p) {
			require.True(t, got, "%v: %s", p, right)
		}
	}
	require.Equal(t, "super_admin", pol.ResolvedRole(Person{Username: "root"}, "user"))
	require.Equal(t, "admin", pol.ResolvedRole(Person{Username: "ada"}, "user"))
	require.Equal(t, "admin", pol.ResolvedRole(Person{Username: "eve", Granted: []string{"admin"}}, "user"))

	results, err := RunTests(pol, []byte(`{"tests": [
		{"name": "token", "username": "eve", "groups": ["staff"], "channel": "dev", "action": "share", "expect": "deny"},
		{"name": "key", "username": "eve", "scopes": ["staff"], "channel": "dev", "action": "share", "expect": "allow"}
	]}`))
	require.NoError(t, err)
	for _, r := range results {
		require.True(t, r.Passed, r.Name)
	}
}
