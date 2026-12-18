// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"fmt"
)

// Per-identity notification modes for a client surface (desktop or mobile).
// They filter what /notifications/subscribe delivers on top of the
// per-channel notify level.
const (
	// NotifyModeAll delivers everything the per-channel levels allow.
	NotifyModeAll = "all"
	// NotifyModeStarredMentions delivers DMs, @mentions, alerts, and regular
	// messages in starred channels only.
	NotifyModeStarredMentions = "starred_mentions"
	// NotifyModeMentions delivers DMs, @mentions, and alerts only.
	NotifyModeMentions = "mentions"
	// NotifyModeNone delivers nothing (paused).
	NotifyModeNone = "none"
)

// Notification surfaces selected with ?surface= on /notifications/subscribe.
const (
	NotifySurfaceDesktop = "desktop"
	NotifySurfaceMobile  = "mobile"
)

// ErrInvalidNotificationMode is returned for an unknown notification mode.
var ErrInvalidNotificationMode = errors.New("invalid notification mode")

// ValidNotificationMode reports whether mode is all, starred_mentions,
// mentions, or none.
func ValidNotificationMode(mode string) bool {
	switch mode {
	case NotifyModeAll, NotifyModeStarredMentions, NotifyModeMentions, NotifyModeNone:
		return true
	default:
		return false
	}
}

// NotificationPreferences are an identity's notification modes per surface.
type NotificationPreferences struct {
	DesktopMode string `json:"desktop_mode"`
	MobileMode  string `json:"mobile_mode"`
}

// DefaultNotificationPreferences are used when an identity stored none.
func DefaultNotificationPreferences() NotificationPreferences {
	return NotificationPreferences{DesktopMode: NotifyModeAll, MobileMode: NotifyModeStarredMentions}
}

// Validate returns ErrInvalidNotificationMode unless both modes are valid.
func (p NotificationPreferences) Validate() error {
	if !ValidNotificationMode(p.DesktopMode) {
		return fmt.Errorf("%w: desktop_mode %q (want all, starred_mentions, mentions or none)", ErrInvalidNotificationMode, p.DesktopMode)
	}
	if !ValidNotificationMode(p.MobileMode) {
		return fmt.Errorf("%w: mobile_mode %q (want all, starred_mentions, mentions or none)", ErrInvalidNotificationMode, p.MobileMode)
	}
	return nil
}

// ModeFor returns the mode for surface (mobile, else desktop).
func (p NotificationPreferences) ModeFor(surface string) string {
	if surface == NotifySurfaceMobile {
		return p.MobileMode
	}
	return p.DesktopMode
}

// NotificationPreferenceStore persists per-identity notification modes.
type NotificationPreferenceStore interface {
	// GetNotificationPreferences returns the defaults when none are stored.
	GetNotificationPreferences(identityID string) (NotificationPreferences, error)
	// SetNotificationPreferences validates both modes and upserts them.
	SetNotificationPreferences(identityID string, prefs NotificationPreferences) error
}
