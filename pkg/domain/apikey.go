// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"time"
)

var (
	ErrAPIKeyNotFound         = errors.New("api key not found")
	ErrSeedAlreadyInitialized = errors.New("already initialized")
)

// NoExpiry is stored as the expiry of keys that never expire.
var NoExpiry = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// KeyNeverUsed is stored as last_used_at until a key is first used.
var KeyNeverUsed = time.Unix(0, 0).UTC()

// APIKey is an individually revocable, hashed agent or service key.
type APIKey struct {
	ID         string
	TokenHash  string
	IdentityID string
	Principal  string // username of the identity; filled on reads
	Name       string
	KeyPrefix  string
	Scopes     []string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt time.Time
	RevokedAt  *time.Time
}

// SeedIdentity is one principal created by a local-mode seed.
type SeedIdentity struct {
	AuthID      string
	Username    string
	DisplayName string
	Type        string
	Role        string
	// ClaimAuthID rebinds an identity already holding Username to AuthID.
	ClaimAuthID bool
	// Keys have IdentityID filled in during import.
	Keys []APIKey
}

// SeedImport is everything a local-mode seed writes to the database.
type SeedImport struct {
	Identities []SeedIdentity
	// Channels are public channels created if absent; every seeded identity
	// joins each of them. Like everything else in the seed, membership is
	// written only on the first import.
	Channels   []string
	Settings   map[string]string
	PolicyJSON string
	UpdatedBy  string
	Note       string
}

// Settings written only by the local-mode seed importer, used when the
// corresponding flags are unset.
const (
	LocalOIDCSettingPrefix   = "local_oidc_"
	SettingLocalOIDCIssuer   = LocalOIDCSettingPrefix + "issuer"
	SettingLocalOIDCJWKSURL  = LocalOIDCSettingPrefix + "jwks_url"
	SettingLocalOIDCAudience = LocalOIDCSettingPrefix + "audience"
)
