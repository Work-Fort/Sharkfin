// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"database/sql"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// SavePolicyRevision persists a new policy revision and returns the stored row.
func (s *Store) SavePolicyRevision(policyJSON, updatedBy, note string) (*domain.PolicyRevision, error) {
	res, err := s.db.Exec(
		"INSERT INTO policy_revisions (policy_json, updated_by, note) VALUES (?, ?, ?)",
		policyJSON, updatedBy, note,
	)
	if err != nil {
		return nil, fmt.Errorf("save policy revision: %w", err)
	}
	version, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("policy revision last insert id: %w", err)
	}
	var rev domain.PolicyRevision
	err = s.db.QueryRow(
		"SELECT version, policy_json, updated_by, note, created_at FROM policy_revisions WHERE version = ?",
		version,
	).Scan(&rev.Version, &rev.PolicyJSON, &rev.UpdatedBy, &rev.Note, &rev.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("load saved policy revision: %w", err)
	}
	return &rev, nil
}

// GetLatestPolicyRevision returns the most recent stored policy revision, or (nil, nil) if empty.
func (s *Store) GetLatestPolicyRevision() (*domain.PolicyRevision, error) {
	var rev domain.PolicyRevision
	err := s.db.QueryRow(
		"SELECT version, policy_json, updated_by, note, created_at FROM policy_revisions ORDER BY version DESC LIMIT 1",
	).Scan(&rev.Version, &rev.PolicyJSON, &rev.UpdatedBy, &rev.Note, &rev.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get latest policy revision: %w", err)
	}
	return &rev, nil
}

// ListPolicyRevisions returns stored policy revisions newest-first.
func (s *Store) ListPolicyRevisions(limit int) ([]domain.PolicyRevision, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(
		"SELECT version, policy_json, updated_by, note, created_at FROM policy_revisions ORDER BY version DESC LIMIT ?",
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list policy revisions: %w", err)
	}
	defer rows.Close()

	var out []domain.PolicyRevision
	for rows.Next() {
		var rev domain.PolicyRevision
		if err := rows.Scan(&rev.Version, &rev.PolicyJSON, &rev.UpdatedBy, &rev.Note, &rev.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan policy revision: %w", err)
		}
		out = append(out, rev)
	}
	return out, rows.Err()
}
