// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// CheckSignIn returns domain.ErrIdentityConflict when caller names an identity
// it may not use, or domain.ErrNameCheckUnavailable when that can't be told for
// an external caller's new username. Call it before any check that trusts the
// caller's username. The store's UpsertIdentity enforces the same rule atomically. pol and boot,
// which may be nil, know names that external callers may not take.
func CheckSignIn(store domain.Store, caller Identity, pol *policy.Reloader, boot *BootstrapSuperAdmins) error {
	assertedByProvider := caller.AuthMethod != AuthMethodMTLS && caller.AuthMethod != "session"
	if assertedByProvider && caller.AuthMethod != "" && domain.IsReservedAuthID(caller.ID) {
		log.Warn("sign-in refused: reserved subject", "username", caller.Username, "subject", caller.ID, "method", caller.AuthMethod)
		return domain.ErrIdentityConflict
	}
	holder, err := store.GetIdentityByUsername(caller.Username)
	if err == nil && !holder.AllowsSignIn(caller.ID) {
		log.Warn("sign-in refused: username belongs to another identity",
			"username", caller.Username, "subject", caller.ID, "method", caller.AuthMethod, "identity", holder.ID)
		return domain.ErrIdentityConflict
	}
	if !caller.External {
		return nil
	}
	owner, err := externalNameOwner(store, caller, err != nil || holder.AuthID != caller.ID, pol, boot)
	if err != nil {
		log.Warn("sign-in refused: cannot check external username", "username", caller.Username, "subject", caller.ID, "err", err)
		return err
	}
	if owner != "" {
		log.Warn("sign-in refused: external username is taken", "username", caller.Username, "subject", caller.ID, "by", owner)
		return domain.ErrIdentityConflict
	}
	return nil
}

// WriteSignInError answers a request whose sign-in failed with an error of
// CheckSignIn or UpsertCaller.
func WriteSignInError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrIdentityConflict):
		http.Error(w, domain.ErrIdentityConflict.Error(), http.StatusConflict)
	case errors.Is(err, domain.ErrNameCheckUnavailable):
		http.Error(w, domain.ErrNameCheckUnavailable.Error(), http.StatusServiceUnavailable)
	default:
		http.Error(w, "identity provisioning failed", http.StatusInternalServerError)
	}
}

// externalNameOwner says what keeps an external caller from its username, or
// "". Its issuer picks the name, so it may not be that of a handle, a mention
// group, an agent that hasn't signed in yet, or a bootstrap super admin. A new
// name may not differ from an existing one only in case either, and is refused
// while the names in Hive aren't known. An account keeps the name it has then.
func externalNameOwner(store domain.Store, caller Identity, isNew bool, pol *policy.Reloader, boot *BootstrapSuperAdmins) (string, error) {
	name := caller.Username
	reserved, unknown := pol.ReservesName(name)
	switch {
	case name == "" || strings.EqualFold(name, "all") || domain.SystemAuthID(strings.ToLower(name)) != "":
		return "Sharkfin", nil
	case boot.reservesName(name):
		return "a bootstrap super admin", nil
	case reserved:
		return "a Hive agent, handle or team", nil
	}
	if !isNew {
		if _, err := store.GetMentionGroup(name); err == nil {
			return "a handle or mention group", nil
		}
		return "", nil
	}
	groups, err := store.ListMentionGroups()
	if err != nil {
		return "", fmt.Errorf("check external username: %w", err)
	}
	if slices.ContainsFunc(groups, func(g domain.MentionGroup) bool { return strings.EqualFold(g.Slug, name) }) {
		return "a handle or mention group", nil
	}
	idents, err := store.ListIdentities()
	if err != nil {
		return "", fmt.Errorf("check external username: %w", err)
	}
	if slices.ContainsFunc(idents, func(i domain.Identity) bool { return i.AuthID != caller.ID && strings.EqualFold(i.Username, name) }) {
		return "another identity", nil
	}
	if unknown != nil {
		return "", fmt.Errorf("%w: %w", domain.ErrNameCheckUnavailable, unknown)
	}
	return "", nil
}

// UpsertCaller finds or creates the stored identity of a signed-in caller, and
// records whether it is external, and which issuer and subject it signed in with
// then.
func UpsertCaller(store domain.Store, caller Identity, role string) (*domain.Identity, error) {
	if caller.External {
		ident, err := store.UpsertExternalIdentity(caller.ID, caller.Username, caller.DisplayName, caller.Type, role)
		if err != nil {
			return nil, err
		}
		if caller.OIDCIssuer != "" && caller.OIDCSubject != "" {
			if err := store.RecordExternalSignIn(domain.ExternalSignIn{
				IdentityID: ident.ID, AuthID: caller.ID, Issuer: caller.OIDCIssuer, Subject: caller.OIDCSubject,
			}); err != nil {
				return nil, err
			}
		}
		if ident.Role != domain.RoleSuperAdmin {
			return ident, nil
		}
		// An external account is never a super admin, whoever made it one.
		if err := store.SetUserRole(ident.Username, role); err != nil {
			return nil, fmt.Errorf("demote external super admin: %w", err)
		}
		ident.Role = role
		return ident, nil
	}
	return store.UpsertIdentity(caller.ID, caller.Username, caller.DisplayName, caller.Type, role)
}
