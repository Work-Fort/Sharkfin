// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/dbmedia"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// execer is a database or a transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// MediaStore returns a storage backend that keeps files in this database.
func (s *Store) MediaStore() media.Store { return dbmedia.New(s.db, dbmedia.Postgres) }

const directUploadColumns = `id, attachment_id, uploader_identity_id, channel_id, backend, staging_key, object_key,
	filename, declared_type, size_bytes, width, height, duration_ms, created_at, expires_at, late_at, committed_at, quota_settled`

func scanDirectUpload(r rowScanner) (*domain.DirectUpload, error) {
	var u domain.DirectUpload
	err := r.Scan(&u.ID, &u.AttachmentID, &u.UploaderIdentityID, &u.ChannelID, &u.Backend, &u.StagingKey, &u.ObjectKey,
		&u.Filename, &u.DeclaredType, &u.SizeBytes, &u.Width, &u.Height, &u.DurationMS, &u.CreatedAt, &u.ExpiresAt, &u.LateAt,
		&u.CommittedAt, &u.Settled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrDirectUploadNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get direct upload: %w", err)
	}
	return &u, nil
}

// CreateDirectUpload implements domain.DirectUploadStore.
func (s *Store) CreateDirectUpload(ctx context.Context, u domain.DirectUpload) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO pending_direct_uploads (`+directUploadColumns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, NULL, FALSE)`,
		u.ID, u.AttachmentID, u.UploaderIdentityID, u.ChannelID, u.Backend, u.StagingKey, u.ObjectKey, u.Filename, u.DeclaredType,
		u.SizeBytes, u.Width, u.Height, u.DurationMS, u.CreatedAt.UTC(), u.ExpiresAt.UTC(), u.LateAt.UTC())
	if err != nil {
		return fmt.Errorf("create direct upload: %w", channelUseError(err))
	}
	return nil
}

// GetDirectUpload implements domain.DirectUploadStore.
func (s *Store) GetDirectUpload(ctx context.Context, id string) (*domain.DirectUpload, error) {
	return scanDirectUpload(s.db.QueryRowContext(ctx, `SELECT `+directUploadColumns+` FROM pending_direct_uploads WHERE id = $1`, id))
}

// CommitDirectUpload implements domain.DirectUploadStore.
func (s *Store) CommitDirectUpload(ctx context.Context, id string, a *domain.Attachment, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE pending_direct_uploads SET committed_at = $1
		WHERE id = $2 AND committed_at IS NULL AND expires_at > $3`, now.UTC(), id, now.UTC())
	if err != nil {
		return fmt.Errorf("commit direct upload: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("commit direct upload rows: %w", err)
	} else if n != 1 {
		u, err := scanDirectUpload(tx.QueryRowContext(ctx, `SELECT `+directUploadColumns+` FROM pending_direct_uploads WHERE id = $1`, id))
		if err != nil {
			return err
		}
		if u.CommittedAt != nil {
			return domain.ErrDirectUploadCommitted
		}
		return domain.ErrDirectUploadNotFound
	}
	if err := createAttachment(ctx, tx, a); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// SettleDirectUpload implements domain.DirectUploadStore.
func (s *Store) SettleDirectUpload(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE pending_direct_uploads SET quota_settled = TRUE
		WHERE id = $1 AND committed_at IS NOT NULL`, id); err != nil {
		return fmt.Errorf("settle direct upload: %w", err)
	}
	return nil
}

// ListUnsettledDirectUploads implements domain.DirectUploadStore.
func (s *Store) ListUnsettledDirectUploads(ctx context.Context, limit int) ([]domain.DirectUpload, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+directUploadColumns+` FROM pending_direct_uploads
		WHERE committed_at IS NOT NULL AND NOT quota_settled ORDER BY committed_at LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list unsettled direct uploads: %w", err)
	}
	defer rows.Close()
	var out []domain.DirectUpload
	for rows.Next() {
		u, err := scanDirectUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// DeleteDirectUpload implements domain.DirectUploadStore.
func (s *Store) DeleteDirectUpload(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM pending_direct_uploads WHERE id = $1 AND committed_at IS NULL`, id); err != nil {
		return fmt.Errorf("delete direct upload: %w", err)
	}
	return nil
}

// ExpireDirectUploads implements domain.DirectUploadStore.
func (s *Store) ExpireDirectUploads(ctx context.Context, now time.Time, limit int) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM pending_direct_uploads WHERE id IN (
			SELECT id FROM pending_direct_uploads WHERE expires_at <= $1 AND (committed_at IS NULL OR quota_settled)
			ORDER BY expires_at LIMIT $2)
		AND (committed_at IS NULL OR quota_settled)`, now.UTC(), limit)
	if err != nil {
		return 0, fmt.Errorf("expire direct uploads: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("expire direct uploads rows: %w", err)
	}
	return int(n), nil
}

// DueObjectDeletions implements domain.DirectUploadStore.
func (s *Store) DueObjectDeletions(ctx context.Context, backend string, now time.Time, afterID int64, limit int) ([]domain.ObjectDeletion, error) {
	tx, err := s.beginCleanup(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM object_deletions AS f
		WHERE f.backend = $1 AND f.not_before <= $2 AND `+fileUsed, backend, now.UTC()); err != nil {
		return nil, fmt.Errorf("keep used objects: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, object_key, poster FROM object_deletions
		WHERE backend = $1 AND not_before <= $2 AND id > $3 ORDER BY id LIMIT $4`, backend, now.UTC(), afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list object deletions: %w", err)
	}
	defer rows.Close()
	var out []domain.ObjectDeletion
	for rows.Next() {
		var d domain.ObjectDeletion
		if err := rows.Scan(&d.ID, &d.ObjectKey, &d.Poster); err != nil {
			return nil, fmt.Errorf("scan object deletion: %w", err)
		}
		out = append(out, d)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("list object deletions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return out, nil
}

// ForgetObjectDeletions implements domain.DirectUploadStore.
func (s *Store) ForgetObjectDeletions(ctx context.Context, backend, objectKey string, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM object_deletions WHERE backend = $1 AND object_key = $2 AND not_before <= $3`,
		backend, objectKey, now.UTC()); err != nil {
		return fmt.Errorf("forget object deletion: %w", err)
	}
	return nil
}
