// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const attachmentColumns = `id, uploader_identity_id, channel_id, message_id, position, backend, object_key,
	filename, content_type, size_bytes, sha256, width, height, duration_ms, status, created_at, attached_at,
	removed_at, removal_reason`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAttachment(r rowScanner) (domain.Attachment, error) {
	var (
		a          domain.Attachment
		msgID      sql.NullInt64
		width      sql.NullInt64
		height     sql.NullInt64
		duration   sql.NullInt64
		attachedAt sql.NullTime
		removedAt  sql.NullTime
		reason     string
	)
	if err := r.Scan(&a.ID, &a.UploaderIdentityID, &a.ChannelID, &msgID, &a.Position, &a.Backend, &a.ObjectKey,
		&a.Filename, &a.ContentType, &a.SizeBytes, &a.SHA256, &width, &height, &duration, &a.Status,
		&a.CreatedAt, &attachedAt, &removedAt, &reason); err != nil {
		return a, err
	}
	if msgID.Valid {
		v := msgID.Int64
		a.MessageID = &v
	}
	if width.Valid {
		v := int(width.Int64)
		a.Width = &v
	}
	if height.Valid {
		v := int(height.Int64)
		a.Height = &v
	}
	if duration.Valid {
		v := duration.Int64
		a.DurationMS = &v
	}
	if attachedAt.Valid {
		v := attachedAt.Time
		a.AttachedAt = &v
	}
	if removedAt.Valid {
		a.Status = domain.AttachmentRemoved
		a.Removal = &domain.AttachmentRemoval{At: removedAt.Time.UTC(), Reason: reason}
	}
	return a, nil
}

// CreateAttachment inserts a pending attachment row.
func (s *Store) CreateAttachment(a *domain.Attachment) error {
	return createAttachment(context.Background(), s.db, a)
}

func createAttachment(ctx context.Context, db execer, a *domain.Attachment) error {
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	a.Status = domain.AttachmentPending
	_, err := db.ExecContext(ctx, `INSERT INTO attachments
		(id, uploader_identity_id, channel_id, backend, object_key, filename, content_type, size_bytes, sha256,
		 width, height, duration_ms, status, created_at, poster_bytes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, 0)`,
		a.ID, a.UploaderIdentityID, a.ChannelID, a.Backend, a.ObjectKey, a.Filename, a.ContentType, a.SizeBytes,
		a.SHA256, a.Width, a.Height, a.DurationMS, a.Status, a.CreatedAt.UTC())
	if err != nil {
		return fmt.Errorf("create attachment: %w", channelUseError(err))
	}
	return nil
}

// GetAttachment returns one attachment by id.
func (s *Store) GetAttachment(id string) (*domain.Attachment, error) {
	a, err := scanAttachment(s.db.QueryRow(`SELECT `+attachmentColumns+` FROM attachments WHERE id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrAttachmentUnavailable
	}
	if err != nil {
		return nil, fmt.Errorf("get attachment: %w", err)
	}
	return &a, nil
}

// GetAttachments returns the attachments that exist among ids.
func (s *Store) GetAttachments(ids []string) ([]domain.Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, len(ids))
	ph := make([]string, len(ids))
	for i, id := range ids {
		args[i] = id
		ph[i] = fmt.Sprintf("$%d", i+1)
	}
	rows, err := s.db.Query(`SELECT `+attachmentColumns+` FROM attachments WHERE id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("get attachments: %w", err)
	}
	defer rows.Close()
	var out []domain.Attachment
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan attachment: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DeletePendingAttachment removes an uploader-owned pending attachment.
func (s *Store) DeletePendingAttachment(id, uploaderID string, channelID int64) (*domain.Attachment, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	a, err := scanAttachment(tx.QueryRow(`SELECT `+attachmentColumns+` FROM attachments
		WHERE id = $1 AND status = 'pending' AND uploader_identity_id = $2 AND channel_id = $3`, id, uploaderID, channelID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrAttachmentUnavailable
	}
	if err != nil {
		return nil, fmt.Errorf("get pending attachment: %w", err)
	}
	res, err := tx.Exec(`DELETE FROM attachments WHERE id = $1 AND status = 'pending'`, id)
	if err != nil {
		return nil, fmt.Errorf("delete attachment: %w", err)
	}
	// A concurrent send may have bound the row between the SELECT and the
	// DELETE; only report success (and let the caller delete the blob) when
	// this statement actually removed the pending row.
	if n, err := res.RowsAffected(); err != nil {
		return nil, fmt.Errorf("delete attachment rows: %w", err)
	} else if n != 1 {
		return nil, domain.ErrAttachmentUnavailable
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return &a, nil
}

// bindAttachments claims pending attachments for msgID inside tx. Each id must
// be pending, owned by identityID and uploaded to channelID; the conditional
// UPDATE makes concurrent sends unable to claim the same row twice.
func bindAttachments(tx *sql.Tx, msgID int64, identityID string, channelID int64, ids []string) error {
	if len(ids) > domain.MaxAttachmentsPerMessage {
		return fmt.Errorf("too many attachments (max %d)", domain.MaxAttachmentsPerMessage)
	}
	seen := make(map[string]bool, len(ids))
	now := time.Now().UTC()
	for pos, id := range ids {
		if seen[id] {
			return domain.ErrAttachmentUnavailable
		}
		seen[id] = true
		res, err := tx.Exec(`UPDATE attachments SET message_id = $1, position = $2, status = 'attached', attached_at = $3
			WHERE id = $4 AND status = 'pending' AND uploader_identity_id = $5 AND channel_id = $6`,
			msgID, pos, now, id, identityID, channelID)
		if err != nil {
			return fmt.Errorf("bind attachment: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("bind attachment rows: %w", err)
		}
		if n != 1 {
			return domain.ErrAttachmentUnavailable
		}
	}
	return nil
}

// ListStalePendingAttachments returns pending rows created before cutoff.
func (s *Store) ListStalePendingAttachments(cutoff time.Time, limit int) ([]domain.Attachment, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT `+attachmentColumns+` FROM attachments
		WHERE status = 'pending' AND created_at < $1 ORDER BY created_at LIMIT $2`, cutoff.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list stale attachments: %w", err)
	}
	defer rows.Close()
	var out []domain.Attachment
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan attachment: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DeleteAttachmentRow removes a pending row; attached rows are never removed.
// It returns domain.ErrAttachmentUnavailable when no pending row was deleted
// (already gone, or bound to a message concurrently).
func (s *Store) DeleteAttachmentRow(id string) error {
	res, err := s.db.Exec(`DELETE FROM attachments WHERE id = $1 AND status = 'pending'`, id)
	if err != nil {
		return fmt.Errorf("delete attachment row: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete attachment row rows: %w", err)
	}
	if n != 1 {
		return domain.ErrAttachmentUnavailable
	}
	return nil
}

// loadAttachments populates Attachments for a slice of messages in one query.
func (s *Store) loadAttachments(messages []domain.Message) error {
	return loadAttachmentsWithQuerier(s.db, messages)
}

func loadAttachmentsWithQuerier(q rowQuerier, messages []domain.Message) error {
	if err := loadAttachmentsOnlyWithQuerier(q, messages); err != nil {
		return err
	}
	if err := loadPromptResponses(q, messages); err != nil {
		return err
	}
	if err := loadCustomContent(q, messages); err != nil {
		return err
	}
	if err := loadLinkPreviews(q, messages); err != nil {
		return err
	}
	return loadChecklistState(q, messages)
}

func loadAttachmentsOnlyWithQuerier(q rowQuerier, messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}
	idxMap := make(map[int64]int, len(messages))
	args := make([]any, len(messages))
	ph := make([]string, len(messages))
	for i, m := range messages {
		idxMap[m.ID] = i
		args[i] = m.ID
		ph[i] = fmt.Sprintf("$%d", i+1)
	}
	rows, err := q.Query(`SELECT `+attachmentColumns+` FROM attachments
		WHERE status = 'attached' AND message_id IN (`+strings.Join(ph, ",")+`)
		ORDER BY message_id, position`, args...)
	if err != nil {
		return fmt.Errorf("load attachments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return fmt.Errorf("scan attachment: %w", err)
		}
		if a.MessageID == nil {
			continue
		}
		if i, ok := idxMap[*a.MessageID]; ok {
			messages[i].Attachments = append(messages[i].Attachments, a)
		}
	}
	return rows.Err()
}
