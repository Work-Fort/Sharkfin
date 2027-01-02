// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// cleanupQuerier is a database or a transaction.
type cleanupQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// fileUsed reports whether anything still refers to the file of f, an attachment
// or a queued file.
const fileUsed = `(EXISTS (SELECT 1 FROM attachments r
		WHERE r.backend = f.backend AND r.object_key = f.object_key AND r.removed_at IS NULL)
	OR EXISTS (SELECT 1 FROM custom_media c WHERE c.object_key = f.object_key OR c.still_key = f.object_key))`

// beginCleanup starts a transaction that no other cleanup, policy write or claim
// of files runs beside.
func (s *Store) beginCleanup(ctx context.Context) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('sharkfin.attachment_cleanup'))`); err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("lock attachment cleanup: %w", err)
	}
	return tx, nil
}

// inList returns "$2, $3" for the values, and args with them added.
func inList(args []any, values []string) (string, []any) {
	ph := make([]string, len(values))
	for i, v := range values {
		args = append(args, v)
		ph[i] = fmt.Sprintf("$%d", len(args))
	}
	return strings.Join(ph, ", "), args
}

// SavePrunePreview implements domain.AttachmentCleanupStore.
func (s *Store) SavePrunePreview(ctx context.Context, p domain.PrunePreview, now time.Time) error {
	doc, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode prune preview: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO attachment_prune_previews (token_hash, identity_id, preview, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5)`, p.TokenHash, p.IdentityID, string(doc), now.UTC(), p.ExpiresAt.UTC()); err != nil {
		return fmt.Errorf("save prune preview: %w", err)
	}
	return nil
}

// GetPrunePreview implements domain.AttachmentCleanupStore.
func (s *Store) GetPrunePreview(ctx context.Context, tokenHash, identityID string) (*domain.PrunePreview, error) {
	var doc string
	p := &domain.PrunePreview{}
	err := s.db.QueryRowContext(ctx, `SELECT preview, expires_at FROM attachment_prune_previews
		WHERE token_hash = $1 AND identity_id = $2`, tokenHash, identityID).Scan(&doc, &p.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(doc), p)
	}
	if err != nil {
		return nil, fmt.Errorf("get prune preview: %w", err)
	}
	p.TokenHash, p.IdentityID = tokenHash, identityID
	return p, nil
}

// GetPruneRun implements domain.AttachmentCleanupStore.
func (s *Store) GetPruneRun(ctx context.Context, identityID, idempotencyKey string) (*domain.PruneRun, error) {
	return getPruneRun(ctx, s.db, identityID, idempotencyKey)
}

func getPruneRun(ctx context.Context, q cleanupQuerier, identityID, idempotencyKey string) (*domain.PruneRun, error) {
	var doc string
	r := &domain.PruneRun{}
	err := q.QueryRowContext(ctx, `SELECT token_hash, result FROM attachment_prune_runs
		WHERE identity_id = $1 AND idempotency_key = $2`, identityID, idempotencyKey).Scan(&r.TokenHash, &doc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(doc), r)
	}
	if err != nil {
		return nil, fmt.Errorf("get prune run: %w", err)
	}
	return r, nil
}

// PruneAccess implements domain.AttachmentCleanupStore.
func (s *Store) PruneAccess(ctx context.Context, identityID string, channelUUIDs []string) (string, error) {
	return pruneAccess(ctx, s.db, identityID, channelUUIDs)
}

func pruneAccess(ctx context.Context, q cleanupQuerier, identityID string, channelUUIDs []string) (string, error) {
	var out strings.Builder
	list, args := inList([]any{identityID}, append([]string{""}, channelUUIDs...))
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`SELECT COALESCE(MAX(version), 0), '', '' FROM policy_revisions`, nil},
		{`SELECT 0, etag, '' FROM hive_team_snapshot`, nil},
		{`SELECT CASE WHEN deactivated_at IS NULL THEN 1 ELSE 0 END + CASE WHEN external THEN 2 ELSE 0 END, role, type
			FROM identities WHERE id = $1`, []any{identityID}},
		{`SELECT 0, p.role, p.permission FROM role_permissions p JOIN identities i ON i.role = p.role
			WHERE i.id = $1 ORDER BY p.permission`, []any{identityID}},
		{`SELECT CASE WHEN c.public THEN 1 ELSE 0 END + CASE WHEN EXISTS (SELECT 1 FROM channel_members m
				WHERE m.channel_id = c.id AND m.identity_id = $1) THEN 2 ELSE 0 END,
			c.uuid, c.name || '/' || COALESCE(c.audience_mode, '') || '/' || COALESCE(c.audience_team_id, '')
			FROM channels c WHERE c.uuid IN (` + list + `) ORDER BY c.uuid`, args},
	} {
		if err := func() error {
			rows, err := q.QueryContext(ctx, query.sql, query.args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var n int64
				var a, b string
				if err := rows.Scan(&n, &a, &b); err != nil {
					return err
				}
				fmt.Fprintf(&out, "%d %q %q\n", n, a, b)
			}
			out.WriteString(";")
			return rows.Err()
		}(); err != nil {
			return "", fmt.Errorf("read prune access: %w", err)
		}
	}
	return out.String(), nil
}

// RemoveAttachments implements domain.AttachmentCleanupStore.
func (s *Store) RemoveAttachments(ctx context.Context, plan domain.RemovalPlan, reason string, key *domain.PruneKey, now time.Time) (*domain.PruneRun, error) {
	now = now.UTC()
	tx, err := s.beginCleanup(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	channels := slices.Sorted(maps.Keys(plan.ChannelRevisions))
	run := &domain.PruneRun{Channels: channels, RemovedCount: int64(len(plan.AttachmentIDs)), RemovedAt: now}
	if key != nil {
		if used, err := getPruneRun(ctx, tx, key.IdentityID, key.IdempotencyKey); err != nil {
			return nil, err
		} else if used != nil {
			return nil, domain.ErrPruneRetry
		}
		access, err := pruneAccess(ctx, tx, key.IdentityID, key.Preview.Channels())
		if err != nil {
			return nil, err
		}
		if access != key.Access {
			return nil, domain.ErrPruneRetry
		}
		if !now.Before(key.Preview.ExpiresAt) {
			return nil, domain.ErrPruneStale
		}
		run.TokenHash, run.ChannelUUID = key.Preview.TokenHash, key.Preview.ChannelUUID
	}
	policies, err := retentionPolicies(ctx, tx)
	if err != nil {
		return nil, err
	}
	if policies.Of("").Revision != plan.FortRevision {
		return nil, domain.ErrPruneStale
	}
	for ch, revision := range plan.ChannelRevisions {
		if policies.Of(ch).Revision != revision {
			return nil, domain.ErrPruneStale
		}
	}

	if err := removeAttachments(ctx, tx, plan.AttachmentIDs, reason, now); err != nil {
		return nil, err
	}
	if run.ReclaimableBytes, err = queueUnusedFiles(ctx, tx, plan.AttachmentIDs, now); err != nil {
		return nil, err
	}
	if key != nil {
		doc, err := json.Marshal(run)
		if err != nil {
			return nil, fmt.Errorf("encode prune run: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO attachment_prune_runs (identity_id, idempotency_key, token_hash, result, created_at)
			VALUES ($1, $2, $3, $4, $5)`, key.IdentityID, key.IdempotencyKey, run.TokenHash, string(doc), now); err != nil {
			return nil, fmt.Errorf("record prune run: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return run, nil
}

// removeAttachments makes tombstones of all the attachments, or fails with
// ErrPruneStale when one can't be removed now.
func removeAttachments(ctx context.Context, tx *sql.Tx, ids []string, reason string, now time.Time) error {
	// Lock first: creating a public link locks the attachment too. The update then
	// sees every link that came before.
	list, args := inList(nil, ids)
	if _, err := tx.ExecContext(ctx, `SELECT id FROM attachments WHERE id IN (`+list+`) ORDER BY id FOR UPDATE`, args...); err != nil {
		return fmt.Errorf("lock attachments: %w", err)
	}
	list, args = inList([]any{now, reason, now}, ids)
	res, err := tx.ExecContext(ctx, `UPDATE attachments AS a SET removed_at = $1, removal_reason = $2
		WHERE a.status = 'attached' AND a.removed_at IS NULL AND NOT a.pinned AND NOT a.held
			AND NOT EXISTS (SELECT 1 FROM media_share_links l
				WHERE l.attachment_id = a.id AND l.revoked_at IS NULL AND l.expires_at > $3)
			AND a.id IN (`+list+`)`, args...)
	if err != nil {
		return fmt.Errorf("remove attachments: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("remove attachments rows: %w", err)
	}
	if n != int64(len(ids)) {
		return domain.ErrPruneStale
	}
	return nil
}

// queueUnusedFiles queues the files of removed attachments that nothing refers to
// now, and returns their size.
func queueUnusedFiles(ctx context.Context, tx *sql.Tx, ids []string, now time.Time) (int64, error) {
	list, args := inList([]any{now}, ids)
	if _, err := tx.ExecContext(ctx, `INSERT INTO unused_files (queued_at, backend, object_key, bytes, poster)
		SELECT $1::timestamptz, f.backend, f.object_key, MAX(f.size_bytes + COALESCE(f.poster_bytes, 0)),
			MAX(CASE WHEN f.content_type LIKE 'model/%' THEN 1 ELSE 0 END) = 1
		FROM attachments f WHERE f.id IN (`+list+`) AND NOT `+fileUsed+`
		GROUP BY f.backend, f.object_key ON CONFLICT DO NOTHING`, args...); err != nil {
		return 0, fmt.Errorf("queue unused files: %w", err)
	}
	list, args = inList(nil, ids)
	var bytes int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(u.bytes), 0) FROM unused_files u WHERE EXISTS (
		SELECT 1 FROM attachments a WHERE a.backend = u.backend AND a.object_key = u.object_key AND a.id IN (`+list+`))`,
		args...).Scan(&bytes); err != nil {
		return 0, fmt.Errorf("sum unused files: %w", err)
	}
	return bytes, nil
}

// ForgetPrunes implements domain.AttachmentCleanupStore.
func (s *Store) ForgetPrunes(ctx context.Context, before time.Time) error {
	for _, query := range []string{
		`DELETE FROM attachment_prune_previews WHERE expires_at < $1`,
		`DELETE FROM attachment_prune_runs WHERE created_at < $1`,
	} {
		if _, err := s.db.ExecContext(ctx, query, before.UTC()); err != nil {
			return fmt.Errorf("forget prunes: %w", err)
		}
	}
	return nil
}

// SetAttachmentProtection implements domain.AttachmentCleanupStore.
func (s *Store) SetAttachmentProtection(ctx context.Context, id string, pinned, held bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE attachments SET pinned = $1, held = $2
		WHERE id = $3 AND status = 'attached' AND removed_at IS NULL`, pinned, held, id)
	if err != nil {
		return fmt.Errorf("protect attachment: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("protect attachment rows: %w", err)
	} else if n != 1 {
		return domain.ErrAttachmentUnavailable
	}
	return nil
}

// ListRetentionPolicies implements domain.AttachmentCleanupStore.
func (s *Store) ListRetentionPolicies(ctx context.Context) (domain.RetentionPolicies, error) {
	return retentionPolicies(ctx, s.db)
}

func retentionPolicies(ctx context.Context, q cleanupQuerier) (domain.RetentionPolicies, error) {
	rows, err := q.QueryContext(ctx, `SELECT channel_uuid, mode, ttl_seconds, revision, updated_at FROM attachment_retention_policies`)
	if err != nil {
		return nil, fmt.Errorf("list retention policies: %w", err)
	}
	defer rows.Close()
	out := domain.RetentionPolicies{}
	for rows.Next() {
		var p domain.RetentionPolicy
		if err := rows.Scan(&p.ChannelUUID, &p.Mode, &p.TTLSeconds, &p.Revision, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan retention policy: %w", err)
		}
		out[p.ChannelUUID] = p
	}
	return out, rows.Err()
}

// SetRetentionPolicy implements domain.AttachmentCleanupStore.
func (s *Store) SetRetentionPolicy(ctx context.Context, p domain.RetentionPolicy, expected int64, expectedFort *int64) (domain.RetentionPolicies, error) {
	tx, err := s.beginCleanup(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	policies, err := retentionPolicies(ctx, tx)
	if err != nil {
		return nil, err
	}
	if policies.Of(p.ChannelUUID).Revision != expected || (expectedFort != nil && policies.Of("").Revision != *expectedFort) {
		return nil, domain.ErrRetentionConflict
	}
	p.Revision, p.UpdatedAt = expected+1, p.UpdatedAt.UTC()
	if _, err := tx.ExecContext(ctx, `INSERT INTO attachment_retention_policies (channel_uuid, mode, ttl_seconds, revision, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (channel_uuid) DO UPDATE SET mode = excluded.mode, ttl_seconds = excluded.ttl_seconds,
			revision = excluded.revision, updated_at = excluded.updated_at`,
		p.ChannelUUID, p.Mode, p.TTLSeconds, p.Revision, p.UpdatedAt); err != nil {
		return nil, fmt.Errorf("set retention policy: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	policies[p.ChannelUUID] = p
	return policies, nil
}

// QueueUnusedFile implements domain.AttachmentCleanupStore.
func (s *Store) QueueUnusedFile(ctx context.Context, f domain.UnusedFile, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO unused_files (backend, object_key, bytes, poster, queued_at)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, f.Backend, f.ObjectKey, f.Bytes, f.Poster, now.UTC()); err != nil {
		return fmt.Errorf("queue unused file: %w", err)
	}
	return nil
}

// ClaimUnusedFiles implements domain.AttachmentCleanupStore.
func (s *Store) ClaimUnusedFiles(ctx context.Context, backend, afterKey string, limit int) ([]domain.UnusedFile, error) {
	tx, err := s.beginCleanup(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM unused_files AS f WHERE f.backend = $1 AND `+fileUsed, backend); err != nil {
		return nil, fmt.Errorf("keep used files: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT backend, object_key, bytes, poster FROM unused_files
		WHERE backend = $1 AND object_key > $2 ORDER BY object_key LIMIT $3`, backend, afterKey, limit)
	if err != nil {
		return nil, fmt.Errorf("list unused files: %w", err)
	}
	defer rows.Close()
	var out []domain.UnusedFile
	for rows.Next() {
		var f domain.UnusedFile
		if err := rows.Scan(&f.Backend, &f.ObjectKey, &f.Bytes, &f.Poster); err != nil {
			return nil, fmt.Errorf("scan unused file: %w", err)
		}
		out = append(out, f)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("list unused files: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return out, nil
}

// ForgetUnusedFile implements domain.AttachmentCleanupStore.
func (s *Store) ForgetUnusedFile(ctx context.Context, backend, objectKey string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM unused_files WHERE backend = $1 AND object_key = $2`, backend, objectKey); err != nil {
		return fmt.Errorf("forget unused file: %w", err)
	}
	return nil
}

// UnusedFileBytes implements domain.AttachmentCleanupStore.
func (s *Store) UnusedFileBytes(ctx context.Context) (n int64, err error) {
	if err := s.db.QueryRowContext(ctx, `SELECT
			(SELECT COALESCE(SUM(bytes), 0) FROM unused_files)
			+ (SELECT COALESCE(SUM(f.bytes), 0) FROM object_deletions f WHERE NOT `+fileUsed+`
				AND NOT EXISTS (SELECT 1 FROM unused_files u WHERE u.backend = f.backend AND u.object_key = f.object_key))`).Scan(&n); err != nil {
		return 0, fmt.Errorf("sum unused files: %w", err)
	}
	return n, nil
}
