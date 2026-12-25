// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// ensureSuperAdminGroups gives a stored super admin the super_admin group.
// The groups of its login token wouldn't count for that.
func ensureSuperAdminGroups(caller auth.Identity) auth.Identity {
	with := func(groups []string) []string {
		if slices.Contains(groups, domain.RoleSuperAdmin) {
			return groups
		}
		return append(slices.Clone(groups), domain.RoleSuperAdmin)
	}
	caller.Groups, caller.Granted = with(caller.Groups), with(caller.Granted)
	return caller
}

func validateRoleAssignment(store domain.Store, boot *auth.BootstrapSuperAdmins, actorRole, targetUsername, newRole string) (int, error) {
	if targetUsername == "" || strings.TrimSpace(newRole) == "" {
		return http.StatusBadRequest, errors.New("username and role are required")
	}

	target, err := store.GetIdentityByUsername(targetUsername)
	if err != nil {
		return http.StatusNotFound, fmt.Errorf("user not found: %s", targetUsername)
	}

	roles, err := store.ListRoles()
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("list roles: %w", err)
	}
	roleExists := false
	for _, r := range roles {
		if r.Name == newRole {
			roleExists = true
			break
		}
	}
	if !roleExists {
		return http.StatusBadRequest, fmt.Errorf("unknown role: %s", newRole)
	}

	if target.Role == domain.RoleSuperAdmin {
		if actorRole != domain.RoleSuperAdmin {
			return http.StatusForbidden, errors.New("forbidden: admin cannot modify super_admin")
		}
		if newRole != domain.RoleSuperAdmin {
			if boot.Matches(target.AuthID, target.Username) {
				return http.StatusForbidden, errors.New("forbidden: cannot demote bootstrap super_admin")
			}
			count, err := store.CountIdentitiesByRole(domain.RoleSuperAdmin)
			if err != nil {
				return http.StatusInternalServerError, fmt.Errorf("count super_admin identities: %w", err)
			}
			if count <= 1 {
				return http.StatusBadRequest, errors.New("cannot demote the last super_admin")
			}
		}
	}

	if newRole == domain.RoleSuperAdmin && actorRole != domain.RoleSuperAdmin {
		return http.StatusForbidden, errors.New("forbidden: only super_admin can assign super_admin role")
	}

	return 0, nil
}

func validateTargetIdentityMutation(actorRole string, target *domain.Identity) (int, error) {
	if target == nil {
		return http.StatusNotFound, errors.New("user not found")
	}
	if target.Role == domain.RoleSuperAdmin && actorRole != domain.RoleSuperAdmin {
		return http.StatusForbidden, errors.New("forbidden: admin cannot modify super_admin")
	}
	return 0, nil
}

func validateIdentityDeactivation(store domain.Store, boot *auth.BootstrapSuperAdmins, actorRole string, target *domain.Identity, deactivate bool) (int, error) {
	if status, err := validateTargetIdentityMutation(actorRole, target); err != nil {
		return status, err
	}
	if deactivate && target.Role == domain.RoleSuperAdmin {
		if boot.Matches(target.AuthID, target.Username) {
			return http.StatusForbidden, errors.New("forbidden: cannot deactivate bootstrap super_admin")
		}
		if !target.IsDeactivated() {
			count, err := store.CountIdentitiesByRole(domain.RoleSuperAdmin)
			if err != nil {
				return http.StatusInternalServerError, fmt.Errorf("count super_admin identities: %w", err)
			}
			if count <= 1 {
				return http.StatusBadRequest, errors.New("cannot deactivate the last super_admin")
			}
		}
	}
	return 0, nil
}

func broadcastRoleCapabilities(store domain.Store, hub *Hub, role string) {
	if store == nil || hub == nil {
		return
	}
	perms, err := store.GetRolePermissions(role)
	if err != nil {
		return
	}
	hub.BroadcastToRole(role, marshalEvent("capabilities", capabilitiesChanged(perms)), store)
}
