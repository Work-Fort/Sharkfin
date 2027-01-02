// SPDX-License-Identifier: Apache-2.0
package domain

// UserPreferences are what a user chose for themselves, on all their devices.
type UserPreferences struct {
	// DecisionsNewestFirst has the newest card first in the decisions inbox.
	DecisionsNewestFirst bool
}

// DefaultUserPreferences are those of a user who has saved none.
func DefaultUserPreferences() UserPreferences {
	return UserPreferences{DecisionsNewestFirst: true}
}

// UserPreferencesPatch changes the preferences that are set.
type UserPreferencesPatch struct {
	DecisionsNewestFirst *bool
}

// Empty reports whether the patch changes nothing.
func (p UserPreferencesPatch) Empty() bool { return p == UserPreferencesPatch{} }

// UserPreferenceStore keeps the users' preferences.
type UserPreferenceStore interface {
	// GetUserPreferences returns the defaults for a user who has saved none.
	GetUserPreferences(identityID string) (UserPreferences, error)
	// UpdateUserPreferences returns all preferences after the change.
	UpdateUserPreferences(identityID string, patch UserPreferencesPatch) (UserPreferences, error)
}
