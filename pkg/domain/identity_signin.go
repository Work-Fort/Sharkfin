// SPDX-License-Identifier: Apache-2.0
package domain

import "strings"

// Prefixes of the auth IDs Sharkfin assigns itself. Identity providers may not
// assert them.
const (
	AuthIDPrefixKey     = "key:"
	AuthIDPrefixMTLS    = "mtls:"
	AuthIDPrefixService = "service:"
)

// Identities the server posts as.
const (
	AlertmanagerUsername = "alertmanager"
	AlertmanagerAuthID   = AuthIDPrefixService + "alertmanager"
	HandlesBotUsername   = "sharkfin-bot"
	HandlesBotAuthID     = AuthIDPrefixService + "sharkfin-handles"
)

// SystemAuthID returns the auth ID of a server-owned identity, or "".
func SystemAuthID(username string) string {
	switch username {
	case AlertmanagerUsername:
		return AlertmanagerAuthID
	case HandlesBotUsername:
		return HandlesBotAuthID
	}
	return ""
}

// IsReservedAuthID reports whether only Sharkfin itself may assign authID.
func IsReservedAuthID(authID string) bool {
	return strings.HasPrefix(authID, AuthIDPrefixKey) ||
		strings.HasPrefix(authID, AuthIDPrefixMTLS) ||
		strings.HasPrefix(authID, AuthIDPrefixService)
}

// OtherAgentAuthID returns the certificate auth ID for username's key auth ID
// and the reverse. It returns "" when authID is neither.
func OtherAgentAuthID(authID, username string) string {
	switch authID {
	case AuthIDPrefixKey + username:
		return AuthIDPrefixMTLS + username
	case AuthIDPrefixMTLS + username:
		return AuthIDPrefixKey + username
	}
	return ""
}

// AllowsSignIn reports whether a sign-in with authID may use this identity: it
// is the stored one, or the key and certificate of the same agent.
func (i *Identity) AllowsSignIn(authID string) bool {
	if i.AuthID == authID {
		return true
	}
	return i.Type != IdentityTypeUser && i.AuthID != "" && i.AuthID == OtherAgentAuthID(authID, i.Username)
}

// SignInProblem explains why the identity's usual sign-in would be refused, or
// returns "".
func (i *Identity) SignInProblem() string {
	if want := SystemAuthID(i.Username); want != "" {
		if i.AuthID != want {
			return "posts by the server's own " + i.Username + " identity are refused"
		}
		return ""
	}
	if i.Type == IdentityTypeUser {
		if strings.HasPrefix(i.AuthID, AuthIDPrefixKey) || strings.HasPrefix(i.AuthID, AuthIDPrefixMTLS) {
			return "sign-in through the identity provider is refused"
		}
		return ""
	}
	if OtherAgentAuthID(i.AuthID, i.Username) == "" {
		return "sign-in by certificate is refused"
	}
	return ""
}

// AuthIDKind names the kind of sign-in an auth ID came from.
func AuthIDKind(authID string) string {
	switch {
	case authID == "":
		return "none"
	case strings.HasPrefix(authID, AuthIDPrefixKey):
		return "key"
	case strings.HasPrefix(authID, AuthIDPrefixMTLS):
		return "certificate"
	case strings.HasPrefix(authID, AuthIDPrefixService):
		return "server"
	}
	return "subject"
}
