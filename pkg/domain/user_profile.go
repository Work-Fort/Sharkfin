// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

// DefaultAutoAwayTimeout is how many seconds without input make a person away
// until an admin changes the policy.
const DefaultAutoAwayTimeout = 300

// MaxStatusTextRunes bounds the text of a status.
const MaxStatusTextRunes = 100

// ErrAvatarNotFound means that no user has this avatar now.
var ErrAvatarNotFound = errors.New("no such avatar")

// Avatar is one version of a user's avatar. The zero value is none.
type Avatar struct {
	Ref         string
	ContentType string
	Bytes       int64
}

// NewAvatarRef returns a reference for a new avatar.
func NewAvatarRef() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "av_" + hex.EncodeToString(b)
}

// ObjectKey is where the file is stored.
func (a Avatar) ObjectKey() string { return "avatars/" + a.Ref }

// UserStatus is a custom status. The zero value is none. At most one of Emoji
// and CustomEmojiID is set.
type UserStatus struct {
	Text          string
	Emoji         string
	CustomEmojiID string
	ExpiresAt     *time.Time
}

// At returns the status as it is at now: none once it has expired.
func (s UserStatus) At(now time.Time) UserStatus {
	if s.ExpiresAt != nil && !s.ExpiresAt.After(now) {
		return UserStatus{}
	}
	return s
}

// UserProfile is what a user has set about themselves. AppearOffline and
// AutoAwayTimeout are for the user only: never tell anyone else.
type UserProfile struct {
	IdentityID    string
	Username      string
	Avatar        Avatar
	Status        UserStatus
	AppearOffline bool
	// AutoAwayTimeout is in seconds: nil for the policy's default, 0 for never.
	AutoAwayTimeout *uint32
}

// AutoAwayPolicy is the Fort's rule for going away automatically.
type AutoAwayPolicy struct {
	DefaultTimeout uint32 // seconds; 0 is never
	Locked         bool   // the default applies to everyone
	UpdatedAt      *time.Time
}

// Effective returns the timeout in seconds that applies to someone with the
// given preference; 0 is never.
func (p AutoAwayPolicy) Effective(preference *uint32) uint32 {
	if p.Locked || preference == nil {
		return p.DefaultTimeout
	}
	return *preference
}

// UserProfileStore keeps avatars, statuses and auto-away settings.
type UserProfileStore interface {
	// GetUserProfile and GetUserProfileByUsername return an empty profile for a
	// user who has set nothing. The status may have expired: see UserStatus.At.
	GetUserProfile(identityID string) (UserProfile, error)
	GetUserProfileByUsername(username string) (UserProfile, error)
	// GetUserProfileByAvatar returns ErrAvatarNotFound for a ref nobody has now.
	GetUserProfileByAvatar(ref string) (UserProfile, error)
	// ListUserProfiles returns those of the users who have set something.
	ListUserProfiles() ([]UserProfile, error)
	// SetAvatar replaces the avatar, or removes it when a is empty, and returns
	// the one before.
	SetAvatar(identityID string, a Avatar) (old Avatar, err error)
	// SetUserStatus replaces the status. appearOffline stays as it is when nil.
	SetUserStatus(identityID string, s UserStatus, appearOffline *bool) error
	// ClearExpiredStatuses clears the statuses that have expired at now, but not
	// appearing offline, and returns whose they were.
	ClearExpiredStatuses(now time.Time) (usernames []string, err error)
	// SetAutoAwayPreference returns false, changing nothing, while the policy is
	// locked.
	SetAutoAwayPreference(identityID string, seconds *uint32) (bool, error)
	GetAutoAwayPolicy() (AutoAwayPolicy, error)
	// SetAutoAwayPolicy needs p.UpdatedAt.
	SetAutoAwayPolicy(p AutoAwayPolicy, byID string) error
}
