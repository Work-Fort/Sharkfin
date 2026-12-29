// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestAttachmentStorage(t *testing.T) {
	storetest.AttachmentStorage(t, func(t *testing.T) domain.Store { return newTestStore(t) })
}
