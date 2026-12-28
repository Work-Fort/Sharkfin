// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"testing"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestDeleteUnheldHandle(t *testing.T) { storetest.DeleteUnheldHandle(t, openIdentityStore) }
