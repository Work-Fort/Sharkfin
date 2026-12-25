// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"context"
	"fmt"

	passport "github.com/Work-Fort/Passport/go/service-auth"
	passportapikey "github.com/Work-Fort/Passport/go/service-auth/apikey"
	passportjwt "github.com/Work-Fort/Passport/go/service-auth/jwt"
)

// Auth methods of identities verified by Passport.
const (
	AuthMethodPassportJWT    = "passport-jwt"
	AuthMethodPassportAPIKey = "passport-apikey"
)

type passportValidatorAdapter struct {
	inner      passport.Validator
	authMethod string
}

func (a passportValidatorAdapter) Validate(ctx context.Context, token string) (Identity, error) {
	id, err := a.inner.Validate(ctx, token)
	if err != nil {
		return Identity{}, err
	}
	return Identity{
		ID:          id.ID,
		Username:    id.Username,
		Name:        id.Name,
		DisplayName: id.DisplayName,
		Type:        normalizeIdentityType(id.Type),
		AuthMethod:  a.authMethod,
		Person:      a.authMethod == AuthMethodPassportJWT && isUserClaim(id.Type),
	}, nil
}

// NewPassportValidators builds legacy JWT and API-key validators pointing at a
// Passport server URL. Returns a closer for the background JWKS refresher.
func NewPassportValidators(ctx context.Context, passportURL string) (jwtV Validator, apiKeyV Validator, closer interface{ Close() }, err error) {
	opts := passport.DefaultOptions(passportURL)
	pjwt, err := passportjwt.New(ctx, opts.JWKSURL, opts.JWKSRefreshInterval)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("init JWT validator: %w", err)
	}
	pak := passportapikey.New(opts.VerifyAPIKeyURL, opts.APIKeyCacheTTL)
	return passportValidatorAdapter{inner: pjwt, authMethod: AuthMethodPassportJWT},
		passportValidatorAdapter{inner: pak, authMethod: AuthMethodPassportAPIKey},
		pjwt,
		nil
}
