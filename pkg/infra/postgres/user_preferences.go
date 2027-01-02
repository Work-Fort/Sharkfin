// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// GetUserPreferences implements domain.UserPreferenceStore.
func (s *Store) GetUserPreferences(identityID string) (domain.UserPreferences, error) {
	p := domain.DefaultUserPreferences()
	err := s.db.QueryRow("SELECT decisions_newest_first FROM user_preferences WHERE identity_id = $1", identityID).Scan(&p.DecisionsNewestFirst)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("get user preferences: %w", err)
	}
	return p, nil
}

// UpdateUserPreferences implements domain.UserPreferenceStore.
func (s *Store) UpdateUserPreferences(identityID string, patch domain.UserPreferencesPatch) (domain.UserPreferences, error) {
	if patch.Empty() {
		return s.GetUserPreferences(identityID)
	}
	var p domain.UserPreferences
	err := s.db.QueryRow(`INSERT INTO user_preferences (identity_id, decisions_newest_first, updated_at)
		VALUES ($1, COALESCE($2::boolean, $3::boolean), $4)
		ON CONFLICT (identity_id) DO UPDATE SET
			decisions_newest_first = COALESCE($2::boolean, user_preferences.decisions_newest_first),
			updated_at = excluded.updated_at
		RETURNING decisions_newest_first`,
		identityID, patch.DecisionsNewestFirst, domain.DefaultUserPreferences().DecisionsNewestFirst, time.Now().UTC()).
		Scan(&p.DecisionsNewestFirst)
	if err != nil {
		return p, fmt.Errorf("update user preferences: %w", err)
	}
	return p, nil
}
