// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestCredentialStates(t *testing.T) { storetest.CredentialStates(t, openIdentityStore) }
