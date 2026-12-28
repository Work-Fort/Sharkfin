// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// PushTransport is how a wake reaches a device.
type PushTransport string

const (
	// PushTransportRelay goes through the push relay (FCM, APNs).
	PushTransportRelay PushTransport = "relay"
	// PushTransportUnifiedPush goes directly to the device's own endpoint.
	PushTransportUnifiedPush PushTransport = "unifiedpush"
)

// MaxPushRegistrations is how many devices one identity can register.
const MaxPushRegistrations = 32

var (
	// ErrPushRegistrationNotFound is returned for a registration that doesn't
	// exist or may not be woken.
	ErrPushRegistrationNotFound = errors.New("push registration not found")
	// ErrPushStaleGeneration refuses to replace a registration by an older one.
	ErrPushStaleGeneration = errors.New("a newer generation of this push registration exists")
	// ErrTooManyPushRegistrations is returned above MaxPushRegistrations.
	ErrTooManyPushRegistrations = errors.New("too many push registrations")
	// ErrPushEndpointNotAllowed refuses a UnifiedPush endpoint. It never has
	// the endpoint in its text.
	ErrPushEndpointNotAllowed = errors.New("push endpoint not allowed")
)

// Secret is a credential that must not end up in a log or an answer: every way
// to print it shows a placeholder. Reveal returns the value.
type Secret string

const redacted = "[redacted]"

func (s Secret) String() string               { return redacted }
func (s Secret) GoString() string             { return redacted }
func (s Secret) LogValue() slog.Value         { return slog.StringValue(redacted) }
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// Reveal returns the credential itself.
func (s Secret) Reveal() string { return string(s) }

// PushSenderKey is the Ed25519 key with which this server proves to the push
// relay that a wake comes from it. It is used for nothing else.
type PushSenderKey struct {
	// ID is the RFC 7638 SHA-256 thumbprint of the public key.
	ID        string
	Seed      Secret // base64url of the 32-byte private seed
	CreatedAt time.Time
}

// NewPushSenderKey generates a key.
func NewPushSenderKey() (PushSenderKey, error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return PushSenderKey{}, fmt.Errorf("generate push sender key: %w", err)
	}
	k := PushSenderKey{
		Seed:      Secret(base64.RawURLEncoding.EncodeToString(private.Seed())),
		CreatedAt: time.Now().UTC().Truncate(time.Second),
	}
	k.ID, err = k.thumbprint()
	return k, err
}

// Private returns the private key.
func (k PushSenderKey) Private() (ed25519.PrivateKey, error) {
	seed, err := base64.RawURLEncoding.DecodeString(k.Seed.Reveal())
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the stored push sender key is damaged")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// PublicX returns the public key as the "x" member of its JWK.
func (k PushSenderKey) PublicX() (string, error) {
	private, err := k.Private()
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(private.Public().(ed25519.PublicKey)), nil
}

func (k PushSenderKey) thumbprint() (string, error) {
	x, err := k.PublicX()
	if err != nil {
		return "", err
	}
	// RFC 7638: the required members in lexical order, without spaces.
	sum := sha256.Sum256([]byte(`{"crv":"Ed25519","kty":"OKP","x":"` + x + `"}`))
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// PushRegistration is a device that an identity wants to be woken.
type PushRegistration struct {
	IdentityID string
	// ID is the relay's, or for UnifiedPush one that Sharkfin chose. It isn't
	// a secret.
	ID         string
	Generation uint32 // 0 for UnifiedPush
	Transport  PushTransport
	// Target is the wake token, or for UnifiedPush the endpoint URL.
	Target      Secret
	DeviceLabel string
	CreatedAt   time.Time
	ExpiresAt   *time.Time // nil: doesn't expire
	// SessionHash names the session that made the registration, which ends with
	// it. Empty when the device signed in with a provider token.
	SessionHash string
	// Groups are those of the login that made the registration. The policy
	// needs them to decide what the device may be woken for.
	Groups []string
}

// PushWake is one wake. It has nothing about the message that caused it.
type PushWake struct {
	High bool
	// IdempotencyKey is the same for every attempt of one wake.
	IdempotencyKey string
}

// PushSender makes one attempt to wake a device. Besides the errors below, any
// error is temporary. No error has the target in its text.
type PushSender interface {
	Wake(ctx context.Context, r PushRegistration, w PushWake) error
}

// PushEndpointChecker reports whether a UnifiedPush endpoint may be used, or
// an error that wraps ErrPushEndpointNotAllowed.
type PushEndpointChecker interface {
	CheckEndpoint(ctx context.Context, endpoint string) error
}

var (
	// ErrPushGone means that the device is definitively gone.
	ErrPushGone = errors.New("push: the device is gone")
	// ErrPushGrantRefused means that the relay no longer accepts the wake token.
	ErrPushGrantRefused = errors.New("push: the grant was refused")
	// ErrPushRejected means that trying this wake again is no use.
	ErrPushRejected = errors.New("push: the wake was rejected")
)

// PushRetryLaterError is a temporary failure for which the receiver said how
// long to wait.
type PushRetryLaterError struct {
	Status int
	After  time.Duration
}

func (e *PushRetryLaterError) Error() string {
	return fmt.Sprintf("push: status %d, retry after %s", e.Status, e.After)
}

// PushStore keeps the sender key and the registrations. Neither is part of the
// server settings or of a backup.
type PushStore interface {
	// PushSenderKey returns the sender key; the first call makes it.
	PushSenderKey() (PushSenderKey, error)
	// RotatePushSenderKey replaces the sender key and removes the relay
	// registrations, whose grants are bound to the old one. It returns how
	// many it removed.
	RotatePushSenderKey() (PushSenderKey, int64, error)

	// SavePushRegistration adds r, or replaces the identity's registration with
	// the same ID unless that has a newer generation (ErrPushStaleGeneration).
	// A suspended grant stays suspended as long as its target is the same. It
	// returns the stored registration.
	SavePushRegistration(r PushRegistration, now time.Time) (*PushRegistration, error)
	// ListPushRegistrations returns the identity's unexpired registrations,
	// oldest first.
	ListPushRegistrations(identityID string, now time.Time) ([]PushRegistration, error)
	// DeletePushRegistration does nothing when the identity has no such
	// registration.
	DeletePushRegistration(identityID, id string) error

	// ListPushTargets returns the registrations that may be woken of everyone
	// who is in the channel or mentioned in the message: not expired, not
	// suspended, and neither identity nor session ended.
	ListPushTargets(channelID, messageID int64, now time.Time) ([]PushRegistration, error)
	// GetPushTarget returns one registration by the rules of ListPushTargets,
	// or ErrPushRegistrationNotFound.
	GetPushTarget(identityID, id string, now time.Time) (*PushRegistration, error)
	// DeletePushGrant removes r only if its generation is still the stored one,
	// and reports whether it did.
	DeletePushGrant(r PushRegistration) (bool, error)
	// SuspendPushGrant stops wakes with r's target, if it is still the stored
	// one, and keeps the registration.
	SuspendPushGrant(r PushRegistration, now time.Time) error
	// PruneExpiredPushRegistrations removes what expired before now.
	PruneExpiredPushRegistrations(now time.Time) error
}
