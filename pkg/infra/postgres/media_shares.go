// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const mediaShareColumns = `id, attachment_id, channel_id, created_by, created_at, expires_at, revoked_at, revoked_by`

func scanMediaShare(r rowScanner) (*domain.MediaShareLink, error) {
	var (
		l         domain.MediaShareLink
		revokedAt sql.NullTime
		revokedBy sql.NullString
	)
	err := r.Scan(&l.Token, &l.AttachmentID, &l.ChannelID, &l.CreatedBy, &l.CreatedAt, &l.ExpiresAt, &revokedAt, &revokedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrMediaShareNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan share link: %w", err)
	}
	if revokedAt.Valid {
		l.RevokedAt = &revokedAt.Time
	}
	l.RevokedBy = revokedBy.String
	return &l, nil
}

const activeMediaShare = `SELECT ` + mediaShareColumns + ` FROM media_share_links
	WHERE attachment_id = $1 AND revoked_at IS NULL AND expires_at > $2 ORDER BY created_at DESC LIMIT 1`

// CreateMediaShareLink implements domain.MediaShareStore.
func (s *Store) CreateMediaShareLink(l domain.MediaShareLink, replace bool) (*domain.MediaShareLink, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	// Locks the attachment, so that two creates can't both find no active link.
	var attachmentID string
	err = tx.QueryRow(`SELECT id FROM attachments WHERE id = $1 AND channel_id = $2 AND status = 'attached' AND removed_at IS NULL FOR UPDATE`,
		l.AttachmentID, l.ChannelID).Scan(&attachmentID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrAttachmentUnavailable
	}
	if err != nil {
		return nil, fmt.Errorf("get shared attachment: %w", err)
	}

	existing, err := scanMediaShare(tx.QueryRow(activeMediaShare, l.AttachmentID, l.CreatedAt.UTC()))
	switch {
	case errors.Is(err, domain.ErrMediaShareNotFound):
		existing = nil
	case err != nil:
		return nil, err
	case !replace:
		return existing, domain.ErrMediaShareExists
	default:
		if _, err := tx.Exec(`UPDATE media_share_links SET revoked_at = $1, revoked_by = $2 WHERE id = $3`,
			l.CreatedAt.UTC(), l.CreatedBy, existing.Token); err != nil {
			return nil, fmt.Errorf("revoke replaced share link: %w", err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO media_share_links (id, attachment_id, channel_id, created_by, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		l.Token, l.AttachmentID, l.ChannelID, l.CreatedBy, l.CreatedAt.UTC(), l.ExpiresAt.UTC()); err != nil {
		return nil, fmt.Errorf("create share link: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return existing, nil
}

// ActiveMediaShareLink implements domain.MediaShareStore.
func (s *Store) ActiveMediaShareLink(attachmentID string, now time.Time) (*domain.MediaShareLink, error) {
	return scanMediaShare(s.db.QueryRow(activeMediaShare, attachmentID, now.UTC()))
}

// GetMediaShareLink implements domain.MediaShareStore.
func (s *Store) GetMediaShareLink(token string) (*domain.MediaShareLink, error) {
	return scanMediaShare(s.db.QueryRow(`SELECT `+mediaShareColumns+` FROM media_share_links WHERE id = $1`, token))
}

// RevokeMediaShareLink implements domain.MediaShareStore.
func (s *Store) RevokeMediaShareLink(attachmentID, revokedBy string, now time.Time) error {
	res, err := s.db.Exec(`UPDATE media_share_links SET revoked_at = $1, revoked_by = $2
		WHERE attachment_id = $3 AND revoked_at IS NULL AND expires_at > $4`,
		now.UTC(), revokedBy, attachmentID, now.UTC())
	if err != nil {
		return fmt.Errorf("revoke share link: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("revoke share link rows: %w", err)
	}
	if n == 0 {
		return domain.ErrMediaShareNotFound
	}
	return nil
}

// ListMediaShareLinks implements domain.MediaShareStore.
func (s *Store) ListMediaShareLinks() ([]domain.MediaShareLink, error) {
	rows, err := s.db.Query(`SELECT ` + mediaShareColumns + ` FROM media_share_links ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list share links: %w", err)
	}
	defer rows.Close()
	var out []domain.MediaShareLink
	for rows.Next() {
		l, err := scanMediaShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// ImportAttachment implements domain.BackupStore.
func (s *Store) ImportAttachment(a domain.Attachment) error {
	var attachedAt *time.Time
	if a.AttachedAt != nil {
		at := a.AttachedAt.UTC()
		attachedAt = &at
	}
	var removedAt *time.Time
	var reason string
	if a.Removal != nil {
		at := a.Removal.At.UTC()
		removedAt, reason = &at, a.Removal.Reason
	}
	_, err := s.db.Exec(`INSERT INTO attachments
		(id, uploader_identity_id, channel_id, message_id, position, backend, object_key, filename, content_type,
		 size_bytes, sha256, width, height, duration_ms, status, created_at, attached_at, removed_at, removal_reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, 'attached', $15, $16, $17, $18)`,
		a.ID, a.UploaderIdentityID, a.ChannelID, a.MessageID, a.Position, a.Backend, a.ObjectKey, a.Filename, a.ContentType,
		a.SizeBytes, a.SHA256, a.Width, a.Height, a.DurationMS, a.CreatedAt.UTC(), attachedAt, removedAt, reason)
	if err != nil {
		return fmt.Errorf("import attachment: %w", err)
	}
	return nil
}

// ImportMediaShareLink implements domain.BackupStore.
func (s *Store) ImportMediaShareLink(l domain.MediaShareLink) error {
	var revokedAt *time.Time
	if l.RevokedAt != nil {
		at := l.RevokedAt.UTC()
		revokedAt = &at
	}
	_, err := s.db.Exec(`INSERT INTO media_share_links (`+mediaShareColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))`,
		l.Token, l.AttachmentID, l.ChannelID, l.CreatedBy, l.CreatedAt.UTC(), l.ExpiresAt.UTC(), revokedAt, l.RevokedBy)
	if err != nil {
		return fmt.Errorf("import share link: %w", err)
	}
	return nil
}
