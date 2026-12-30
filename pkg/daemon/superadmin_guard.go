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
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// requireSuperAdmin refuses a caller without a protected capability: until the
// policy's rules decide, everyone but a stored super_admin. manage_roles alone
// makes a delegated admin, who may not do these actions.
func requireSuperAdmin(az authorizer, username, capability, action string) (int, error) {
	ok, err := az.Has(username, capability)
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("check permission: %w", err)
	}
	if !ok {
		return http.StatusForbidden, errors.New("forbidden: only super_admin can " + action)
	}
	return 0, nil
}

// isProtectedRole reports whether a role is one that only a super_admin may
// assign or take away: super_admin, admin, or any role with manage_roles.
func isProtectedRole(store domain.Store, role string) (bool, error) {
	switch role {
	case "":
		return false, nil
	case domain.RoleSuperAdmin, domain.RoleAdmin:
		return true, nil
	}
	perms, err := store.GetRolePermissions(role)
	if err != nil {
		return false, fmt.Errorf("get role permissions: %w", err)
	}
	return slices.Contains(perms, "manage_roles"), nil
}

// isPrivilegedIdentity reports whether an identity has administrative rights:
// from the bootstrap allowlist, from policy membership (which matches username
// or subject, so ident may be one that isn't stored yet), or from its stored
// role.
func isPrivilegedIdentity(store domain.Store, boot *auth.BootstrapSuperAdmins, polRel *policy.Reloader, ident *domain.Identity) (bool, error) {
	if boot.MatchesStored(ident) {
		return true, nil
	}
	if policyPrivileged(polRel, ident) {
		return true, nil
	}
	return isProtectedRole(store, ident.Role)
}

// policyPrivileged reports whether the policy gives an identity administrative
// rights. It doesn't use the store.
func policyPrivileged(polRel *policy.Reloader, ident *domain.Identity) bool {
	pol := polRel.Current()
	if pol == nil {
		return false
	}
	who := targetPerson(*ident)
	for _, g := range pol.EffectiveGroups(who, nil) {
		if g == domain.RoleSuperAdmin || g == domain.RoleAdmin {
			return true
		}
	}
	return pol.IsAdmin(who)
}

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

func validateRoleAssignment(store domain.Store, boot *auth.BootstrapSuperAdmins, polRel *policy.Reloader, actorRole, targetUsername, newRole string) (int, error) {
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

	if status, err := validateTargetIdentityMutation(store, boot, polRel, actorRole, target); err != nil {
		return status, err
	}
	if actorRole != domain.RoleSuperAdmin {
		protected, err := isProtectedRole(store, newRole)
		if err != nil {
			return http.StatusInternalServerError, err
		}
		if protected {
			return http.StatusForbidden, fmt.Errorf("forbidden: only super_admin can assign the %s role", newRole)
		}
	}

	if target.External && newRole == domain.RoleSuperAdmin {
		return http.StatusForbidden, errors.New("forbidden: an external user can't be a super_admin")
	}

	if target.Role == domain.RoleSuperAdmin && newRole != domain.RoleSuperAdmin {
		if boot.MatchesStored(target) {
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

	return 0, nil
}

// validateTargetIdentityMutation lets only a super_admin change an identity
// with administrative rights.
func validateTargetIdentityMutation(store domain.Store, boot *auth.BootstrapSuperAdmins, polRel *policy.Reloader, actorRole string, target *domain.Identity) (int, error) {
	if target == nil {
		return http.StatusNotFound, errors.New("user not found")
	}
	if actorRole == domain.RoleSuperAdmin {
		return 0, nil
	}
	privileged, err := isPrivilegedIdentity(store, boot, polRel, target)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if privileged {
		return http.StatusForbidden, errors.New("forbidden: only super_admin can modify an administrator")
	}
	return 0, nil
}

func validateIdentityDeactivation(store domain.Store, boot *auth.BootstrapSuperAdmins, polRel *policy.Reloader, actorRole string, target *domain.Identity, deactivate bool) (int, error) {
	if status, err := validateTargetIdentityMutation(store, boot, polRel, actorRole, target); err != nil {
		return status, err
	}
	if deactivate && target.Role == domain.RoleSuperAdmin {
		if boot.MatchesStored(target) {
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
	hub.DecisionsChangedForAll()
}

func isStoredSuper(store domain.IdentityStore, username string) bool {
	ident, err := store.GetIdentityByUsername(username)
	return err == nil && ident.Role == domain.RoleSuperAdmin
}

// reconnectDemoted closes the connections of a former super admin: they keep
// the groups they signed in with, which let them read every channel.
func reconnectDemoted(hub *Hub, username string, wasSuper bool, newRole string) {
	if hub != nil && wasSuper && newRole != domain.RoleSuperAdmin {
		hub.disconnect([]string{username})
	}
}
