// SPDX-License-Identifier: Apache-2.0
package domain

import "time"

// CredentialRef names what an open connection was authenticated with.
type CredentialRef struct {
	IdentityID string `json:"i"`
	// TokenHash is the hash of the session or API key; empty for a login that
	// Sharkfin doesn't store, such as a certificate or an OIDC token.
	TokenHash string `json:"t"`
}

// CredentialState is what the store knows about a CredentialRef now. The zero
// value is that of an unknown identity.
type CredentialState struct {
	IdentityActive bool // it exists and isn't deactivated
	// TokenActive and ExpiresAt are only set for a TokenHash. TokenActive says
	// that it exists and isn't revoked; it may still have expired.
	TokenActive bool
	ExpiresAt   time.Time
}

// Reasons a credential may no longer be used.
const (
	CredentialDeactivated = "identity deactivated"
	CredentialRevoked     = "credential revoked"
	CredentialExpired     = "credential expired"
)

// Refusal says why ref may no longer be used at now, or "".
func (s CredentialState) Refusal(ref CredentialRef, now time.Time) string {
	switch {
	case !s.IdentityActive:
		return CredentialDeactivated
	case ref.TokenHash == "":
		return ""
	case !s.TokenActive:
		return CredentialRevoked
	case !now.Before(s.ExpiresAt):
		return CredentialExpired
	}
	return ""
}
