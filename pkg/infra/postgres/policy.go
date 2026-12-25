// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"fmt"
	"math"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// SavePolicyRevision persists a new policy revision and returns the stored row.
func (s *Store) SavePolicyRevision(policyJSON, updatedBy, note string) (*domain.PolicyRevision, error) {
	rev := domain.PolicyRevision{
		PolicyJSON: policyJSON,
		UpdatedBy:  updatedBy,
		Note:       note,
	}
	err := s.db.QueryRow(
		"INSERT INTO policy_revisions (policy_json, updated_by, note) VALUES ($1, $2, $3) RETURNING version, created_at",
		policyJSON, updatedBy, note,
	).Scan(&rev.Version, &rev.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("save policy revision: %w", err)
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
		"SELECT version, policy_json, updated_by, note, created_at, rolled_back_from FROM policy_revisions WHERE version < $1::bigint ORDER BY version DESC LIMIT $2",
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
		"SELECT version, policy_json, updated_by, note, created_at, rolled_back_from FROM policy_revisions WHERE version = $1::bigint", version,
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
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("save policy revision: %w", err)
	}
	defer tx.Rollback()
	// Readers don't wait for this; other writers do.
	if _, err := tx.Exec("LOCK TABLE policy_revisions IN EXCLUSIVE MODE"); err != nil {
		return nil, fmt.Errorf("lock policy revisions: %w", err)
	}
	var latest int64
	if err := tx.QueryRow("SELECT COALESCE(MAX(version), 0) FROM policy_revisions").Scan(&latest); err != nil {
		return nil, fmt.Errorf("latest policy revision: %w", err)
	}
	if latest != r.Latest {
		return nil, domain.ErrPolicyRevisionStale
	}
	rev := domain.PolicyRevision{PolicyJSON: r.PolicyJSON, UpdatedBy: r.UpdatedBy, Note: r.Note, RolledBackFrom: r.RolledBackFrom}
	err = tx.QueryRow(
		"INSERT INTO policy_revisions (policy_json, updated_by, note, rolled_back_from) VALUES ($1, $2, $3, $4) RETURNING version, created_at",
		r.PolicyJSON, r.UpdatedBy, r.Note, r.RolledBackFrom,
	).Scan(&rev.Version, &rev.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("save policy revision: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("save policy revision: %w", err)
	}
	return &rev, nil
}
