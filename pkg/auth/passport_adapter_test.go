// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"context"
	"testing"

	passport "github.com/Work-Fort/Passport/go/service-auth"
	"github.com/stretchr/testify/require"
)

type fakePassport struct{ typ string }

func (f fakePassport) Validate(context.Context, string) (passport.Identity, error) {
	return passport.Identity{ID: "sub-1", Username: "mallory", Type: f.typ}, nil
}

func TestPassportAdapterClampsType(t *testing.T) {
	for _, method := range []string{AuthMethodPassportJWT, AuthMethodPassportAPIKey} {
		for raw, want := range map[string]string{
			"admin":       TypeUser,
			"super_admin": TypeUser,
			"Admin":       TypeUser,
			"id-token":    TypeUser,
			"":            TypeUser,
			"user":        TypeUser,
			"agent":       TypeAgent,
			"service":     TypeService,
			"bot":         TypeService,
		} {
			id, err := passportValidatorAdapter{inner: fakePassport{raw}, authMethod: method}.Validate(t.Context(), "tok")
			require.NoError(t, err)
			require.Equal(t, want, id.Type, "%s %q", method, raw)
			// A clamped type is only a default: it doesn't show a person.
			require.Equal(t, method == AuthMethodPassportJWT && raw == "user", id.Person, "%s %q", method, raw)
		}
	}
}
