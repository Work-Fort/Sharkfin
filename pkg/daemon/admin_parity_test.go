// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// parityTestPolicy gives bob policy:delegate, and nothing else, by a rule.
var parityTestPolicy = strings.Replace(sharedTestPolicy, `"sharkfin_tests"`, `"sharkfin": [
	{"id": "ops", "principals": ["bob"], "capabilities": ["sharkfin:policy:delegate"]},
	{"id": "users", "principals": ["type:user"], "capabilities": ["sharkfin:channel:read"]},
	{"id": "root", "principals": ["zoe"], "capabilities": ["sharkfin:policy:admin"]}
], "sharkfin_tests"`, 1)

func requireAdminParity(t *testing.T, az authorizer, who string) {
	t.Helper()
	for _, c := range policy.Capabilities {
		ok, err := az.Has(who, c.Name)
		require.NoError(t, err)
		if policy.InOtherSection(c.Name) && !az.policy.Unified() && policy.LegacyPermission(c.Name) == "" {
			continue // only the policy's own section decides
		}
		require.Equal(t, !c.ExplicitOnly && c.Name != policy.CapPolicyAdmin, ok, "%s %s", who, c.Name)
	}
}

func TestRuleDelegateHasAdminParityOnceActive(t *testing.T) {
	e := newPolicyEnv(t, parityTestPolicy)
	_, err := e.store.UpsertIdentity("uuid-zoe", "zoe", "zoe", "user", domain.RoleUser)
	require.NoError(t, err)
	az := authorizer{e.store, e.rel}
	reads := func(who string) bool {
		return readsEveryChannel(e.store, e.rel, auth.Identity{ID: "uuid-" + who, Username: who, Type: "user"}, e.ids["bob"].ID)
	}

	// Saving the rule changes nothing yet, and the report says what will.
	require.False(t, reads("bob"))
	ok, err := az.Has("bob", policy.CapStorageView)
	require.NoError(t, err)
	require.False(t, ok)
	r := e.preview()
	for _, right := range []string{policy.CapStorageView, policy.CapUsageView, policy.CapEmojiManage, policy.CapWakeSubscribe, policy.CapPromptResolve, "sharkfin:channel:share on random", "sharkfin:channel:read on secret as a non-member"} {
		require.True(t, hasDifference(r, "bob", right), "%s: %+v", right, r.Differences)
	}
	require.False(t, hasDifference(r, "bob", policy.CapPolicyAdmin))

	e.mustActivate()
	requireAdminParity(t, az, "bob")
	require.True(t, reads("bob"))
	perms, err := az.Permissions("bob")
	require.NoError(t, err)
	infra, err := az.Permissions("infra")
	require.NoError(t, err)
	require.Equal(t, infra, perms)

	// Signing in stores the role that searches go by.
	require.Equal(t, 200, e.do("bob", "GET", "/api/v1/policy/shared", "").Code)
	ident, err := e.store.GetIdentityByUsername("bob")
	require.NoError(t, err)
	require.Equal(t, domain.RoleAdmin, ident.Role)

	// The boundary: who is a super admin.
	e.put("bob", strings.Replace(string(e.rel.Raw()), `"super_admin": ["owner"]`, `"super_admin": ["owner", "bob"]`, 1), nil, 403)
	e.put("bob", strings.Replace(string(e.rel.Raw()), `["zoe"]`, `["zoe", "bob"]`, 1), nil, 403)
	e.put("bob", strings.Replace(string(e.rel.Raw()), `"admin": ["infra"]`, `"admin": ["infra", "ann"]`, 1), nil, 200)
	ok, err = az.Has("bob", policy.CapPolicyAdmin)
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = az.Has("zoe", policy.CapPolicyAdmin)
	require.NoError(t, err)
	require.True(t, ok)

	// Losing the rule ends it at once, for the stored role too.
	e.put("owner", strings.Replace(string(e.rel.Raw()), `"principals": ["bob"]`, `"principals": ["ann"]`, 1), nil, 200)
	ok, err = az.Has("bob", policy.CapStorageView)
	require.NoError(t, err)
	require.False(t, ok)
	require.False(t, reads("bob"))
	ident, err = e.store.GetIdentityByUsername("bob")
	require.NoError(t, err)
	require.Equal(t, domain.RoleUser, ident.Role)
}

// While the database roles decide, admin and any role with manage_roles have
// every permission, whether the role names it or not.
func TestRoleAdminHasParity(t *testing.T) {
	e := newPolicyEnv(t, "")
	az := authorizer{e.store, e.rel}
	require.NoError(t, e.store.RevokePermission(domain.RoleAdmin, "emoji:manage"))
	require.NoError(t, e.store.CreateRole("helper"))
	require.NoError(t, e.store.GrantPermission("helper", "manage_roles"))
	require.NoError(t, e.store.SetUserRole("bob", "helper"))
	_, err := e.store.UpsertExternalIdentity("tester:1", "t-ann", "Ann", "user", domain.RoleUser)
	require.NoError(t, err)

	requireAdminParity(t, az, "infra")
	requireAdminParity(t, az, "bob")
	infra, err := az.Permissions("infra")
	require.NoError(t, err)
	bob, err := az.Permissions("bob")
	require.NoError(t, err)
	require.Equal(t, infra, bob)
	require.Contains(t, infra, "emoji:manage")

	for _, role := range []string{"helper", domain.RoleAdmin} {
		require.NoError(t, e.store.SetUserRole("t-ann", role))
		for _, name := range []string{policy.CapStorageView, policy.CapEmojiManage, policy.CapPolicyAdmin} {
			ok, err := az.Has("t-ann", name)
			require.NoError(t, err)
			require.False(t, ok, "external %s: %s", role, name)
		}
	}
}
