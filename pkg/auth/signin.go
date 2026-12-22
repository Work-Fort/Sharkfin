// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// CheckSignIn returns domain.ErrIdentityConflict when caller names an identity
// it may not use. Call it before any check that trusts the caller's username.
// The store's UpsertIdentity enforces the same rule atomically.
func CheckSignIn(store domain.Store, caller Identity) error {
	assertedByProvider := caller.AuthMethod != AuthMethodMTLS && caller.AuthMethod != "session"
	if assertedByProvider && caller.AuthMethod != "" && domain.IsReservedAuthID(caller.ID) {
		log.Warn("sign-in refused: reserved subject", "username", caller.Username, "subject", caller.ID, "method", caller.AuthMethod)
		return domain.ErrIdentityConflict
	}
	holder, err := store.GetIdentityByUsername(caller.Username)
	if err != nil || holder.AllowsSignIn(caller.ID) {
		return nil
	}
	log.Warn("sign-in refused: username belongs to another identity",
		"username", caller.Username, "subject", caller.ID, "method", caller.AuthMethod, "identity", holder.ID)
	return domain.ErrIdentityConflict
}

// UpsertCaller finds or creates the stored identity of a signed-in caller.
// The store makes the very first identity an admin; an external caller never
// gets that, so theirs is created with its own role first.
func UpsertCaller(store domain.Store, caller Identity, role string) (*domain.Identity, error) {
	if caller.External {
		if _, err := store.GetIdentityByUsername(caller.Username); err != nil {
			all, err := store.ListIdentities()
			if err != nil {
				return nil, err
			}
			if len(all) == 0 {
				if _, err := store.CreateIdentityIfAbsent(caller.ID, caller.Username, caller.DisplayName, caller.Type, role); err != nil {
					return nil, err
				}
			}
		}
	}
	return store.UpsertIdentity(caller.ID, caller.Username, caller.DisplayName, caller.Type, role)
}
