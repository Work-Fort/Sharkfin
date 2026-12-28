// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func (s *Store) CreateMentionGroup(slug string, createdByID string) (int64, error) {
	return s.CreateMentionGroupWithMode(slug, createdByID, domain.MentionGroupModeBroadcast)
}

func (s *Store) CreateMentionGroupWithMode(slug, createdByID, mode string) (int64, error) {
	var id int64
	err := s.db.QueryRow(
		"INSERT INTO mention_groups (slug, created_by, mode) VALUES ($1, $2, $3) RETURNING id",
		slug, createdByID, mode,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("create mention group: %w", err)
	}
	return id, nil
}

func (s *Store) DeleteMentionGroup(id int64) error {
	res, err := s.db.Exec("DELETE FROM mention_groups WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete mention group: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("mention group not found: %d", id)
	}
	return nil
}

func (s *Store) GetMentionGroup(slug string) (*domain.MentionGroup, error) {
	var g domain.MentionGroup
	err := s.db.QueryRow(
		`SELECT mg.id, mg.slug, mg.mode, i.username, mg.created_at, COALESCE(lh.username, ''), mg.claim_seq
		 FROM mention_groups mg
		 JOIN identities i ON mg.created_by = i.id
		 LEFT JOIN identities lh ON mg.last_holder_id = lh.id
		 WHERE mg.slug = $1`,
		slug,
	).Scan(&g.ID, &g.Slug, &g.Mode, &g.CreatedBy, &g.CreatedAt, &g.LastHolder, &g.ClaimSeq)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("mention group not found: %s", slug)
	}
	if err != nil {
		return nil, fmt.Errorf("get mention group: %w", err)
	}

	members, err := s.GetMentionGroupMembers(g.ID)
	if err != nil {
		return nil, err
	}
	g.Members = members
	return &g, nil
}

func (s *Store) ListMentionGroups() ([]domain.MentionGroup, error) {
	rows, err := s.db.Query(
		"SELECT mg.id, mg.slug, mg.mode, i.username, mg.created_at FROM mention_groups mg JOIN identities i ON mg.created_by = i.id ORDER BY mg.slug",
	)
	if err != nil {
		return nil, fmt.Errorf("list mention groups: %w", err)
	}
	defer rows.Close()

	// Collect all groups first, then close rows before fetching members.
	var groups []domain.MentionGroup
	for rows.Next() {
		var g domain.MentionGroup
		if err := rows.Scan(&g.ID, &g.Slug, &g.Mode, &g.CreatedBy, &g.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan mention group: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Now fetch members for each group (rows are closed).
	for i := range groups {
		members, err := s.GetMentionGroupMembers(groups[i].ID)
		if err != nil {
			return nil, err
		}
		groups[i].Members = members
	}
	return groups, nil
}

func (s *Store) AddMentionGroupMember(groupID int64, identityID string) error {
	_, err := s.db.Exec(
		"INSERT INTO mention_group_members (group_id, identity_id) VALUES ($1, $2) ON CONFLICT DO NOTHING",
		groupID, identityID,
	)
	if err != nil {
		return fmt.Errorf("add mention group member: %w", err)
	}
	return nil
}

func (s *Store) RemoveMentionGroupMember(groupID int64, identityID string) error {
	_, err := s.db.Exec(
		"DELETE FROM mention_group_members WHERE group_id = $1 AND identity_id = $2",
		groupID, identityID,
	)
	if err != nil {
		return fmt.Errorf("remove mention group member: %w", err)
	}
	return nil
}

func (s *Store) GetMentionGroupMembers(groupID int64) ([]string, error) {
	rows, err := s.db.Query(
		"SELECT i.username FROM mention_group_members mgm JOIN identities i ON mgm.identity_id = i.id WHERE mgm.group_id = $1 ORDER BY i.username",
		groupID,
	)
	if err != nil {
		return nil, fmt.Errorf("get mention group members: %w", err)
	}
	defer rows.Close()

	var members []string
	for rows.Next() {
		var username string
		if err := rows.Scan(&username); err != nil {
			return nil, fmt.Errorf("scan member: %w", err)
		}
		members = append(members, username)
	}
	return members, rows.Err()
}

func (s *Store) ExpandMentionGroups(slugs []string) (map[string][]string, error) {
	if len(slugs) == 0 {
		return nil, nil
	}

	placeholders := make([]string, len(slugs))
	args := make([]interface{}, len(slugs))
	for i, slug := range slugs {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = slug
	}

	rows, err := s.db.Query(
		fmt.Sprintf(
			"SELECT mg.slug, mgm.identity_id FROM mention_groups mg JOIN mention_group_members mgm ON mg.id = mgm.group_id WHERE mg.slug IN (%s)",
			strings.Join(placeholders, ","),
		),
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("expand mention groups: %w", err)
	}
	defer rows.Close()

	result := make(map[string][]string)
	for rows.Next() {
		var slug string
		var identityID string
		if err := rows.Scan(&slug, &identityID); err != nil {
			return nil, fmt.Errorf("scan expansion: %w", err)
		}
		result[slug] = append(result[slug], identityID)
	}
	return result, rows.Err()
}

// ClaimHandle makes identityID the sole holder of the exclusive handle slug,
// creating the handle if it does not exist. It returns the previous holder's
// username and whether the holder changed. For an unheld handle the previous
// holder is whoever held it before the last release ("" if never held).
// Re-claiming a handle the caller already holds is a no-op (changed == false).
func (s *Store) ClaimHandle(slug, identityID string) (string, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", false, fmt.Errorf("claim handle: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// The no-op update locks an existing row in the same statement, so that a
	// concurrent DeleteUnheldHandle can't remove it before the claim is done.
	var groupID int64
	var mode string
	if err := tx.QueryRow(
		`INSERT INTO mention_groups (slug, created_by, mode) VALUES ($1, $2, $3)
		 ON CONFLICT (slug) DO UPDATE SET slug = EXCLUDED.slug
		 RETURNING id, mode`,
		slug, identityID, domain.MentionGroupModeExclusive,
	).Scan(&groupID, &mode); err != nil {
		return "", false, fmt.Errorf("claim handle: %w", err)
	}
	if mode != domain.MentionGroupModeExclusive {
		return "", false, domain.ErrMentionGroupNotExclusive
	}

	// Also on a same-holder re-claim, so that it beats a concurrent failover.
	if _, err := tx.Exec("UPDATE mention_groups SET claim_seq = claim_seq + 1 WHERE id = $1", groupID); err != nil {
		return "", false, fmt.Errorf("claim handle: %w", err)
	}

	var prevID, prevName string
	err = tx.QueryRow(
		"SELECT i.id, i.username FROM mention_group_members mgm JOIN identities i ON mgm.identity_id = i.id WHERE mgm.group_id = $1 ORDER BY i.username LIMIT 1",
		groupID,
	).Scan(&prevID, &prevName)
	switch {
	case err == sql.ErrNoRows:
		// Unheld: report the holder from before the last release, so a
		// release-then-reclaim by the same identity reads as no handoff.
		var lastName sql.NullString
		if err := tx.QueryRow(
			"SELECT i.username FROM mention_groups mg LEFT JOIN identities i ON mg.last_holder_id = i.id WHERE mg.id = $1",
			groupID,
		).Scan(&lastName); err != nil && err != sql.ErrNoRows {
			return "", false, fmt.Errorf("claim handle: %w", err)
		}
		prevName = lastName.String
	case err != nil:
		return "", false, fmt.Errorf("claim handle: %w", err)
	case prevID == identityID:
		if err := tx.Commit(); err != nil {
			return "", false, fmt.Errorf("claim handle: %w", err)
		}
		return prevName, false, nil
	}
	if _, err := tx.Exec("DELETE FROM mention_group_members WHERE group_id = $1", groupID); err != nil {
		return "", false, fmt.Errorf("claim handle: %w", err)
	}
	if _, err := tx.Exec("INSERT INTO mention_group_members (group_id, identity_id) VALUES ($1, $2)", groupID, identityID); err != nil {
		return "", false, fmt.Errorf("claim handle: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", false, fmt.Errorf("claim handle: %w", err)
	}
	return prevName, true, nil
}

// ReleaseHandle clears the holder of the exclusive handle slug, remembers it as
// the last holder, and returns its username ("" when it was already unheld).
func (s *Store) ReleaseHandle(slug string) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", fmt.Errorf("release handle: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var groupID int64
	var mode string
	err = tx.QueryRow("SELECT id, mode FROM mention_groups WHERE slug = $1 FOR UPDATE", slug).Scan(&groupID, &mode)
	if err == sql.ErrNoRows {
		return "", fmt.Errorf("mention group not found: %s", slug)
	}
	if err != nil {
		return "", fmt.Errorf("release handle: %w", err)
	}
	if mode != domain.MentionGroupModeExclusive {
		return "", domain.ErrMentionGroupNotExclusive
	}
	if _, err := tx.Exec("UPDATE mention_groups SET claim_seq = claim_seq + 1 WHERE id = $1", groupID); err != nil {
		return "", fmt.Errorf("release handle: %w", err)
	}
	var prevName string
	err = tx.QueryRow(
		"SELECT i.username FROM mention_group_members mgm JOIN identities i ON mgm.identity_id = i.id WHERE mgm.group_id = $1 ORDER BY i.username LIMIT 1",
		groupID,
	).Scan(&prevName)
	if err != nil && err != sql.ErrNoRows {
		return "", fmt.Errorf("release handle: %w", err)
	}
	if _, err := tx.Exec("DELETE FROM mention_group_members WHERE group_id = $1", groupID); err != nil {
		return "", fmt.Errorf("release handle: %w", err)
	}
	if prevName != "" {
		if _, err := tx.Exec(
			"UPDATE mention_groups SET last_holder_id = (SELECT id FROM identities WHERE username = $1) WHERE id = $2",
			prevName, groupID,
		); err != nil {
			return "", fmt.Errorf("release handle: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("release handle: %w", err)
	}
	return prevName, nil
}

// DeleteUnheldHandle deletes the exclusive handle slug if nobody holds it, and
// returns its last holder's username ("" if never held).
// The row lock keeps claims out until the handle is gone.
func (s *Store) DeleteUnheldHandle(slug string) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", fmt.Errorf("delete handle: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var groupID int64
	var mode, lastHolder string
	err = tx.QueryRow(
		`SELECT mg.id, mg.mode, COALESCE(lh.username, '')
		 FROM mention_groups mg
		 LEFT JOIN identities lh ON mg.last_holder_id = lh.id
		 WHERE mg.slug = $1 FOR UPDATE OF mg`,
		slug,
	).Scan(&groupID, &mode, &lastHolder)
	if err == sql.ErrNoRows {
		return "", domain.ErrHandleNotFound
	}
	if err != nil {
		return "", fmt.Errorf("delete handle: %w", err)
	}
	if mode != domain.MentionGroupModeExclusive {
		return "", domain.ErrMentionGroupNotExclusive
	}
	var held bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM mention_group_members WHERE group_id = $1)", groupID).Scan(&held); err != nil {
		return "", fmt.Errorf("delete handle: %w", err)
	}
	if held {
		return "", domain.ErrHandleHeld
	}
	if _, err := tx.Exec("DELETE FROM mention_groups WHERE id = $1", groupID); err != nil {
		return "", fmt.Errorf("delete handle: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("delete handle: %w", err)
	}
	return lastHolder, nil
}

// ReassignHandle makes identityID the holder of an exclusive handle, or
// releases it when identityID is "". It changes nothing and returns false if
// the handle was claimed, released or reassigned since claimSeq was read.
func (s *Store) ReassignHandle(groupID, claimSeq int64, identityID string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, fmt.Errorf("reassign handle: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(
		`UPDATE mention_groups SET
			claim_seq = claim_seq + 1,
			last_holder_id = COALESCE((SELECT identity_id FROM mention_group_members WHERE group_id = $1 LIMIT 1), last_holder_id)
		 WHERE id = $1 AND claim_seq = $2 AND mode = $3`,
		groupID, claimSeq, domain.MentionGroupModeExclusive,
	)
	if err != nil {
		return false, fmt.Errorf("reassign handle: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("reassign handle: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	if _, err := tx.Exec("DELETE FROM mention_group_members WHERE group_id = $1", groupID); err != nil {
		return false, fmt.Errorf("reassign handle: %w", err)
	}
	if identityID != "" {
		if _, err := tx.Exec("INSERT INTO mention_group_members (group_id, identity_id) VALUES ($1, $2)", groupID, identityID); err != nil {
			return false, fmt.Errorf("reassign handle: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("reassign handle: %w", err)
	}
	return true, nil
}

// ListHeldHandles returns the slugs of the exclusive handles identityID holds.
func (s *Store) ListHeldHandles(identityID string) ([]string, error) {
	rows, err := s.db.Query(
		"SELECT mg.slug FROM mention_groups mg JOIN mention_group_members mgm ON mgm.group_id = mg.id WHERE mgm.identity_id = $1 AND mg.mode = 'exclusive' ORDER BY mg.slug",
		identityID,
	)
	if err != nil {
		return nil, fmt.Errorf("list held handles: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			return nil, fmt.Errorf("scan held handle: %w", err)
		}
		out = append(out, slug)
	}
	return out, rows.Err()
}
