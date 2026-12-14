// SPDX-License-Identifier: Apache-2.0

package media

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	sigVersion  = "v1"
	sigPrefix   = sigVersion + "."
	minKeyBytes = 32

	// DispInline and DispAttachment are the accepted disposition values.
	DispInline     = "inline"
	DispAttachment = "attachment"
)

var (
	// ErrExpired means the URL's exp is in the past.
	ErrExpired = errors.New("media: signed URL expired")
	// ErrBadSignature covers any malformed, tampered, unknown-version or
	// wrong-key signature, and invalid signed parameters.
	ErrBadSignature = errors.New("media: bad signature")
	// ErrShortKey is returned by NewSigner for keys shorter than 32 bytes.
	ErrShortKey = errors.New("media: signing key must be at least 32 bytes")
)

// Signer mints and verifies short-lived media URLs. The active key signs;
// previous keys are accepted for verification only (key rotation).
type Signer struct {
	keys [][]byte // keys[0] is active
}

// NewSigner returns a Signer that signs with active and also verifies
// signatures made with any of previous. All keys must be >= 32 bytes.
func NewSigner(active []byte, previous ...[]byte) (*Signer, error) {
	s := &Signer{}
	for i, k := range append([][]byte{active}, previous...) {
		if len(k) < minKeyBytes {
			return nil, fmt.Errorf("key %d: %w", i, ErrShortKey)
		}
		s.keys = append(s.keys, append([]byte(nil), k...))
	}
	return s, nil
}

// Path returns the relative URL
// "/media/<attID>?exp=<unix>&disp=<inline|attachment>&sig=v1.<base64url>".
func (s *Signer) Path(attID string, exp time.Time, disp string) string {
	e := exp.Unix()
	mac := s.mac(s.keys[0], attID, e, disp)
	return "/media/" + attID +
		"?exp=" + strconv.FormatInt(e, 10) +
		"&disp=" + disp +
		"&sig=" + sigPrefix + base64.RawURLEncoding.EncodeToString(mac)
}

// Verify checks a signature produced by Path. It returns nil, ErrExpired or
// an error wrapping ErrBadSignature.
func (s *Signer) Verify(attID string, exp int64, disp, sig string, now time.Time) error {
	if !ValidAttachmentID(attID) {
		return fmt.Errorf("%w: invalid attachment id", ErrBadSignature)
	}
	if disp != DispInline && disp != DispAttachment {
		return fmt.Errorf("%w: invalid disposition", ErrBadSignature)
	}
	raw, ok := strings.CutPrefix(sig, sigPrefix)
	if !ok {
		return fmt.Errorf("%w: unsupported version", ErrBadSignature)
	}
	got, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(got) != sha256.Size {
		return fmt.Errorf("%w: malformed", ErrBadSignature)
	}
	matched := false
	for _, k := range s.keys {
		if hmac.Equal(got, s.mac(k, attID, exp, disp)) {
			matched = true
			break
		}
	}
	if !matched {
		return ErrBadSignature
	}
	if exp < now.Unix() {
		return ErrExpired
	}
	return nil
}

// mac computes HMAC-SHA256 over length-prefixed (version, attID, exp, disp).
func (s *Signer) mac(key []byte, attID string, exp int64, disp string) []byte {
	h := hmac.New(sha256.New, key)
	var n [4]byte
	for _, f := range []string{sigVersion, attID, strconv.FormatInt(exp, 10), disp} {
		binary.BigEndian.PutUint32(n[:], uint32(len(f))) //nolint:gosec // fields are short
		h.Write(n[:])
		h.Write([]byte(f))
	}
	return h.Sum(nil)
}

// NewAttachmentID returns "att_" followed by 32 lowercase hex characters.
func NewAttachmentID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("media: crypto/rand failed: " + err.Error())
	}
	return "att_" + hex.EncodeToString(b[:])
}

// ValidAttachmentID reports whether id matches ^att_[0-9a-f]{32}$.
func ValidAttachmentID(id string) bool {
	if len(id) != 36 || !strings.HasPrefix(id, "att_") {
		return false
	}
	for _, c := range id[4:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// GenerateKey returns 32 random bytes suitable for NewSigner.
func GenerateKey() ([]byte, error) {
	k := make([]byte, minKeyBytes)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	return k, nil
}
