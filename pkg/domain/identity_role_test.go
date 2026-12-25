// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRoleForIdentityType(t *testing.T) {
	for typ, want := range map[string]string{
		"agent":       RoleAgent,
		"service":     RoleBot,
		"user":        RoleUser,
		"":            RoleUser,
		"id-token":    RoleUser,
		"admin":       RoleUser,
		"super_admin": RoleUser,
		"resolver":    RoleUser, // a custom role's name is no type either
	} {
		require.Equal(t, want, RoleForIdentityType(typ), "%q", typ)
	}
}
