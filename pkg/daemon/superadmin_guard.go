// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// requireAdmin refuses a caller that neither holds the capability nor
// administers the server.
func requireAdmin(az authorizer, username, capability, action string) (int, error) {
	ok, err := az.Has(username, capability)
	if err == nil && !ok {
		ok, err = az.Administers(username)
	}
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("check permission: %w", err)
	}
	if !ok {
		return http.StatusForbidden, errors.New("forbidden: only an admin can " + action)
	}
	return 0, nil
}

// isAdministrativeRole reports whether a role gives administrative rights:
// super_admin, admin, or any role with manage_roles.
func isAdministrativeRole(store domain.Store, role string) (bool, error) {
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

// isSuperAdminIdentity reports whether an identity is a super admin, so that
// only another one may change it or its keys: by the bootstrap list, its stored
// role, the policy (which matches username or subject, so ident may be one that
// isn't stored yet), or the scopes of one of its keys. moreScopes are those of a
// key that it doesn't have yet. A rule of the policy counts before the policy is
// activated too.
func isSuperAdminIdentity(store domain.Store, boot *auth.BootstrapSuperAdmins, polRel *policy.Reloader, ident *domain.Identity, moreScopes ...string) (bool, error) {
	if boot.MatchesStored(ident) || ident.Role == domain.RoleSuperAdmin {
		return true, nil
	}
	scopes, err := activeKeyScopes(store, ident.Username, time.Now().Unix)
	if err != nil {
		return false, err
	}
	who := targetPerson(*ident)
	who.Granted = slices.Concat(scopes[ident.Username], moreScopes)
	return slices.Contains(who.Granted, domain.RoleSuperAdmin) || polRel.Current().ManagesSuperAdmins(who), nil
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

// actorRole is the role that the checks below go by: super_admin for whoever may
// grant and revoke those rights, also by a rule, and otherwise the stored one.
func (h *RESTHandler) actorRole(actor *domain.Identity) (string, error) {
	super, err := h.isPolicyAdmin(actor)
	if err != nil || super {
		return domain.RoleSuperAdmin, err
	}
	return actor.Role, nil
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
	if actorRole != domain.RoleSuperAdmin && newRole == domain.RoleSuperAdmin {
		return http.StatusForbidden, fmt.Errorf("forbidden: only super_admin can assign the %s role", newRole)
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

// validateTargetIdentityMutation lets only a super_admin change another
// super admin.
func validateTargetIdentityMutation(store domain.Store, boot *auth.BootstrapSuperAdmins, polRel *policy.Reloader, actorRole string, target *domain.Identity) (int, error) {
	if target == nil {
		return http.StatusNotFound, errors.New("user not found")
	}
	if actorRole == domain.RoleSuperAdmin {
		return 0, nil
	}
	super, err := isSuperAdminIdentity(store, boot, polRel, target)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if super {
		return http.StatusForbidden, errors.New("forbidden: only super_admin can modify a super_admin")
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
	for _, client := range hub.clientsWithRole(role, store) {
		// Each of them, because an external admin has less than others.
		perms, err := store.GetUserPermissions(client.username)
		if slices.Contains(perms, permManageRoles) {
			perms, err = rolePermissions(store, client.username)
		}
		if err != nil {
			continue
		}
		hub.sendTo(client, marshalEvent("capabilities", capabilitiesChanged(perms)))
	}
	hub.DecisionsChangedForAll()
}

// storedRole returns the role of username, or "" when there is no such user.
func storedRole(store domain.IdentityStore, username string) string {
	ident, err := store.GetIdentityByUsername(username)
	if err != nil {
		return ""
	}
	return ident.Role
}

// reconnectDemoted closes the connections of a former admin or super admin: they
// keep the groups they signed in with, which let them read every channel.
func reconnectDemoted(hub *Hub, username, oldRole, newRole string) {
	wasAdmin := oldRole == domain.RoleSuperAdmin || oldRole == domain.RoleAdmin
	if hub != nil && wasAdmin && newRole != oldRole && newRole != domain.RoleSuperAdmin {
		hub.disconnect([]string{username})
	}
}
