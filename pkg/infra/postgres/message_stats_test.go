// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestMessageStats(t *testing.T) { storetest.MessageStats(t, openIdentityStore) }
