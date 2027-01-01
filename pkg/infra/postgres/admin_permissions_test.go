// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// A permission that an upgrade adds without giving it to any role is held by
// admins and super admins right away.
func TestAdminHoldsUnassignedPermission(t *testing.T) {
	const added = "future_permission"
	s := newTestStore(t)
	_, err := s.db.Exec("INSERT INTO permissions (name) VALUES ($1)", added)
	require.NoError(t, err)
	for name, role := range map[string]string{"owner": domain.RoleSuperAdmin, "infra": domain.RoleAdmin, "bob": domain.RoleUser, "bot": domain.RoleAgent} {
		_, err := s.UpsertIdentity("uuid-"+name, name, name, "user", domain.RoleUser)
		require.NoError(t, err)
		require.NoError(t, s.SetUserRole(name, role))
	}
	_, err = s.UpsertExternalIdentity("tester:1", "t-ann", "Ann", "user", domain.RoleUser)
	require.NoError(t, err)
	require.NoError(t, s.SetUserRole("t-ann", domain.RoleAdmin))

	for name, want := range map[string]bool{"owner": true, "infra": true, "bob": false, "bot": false, "t-ann": false, "nobody": false} {
		has, err := s.HasPermission(name, added)
		require.NoError(t, err)
		require.Equal(t, want, has, name)
		perms, err := s.GetUserPermissions(name)
		require.NoError(t, err)
		if want {
			require.Contains(t, perms, added, name)
		} else {
			require.NotContains(t, perms, added, name)
		}
	}
	// An external admin still has what its role names.
	has, err := s.HasPermission("t-ann", "manage_roles")
	require.NoError(t, err)
	require.True(t, has)
}
