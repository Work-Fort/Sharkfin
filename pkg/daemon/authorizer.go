// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// authorizer is the one place that decides about role permissions and
// administrative capabilities, for REST, WebSocket and MCP. Until an admin
// activates the policy's rules, the database roles decide; from then on the
// rules do. Access to single channels, handles, direct messages, wake and
// prompts always comes from the policy's other sections.
type authorizer struct {
	store  domain.Store
	policy *policy.Reloader
}

// unified returns the policy whose rules decide, or nil while the roles do.
func (a authorizer) unified() *policy.Policy {
	if !a.policy.Unified() {
		return nil
	}
	if pol := a.policy.Current(); pol != nil {
		return pol
	}
	return policy.DenyAll()
}

var errRolesManagedByPolicy = &channelRenameError{status: http.StatusConflict, message: "roles are managed by the policy: change its groups and rules instead"}

// rolesWritable refuses changes to database roles once the policy decides.
func (a authorizer) rolesWritable() error {
	if a.policy.Unified() {
		return errRolesManagedByPolicy
	}
	return nil
}

// subjectOf is how rules see a stored identity. provisionCaller keeps the
// stored role in line with the policy, so an administrative one stands for the
// group, and the others say what kind of account it is.
func subjectOf(ident *domain.Identity) policy.Subject {
	s := policy.Subject{Person: targetPerson(*ident)}
	switch {
	case ident.Role == domain.RoleSuperAdmin && !ident.External, ident.Role == domain.RoleAdmin:
		s.Granted = []string{ident.Role}
	default:
		s.Kind = subjectKind(ident)
	}
	return s
}

// isStoredAdmin reports whether the stored role is admin or super_admin.
// Accounts of additional OIDC issuers never count.
func isStoredAdmin(ident *domain.Identity) bool {
	return !ident.External && (ident.Role == domain.RoleSuperAdmin || ident.Role == domain.RoleAdmin)
}

func subjectKind(ident *domain.Identity) string {
	role := ident.Role
	if role != domain.RoleUser && role != domain.RoleAgent && role != domain.RoleBot {
		role = domain.RoleForIdentityType(ident.Type)
	}
	switch role {
	case domain.RoleAgent:
		return domain.IdentityTypeAgent
	case domain.RoleBot:
		return domain.IdentityTypeService
	}
	return domain.IdentityTypeUser
}

// Has reports whether username holds a permission, given by its capability name
// or the name of the database permission. One limited to some channels counts;
// HasOn checks the channel.
func (a authorizer) Has(username, permission string) (bool, error) {
	return a.has(username, permission, nil)
}

// HasOn is Has for one channel. While the database roles decide, those are the
// same. Changing who a private channel belongs to or is for needs an admin.
func (a authorizer) HasOn(username, permission string, ch *domain.Channel) (bool, error) {
	ok, err := a.has(username, permission, &policy.ChannelInfo{UUID: ch.UUID, Name: ch.Name, Public: ch.Public})
	if err != nil || !ok || a.unified() == nil || ch.Public {
		return ok, err
	}
	if c := policy.FindCapability(permission); c != nil && policy.ProtectedOnPrivateChannels(c.Name) {
		return a.Administers(username)
	}
	return true, nil
}

// Administers reports whether username may administer the server, as a super
// admin or as an admin.
func (a authorizer) Administers(username string) (bool, error) {
	ok, err := a.Has(username, policy.CapPolicyDelegate)
	if err != nil || ok {
		return ok, err
	}
	return a.ManagesSuperAdmins(username)
}

// ManagesSuperAdmins reports whether username may grant and revoke super admin
// rights: the one thing that an admin can't do.
func (a authorizer) ManagesSuperAdmins(username string) (bool, error) {
	return a.Has(username, policy.CapPolicyAdmin)
}

func (a authorizer) has(username, permission string, ch *policy.ChannelInfo) (bool, error) {
	pol := a.unified()
	c := policy.FindCapability(permission)
	if pol != nil && c != nil {
		ident, err := a.store.GetIdentityByUsername(username)
		if err != nil {
			return false, fmt.Errorf("get identity: %w", err)
		}
		return pol.Holds(subjectOf(ident), c.Name, ch), nil
	}
	if pol != nil {
		return false, nil
	}
	if c != nil && c.Internal {
		ident, err := a.store.GetIdentityByUsername(username)
		if err != nil {
			return false, fmt.Errorf("get identity: %w", err)
		}
		if ident.External {
			return false, nil
		}
	}
	if c != nil && c.Name == permission {
		if permission = policy.LegacyPermission(c.Name); permission == "" {
			ident, err := a.store.GetIdentityByUsername(username)
			if err != nil {
				return false, fmt.Errorf("get identity: %w", err)
			}
			switch {
			case c.ExplicitOnly:
				return false, nil
			case ident.Role == domain.RoleSuperAdmin:
				return true, nil
			case c.SuperAdminOnly():
				return false, nil
			case isStoredAdmin(ident):
				return true, nil
			}
			return a.managesRoles(username)
		}
	}
	ok, err := a.store.HasPermission(username, permission)
	if err != nil || ok || permission == permManageRoles {
		return ok, err
	}
	return a.managesRoles(username)
}

// permManageRoles is the database permission for policy:delegate.
const permManageRoles = "manage_roles"

// managesRoles reports whether the database role of username has manage_roles,
// which makes it as good as admin: it has every permission that an admin has,
// also those no role names. Accounts of additional OIDC issuers have only what
// their role names.
func (a authorizer) managesRoles(username string) (bool, error) {
	ok, err := a.store.HasPermission(username, permManageRoles)
	if err != nil || !ok {
		return false, err
	}
	ident, err := a.store.GetIdentityByUsername(username)
	if err != nil {
		return false, fmt.Errorf("get identity: %w", err)
	}
	return !ident.External, nil
}

// requireOn returns a 403 unless username holds the permission on ch.
func (a authorizer) requireOn(username, permission string, ch *domain.Channel) error {
	ok, err := a.HasOn(username, permission, ch)
	if err != nil {
		return &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check permission: %v", err)}
	}
	if !ok {
		message := "permission denied: " + permission + " on " + ch.Name
		if !ch.Public {
			message += " (a private channel)"
		}
		return &channelRenameError{status: http.StatusForbidden, message: message}
	}
	return nil
}

// Permissions lists what username holds under the names clients know: those of
// the database permissions.
func (a authorizer) Permissions(username string) ([]string, error) {
	pol := a.unified()
	if pol == nil {
		return rolePermissions(a.store, username)
	}
	ident, err := a.store.GetIdentityByUsername(username)
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	s := subjectOf(ident)
	var out []string
	for _, c := range policy.Capabilities {
		held := pol.Holds(s, c.Name, nil)
		if c.Name == policy.CapChannelShare {
			held = pol.HoldsEverything(s.Person) || slices.ContainsFunc(pol.Channels, func(r policy.ChannelRule) bool {
				return pol.CanChannel(s.Person, r.Channel, "share")
			})
		}
		if held {
			out = append(out, c.Aliases...)
		}
	}
	slices.Sort(out)
	return out, nil
}

// rolePermissions lists what the database role gives username.
func rolePermissions(store domain.Store, username string) ([]string, error) {
	perms, err := store.GetUserPermissions(username)
	if err != nil || !slices.ContainsFunc(perms, func(p string) bool { return p == permManageRoles || isInternalPermission(p) }) {
		return perms, err
	}
	ident, err := store.GetIdentityByUsername(username)
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	return effectivePermissions(perms, ident.External), nil
}

// effectivePermissions turns the stored permissions of a role into what an
// identity with it may do. The database has no emoji:upload: whoever may use
// custom emojis has it. Whoever has manage_roles has all that an admin has.
// External accounts have no internal permission, and only what is stored.
func effectivePermissions(stored []string, external bool) []string {
	perms := slices.Clone(stored)
	if external {
		return slices.DeleteFunc(perms, isInternalPermission)
	}
	if slices.Contains(perms, permManageRoles) {
		for _, c := range policy.Capabilities {
			if !c.ExplicitOnly && !c.SuperAdminOnly() {
				perms = append(perms, c.Aliases...)
			}
		}
		slices.Sort(perms)
		return slices.Compact(perms)
	}
	if upload := policy.FindCapability(policy.CapEmojiUpload).Aliases[0]; !slices.Contains(perms, upload) &&
		slices.Contains(perms, policy.LegacyPermission(policy.CapEmojiUpload)) {
		perms = append(perms, upload)
		slices.Sort(perms)
	}
	return perms
}

func isInternalPermission(name string) bool {
	c := policy.FindCapability(name)
	return c != nil && c.Internal
}

// policyRole returns the role the policy itself gives an identity: from its
// groups, the bootstrap list and the scopes of its API keys.
func policyRole(pol *policy.Policy, boot *auth.BootstrapSuperAdmins, ident *domain.Identity, keyScopes []string) string {
	if boot.MatchesStored(ident) {
		return domain.RoleSuperAdmin
	}
	who := targetPerson(*ident)
	who.Granted = keyScopes
	return pol.ResolvedRole(who, ident.Type)
}

// activeKeyScopes returns the scopes of the usable API keys of principal, or of
// everyone when it is "", by username.
func activeKeyScopes(store domain.Store, principal string, now func() int64) (map[string][]string, error) {
	keys, err := store.ListAPIKeys(principal)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	out := map[string][]string{}
	for _, k := range keys {
		if k.RevokedAt == nil && k.ExpiresAt.Unix() > now() {
			out[k.Principal] = append(out[k.Principal], k.Scopes...)
		}
	}
	return out, nil
}

// projectRoles writes the administrative roles the policy gives into the
// identities, so that nobody keeps one that only the database had. It
// only makes sense once the policy decides. It returns whose role changed.
func projectRoles(store domain.Store, pol *policy.Policy, boot *auth.BootstrapSuperAdmins, scopes map[string][]string) (changed []string, err error) {
	idents, err := store.ListIdentities()
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}
	for i := range idents {
		ident := &idents[i]
		if ident.Role != domain.RoleSuperAdmin && ident.Role != domain.RoleAdmin {
			continue
		}
		if role := policyRole(pol, boot, ident, scopes[ident.Username]); role != ident.Role {
			if err := store.SetUserRole(ident.Username, role); err != nil {
				return changed, fmt.Errorf("set role of %s: %w", ident.Username, err)
			}
			changed = append(changed, ident.Username)
			log.Info("policy: role now follows the policy", "user", ident.Username, "was", ident.Role, "role", role)
		}
	}
	return changed, nil
}
