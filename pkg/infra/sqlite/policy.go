// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"database/sql"
	"fmt"
	"math"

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
		"SELECT version, policy_json, updated_by, note, created_at, rolled_back_from FROM policy_revisions WHERE version = ?",
		version,
	).Scan(&rev.Version, &rev.PolicyJSON, &rev.UpdatedBy, &rev.Note, &rev.CreatedAt, &rev.RolledBackFrom)
	if err != nil {
		return nil, fmt.Errorf("load saved policy revision: %w", err)
	}
	return &rev, nil
}

// GetLatestPolicyRevision returns the most recent stored policy revision, or (nil, nil) if empty.
func (s *Store) GetLatestPolicyRevision() (*domain.PolicyRevision, error) {
	var rev domain.PolicyRevision
	err := s.db.QueryRow(
		"SELECT version, policy_json, updated_by, note, created_at, rolled_back_from FROM policy_revisions ORDER BY version DESC LIMIT 1",
	).Scan(&rev.Version, &rev.PolicyJSON, &rev.UpdatedBy, &rev.Note, &rev.CreatedAt, &rev.RolledBackFrom)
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
	return s.ListPolicyRevisionsBefore(0, limit)
}

// ListPolicyRevisionsBefore lists versions below before, newest first; 0
// starts at the latest.
func (s *Store) ListPolicyRevisionsBefore(before int64, limit int) ([]domain.PolicyRevision, error) {
	if limit <= 0 || limit > 201 {
		limit = 50 // callers ask for one more than their page of at most 200
	}
	if before <= 0 {
		before = math.MaxInt64
	}
	rows, err := s.db.Query(
		"SELECT version, policy_json, updated_by, note, created_at, rolled_back_from FROM policy_revisions WHERE version < ? ORDER BY version DESC LIMIT ?",
		before, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list policy revisions: %w", err)
	}
	defer rows.Close()

	var out []domain.PolicyRevision
	for rows.Next() {
		var rev domain.PolicyRevision
		if err := rows.Scan(&rev.Version, &rev.PolicyJSON, &rev.UpdatedBy, &rev.Note, &rev.CreatedAt, &rev.RolledBackFrom); err != nil {
			return nil, fmt.Errorf("scan policy revision: %w", err)
		}
		out = append(out, rev)
	}
	return out, rows.Err()
}

// GetPolicyRevision returns one revision, or nil, nil for an unknown version.
func (s *Store) GetPolicyRevision(version int64) (*domain.PolicyRevision, error) {
	var rev domain.PolicyRevision
	err := s.db.QueryRow(
		"SELECT version, policy_json, updated_by, note, created_at, rolled_back_from FROM policy_revisions WHERE version = ?", version,
	).Scan(&rev.Version, &rev.PolicyJSON, &rev.UpdatedBy, &rev.Note, &rev.CreatedAt, &rev.RolledBackFrom)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get policy revision: %w", err)
	}
	return &rev, nil
}

// SavePolicyRevisionAt saves a revision if r.Latest is still the latest.
func (s *Store) SavePolicyRevisionAt(r domain.NewPolicyRevision) (*domain.PolicyRevision, error) {
	res, err := s.db.Exec(
		`INSERT INTO policy_revisions (policy_json, updated_by, note, rolled_back_from)
		SELECT ?, ?, ?, ? WHERE (SELECT COALESCE(MAX(version), 0) FROM policy_revisions) = ?`,
		r.PolicyJSON, r.UpdatedBy, r.Note, r.RolledBackFrom, r.Latest,
	)
	if err != nil {
		return nil, fmt.Errorf("save policy revision: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("save policy revision: %w", err)
	}
	if n == 0 {
		return nil, domain.ErrPolicyRevisionStale
	}
	version, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("policy revision last insert id: %w", err)
	}
	return s.GetPolicyRevision(version)
}
