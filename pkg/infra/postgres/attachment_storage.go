// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Whether attachment a has an active public link.
const attachmentShared = `EXISTS (SELECT 1 FROM media_share_links l
	WHERE l.attachment_id = a.id AND l.revoked_at IS NULL AND l.expires_at > $1)`

// AttachmentStorage implements domain.StorageUsageStore.
func (s *Store) AttachmentStorage(ctx context.Context, now time.Time) ([]domain.StoredAttachment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.channel_id, ch.uuid, a.backend, a.object_key,
			a.size_bytes + COALESCE(a.poster_bytes, 0), a.poster_bytes IS NULL AND a.content_type LIKE 'model/%',
			a.status = 'pending', `+attachmentShared+`,
			a.filename, a.content_type, a.size_bytes, a.attached_at, a.pinned, a.held
		FROM attachments a JOIN channels ch ON ch.id = a.channel_id WHERE a.removed_at IS NULL`, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("attachment storage: %w", err)
	}
	defer rows.Close()
	var out []domain.StoredAttachment
	for rows.Next() {
		var a domain.StoredAttachment
		var attachedAt sql.NullTime
		if err := rows.Scan(&a.ID, &a.ChannelID, &a.ChannelUUID, &a.Backend, &a.ObjectKey, &a.Bytes,
			&a.Unmeasured, &a.Pending, &a.Shared,
			&a.Filename, &a.ContentType, &a.SizeBytes, &attachedAt, &a.Pinned, &a.Held); err != nil {
			return nil, fmt.Errorf("scan attachment storage: %w", err)
		}
		a.AttachedAt = attachedAt.Time.UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}

// CustomMediaStorage implements domain.StorageUsageStore.
func (s *Store) CustomMediaStorage(ctx context.Context) (bytes int64, unmeasured int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes + COALESCE(still_bytes, 0)), 0),
			COUNT(CASE WHEN still_key <> '' AND still_bytes IS NULL THEN 1 END) FROM custom_media`).Scan(&bytes, &unmeasured)
	if err != nil {
		return 0, 0, fmt.Errorf("custom media storage: %w", err)
	}
	return bytes, unmeasured, nil
}

// ListUnmeasuredFiles implements domain.StorageUsageStore.
func (s *Store) ListUnmeasuredFiles(ctx context.Context, backend string, limit int) ([]domain.UnmeasuredFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT 'poster', id, object_key FROM attachments
			WHERE poster_bytes IS NULL AND content_type LIKE 'model/%' AND backend = $1
		UNION ALL SELECT 'still', id, still_key FROM custom_media WHERE still_bytes IS NULL AND still_key <> ''
		LIMIT $2`, backend, limit)
	if err != nil {
		return nil, fmt.Errorf("list unmeasured files: %w", err)
	}
	defer rows.Close()
	var out []domain.UnmeasuredFile
	for rows.Next() {
		var f domain.UnmeasuredFile
		if err := rows.Scan(&f.Kind, &f.ID, &f.ObjectKey); err != nil {
			return nil, fmt.Errorf("scan unmeasured file: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SetFileBytes implements domain.StorageUsageStore.
func (s *Store) SetFileBytes(ctx context.Context, kind, id string, n int64) error {
	query := `UPDATE attachments SET poster_bytes = $1 WHERE id = $2`
	if kind == domain.FileStill {
		query = `UPDATE custom_media SET still_bytes = $1 WHERE id = $2`
	}
	if _, err := s.db.ExecContext(ctx, query, n, id); err != nil {
		return fmt.Errorf("set size of %s: %w", kind, err)
	}
	return nil
}
