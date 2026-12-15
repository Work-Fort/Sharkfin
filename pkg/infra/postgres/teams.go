// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// SaveTeamSnapshot replaces the saved Hive team directory.
func (s *Store) SaveTeamSnapshot(snap domain.TeamSnapshot) error {
	teams, err := json.Marshal(snap.Teams)
	if err != nil {
		return fmt.Errorf("encode team snapshot: %w", err)
	}
	if _, err := s.db.Exec(`
		INSERT INTO hive_team_snapshot (id, etag, teams_json, checked_at) VALUES (1, $1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET etag = excluded.etag, teams_json = excluded.teams_json, checked_at = excluded.checked_at
	`, snap.ETag, string(teams), snap.CheckedAt.UTC().Round(0)); err != nil {
		return fmt.Errorf("save team snapshot: %w", err)
	}
	return nil
}

// GetTeamSnapshot returns the saved Hive team directory, or nil, nil.
func (s *Store) GetTeamSnapshot() (*domain.TeamSnapshot, error) {
	var snap domain.TeamSnapshot
	var teams string
	err := s.db.QueryRow("SELECT etag, teams_json, checked_at FROM hive_team_snapshot WHERE id = 1").
		Scan(&snap.ETag, &teams, &snap.CheckedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get team snapshot: %w", err)
	}
	if err := json.Unmarshal([]byte(teams), &snap.Teams); err != nil {
		return nil, fmt.Errorf("decode team snapshot: %w", err)
	}
	return &snap, nil
}
