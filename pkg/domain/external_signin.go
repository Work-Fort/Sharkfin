// SPDX-License-Identifier: Apache-2.0
package domain

import "errors"

var (
	// ErrExternalIdentityNotFound means that no identity belongs to an issuer
	// and subject. That doesn't prove that one was removed.
	ErrExternalIdentityNotFound = errors.New("no identity for this issuer and subject")
	// ErrExternalIdentityAmbiguous means that the stored sign-ins don't prove
	// that an identity belongs to exactly one issuer and subject.
	ErrExternalIdentityAmbiguous = errors.New("the recorded sign-ins do not link this issuer and subject to exactly one identity")
	// ErrNotExternalUser refuses a target that isn't an ordinary external person.
	ErrNotExternalUser = errors.New("not an ordinary external user")
)

// ExternalSignIn records that the verified issuer and subject of an additional
// OIDC issuer signed in as an identity, which had AuthID then. An auth ID alone
// doesn't tell the issuer: its prefix is configuration, which can change and be
// used again for another issuer.
type ExternalSignIn struct {
	IdentityID string
	AuthID     string
	Issuer     string // the exact "iss"
	Subject    string // the exact "sub"
}

// CheckExternalUser returns ErrNotExternalUser unless i is an ordinary external
// person.
func (i *Identity) CheckExternalUser() error {
	if !i.External || i.Type != IdentityTypeUser || i.Role != RoleUser {
		return ErrNotExternalUser
	}
	return nil
}

// CheckExternalSignIns returns nil when want is the only sign-in among related:
// all that share its identity, its auth ID, or its issuer and subject.
func CheckExternalSignIns(want ExternalSignIn, related []ExternalSignIn) error {
	if len(related) == 0 {
		return ErrExternalIdentityAmbiguous
	}
	for _, r := range related {
		if r != want {
			return ErrExternalIdentityAmbiguous
		}
	}
	return nil
}
