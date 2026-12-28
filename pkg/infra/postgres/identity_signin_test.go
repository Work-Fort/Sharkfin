// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func openIdentityStore(t *testing.T) domain.Store { return newTestStore(t) }

func TestIdentitySignIn(t *testing.T) { storetest.IdentitySignIn(t, openIdentityStore) }

func TestMarkExternalIdentities(t *testing.T) {
	storetest.MarkExternalIdentities(t, openIdentityStore)
}

func TestDeactivateExternalIdentity(t *testing.T) {
	storetest.DeactivateExternalIdentity(t, openIdentityStore)
}

func TestExternalIdentity(t *testing.T) { storetest.ExternalIdentity(t, openIdentityStore) }
