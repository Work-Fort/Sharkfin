// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const liveDesignQuery = `SELECT d.id, d.channel_id, c.uuid, c.name, d.owner_identity_id, i.username, i.type, d.title, d.kind, d.status, d.revision,
	d.message_id, d.attachment_id, d.preview_ref, d.ended_snapshot_attachment_id, d.started_at, d.updated_at, d.ended_at
	FROM live_designs d JOIN channels c ON c.id = d.channel_id JOIN identities i ON i.id = d.owner_identity_id `

func scanLiveDesign(scan func(...any) error) (*domain.LiveDesign, error) {
	var d domain.LiveDesign
	err := scan(&d.ID, &d.ChannelID, &d.ChannelUUID, &d.Channel, &d.OwnerIdentityID, &d.Owner, &d.OwnerType, &d.Title, &d.Kind, &d.Status, &d.Revision,
		&d.MessageID, &d.AttachmentID, &d.PreviewRef, &d.EndedSnapshotAttachmentID, &d.StartedAt, &d.UpdatedAt, &d.EndedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrLiveDesignNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get live design: %w", err)
	}
	return &d, nil
}

// liveDesignError names the refusal of the unique index on preview_ref.
func liveDesignError(what string, err error) error {
	if strings.Contains(strings.ToLower(err.Error()), "unique") {
		return domain.ErrLiveDesignPreviewTaken
	}
	return fmt.Errorf("%s: %w", what, err)
}

// useLiveDesignAttachment makes an attachment readable to the channel of a live
// design. One that isn't sent yet, uploaded to that channel by identityID, joins
// the message that announces the design. One already sent must be in the channel.
func useLiveDesignAttachment(tx *sql.Tx, id string, channelID, messageID int64, identityID string, at time.Time) error {
	res, err := tx.Exec(`UPDATE attachments SET message_id = $1, status = 'attached', attached_at = $2,
			position = (SELECT COALESCE(MAX(p.position), -1) + 1 FROM attachments p WHERE p.message_id = $3)
		WHERE id = $4 AND status = 'pending' AND uploader_identity_id = $5 AND channel_id = $6`,
		messageID, at, messageID, id, identityID, channelID)
	if err != nil {
		return fmt.Errorf("bind attachment: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return err
	}
	var sent int
	if err := tx.QueryRow("SELECT COUNT(*) FROM attachments WHERE id = $1 AND status = 'attached' AND channel_id = $2", id, channelID).Scan(&sent); err != nil {
		return fmt.Errorf("find attachment: %w", err)
	}
	if sent != 1 {
		return domain.ErrAttachmentUnavailable
	}
	return nil
}

// StartLiveDesign stores a live design and its message. See domain.LiveDesignStore.
func (s *Store) StartLiveDesign(d domain.LiveDesign, announcement domain.NewMessage) (*domain.LiveDesign, domain.SendResult, error) {
	var sent domain.SendResult
	tx, err := s.db.Begin()
	if err != nil {
		return nil, sent, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	if sent.ID, sent.Seq, err = insertMessageTx(tx, announcement); err != nil {
		return nil, sent, err
	}
	if d.AttachmentID != "" {
		if err := useLiveDesignAttachment(tx, d.AttachmentID, announcement.ChannelID, sent.ID, announcement.IdentityID, d.StartedAt); err != nil {
			return nil, sent, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO live_designs (id, channel_id, owner_identity_id, title, kind, status, revision, message_id, attachment_id, preview_ref, started_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'live', 1, $6, $7, $8, $9, $10)`,
		d.ID, announcement.ChannelID, announcement.IdentityID, d.Title, d.Kind, sent.ID, d.AttachmentID, d.PreviewRef, d.StartedAt, d.StartedAt); err != nil {
		return nil, sent, liveDesignError("start live design", err)
	}
	out, err := scanLiveDesign(tx.QueryRow(liveDesignQuery+"WHERE d.id = $1", d.ID).Scan)
	if err != nil {
		return nil, sent, err
	}
	if err := tx.Commit(); err != nil {
		return nil, sent, fmt.Errorf("commit: %w", err)
	}
	return out, sent, nil
}

// GetLiveDesign returns a live design by its ID.
func (s *Store) GetLiveDesign(id string) (*domain.LiveDesign, error) {
	return scanLiveDesign(s.db.QueryRow(liveDesignQuery+"WHERE d.id = $1", id).Scan)
}

// GetLiveDesignByPreviewRef returns the live design with this preview reference.
func (s *Store) GetLiveDesignByPreviewRef(ref string) (*domain.LiveDesign, error) {
	if ref == "" {
		return nil, domain.ErrLiveDesignNotFound
	}
	return scanLiveDesign(s.db.QueryRow(liveDesignQuery+"WHERE d.preview_ref = $1", ref).Scan)
}

// ListLiveDesigns lists a channel's live designs, live ones first.
func (s *Store) ListLiveDesigns(channelID int64, limit int) ([]domain.LiveDesign, error) {
	rows, err := s.db.Query(liveDesignQuery+`WHERE d.channel_id = $1
		ORDER BY CASE d.status WHEN 'live' THEN 0 ELSE 1 END, d.updated_at DESC, d.message_id DESC LIMIT $2`, channelID, limit)
	if err != nil {
		return nil, fmt.Errorf("list live designs: %w", err)
	}
	defer rows.Close()
	var out []domain.LiveDesign
	for rows.Next() {
		d, err := scanLiveDesign(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list live designs: %w", err)
	}
	return out, nil
}

// changeLiveDesign runs change on a design that is still live, with no other
// change in between, and returns the design as it is then.
func (s *Store) changeLiveDesign(id string, change func(tx *sql.Tx, d *domain.LiveDesign) error) (*domain.LiveDesign, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	d, err := scanLiveDesign(tx.QueryRow(liveDesignQuery+"WHERE d.id = $1 FOR UPDATE OF d", id).Scan)
	if err != nil {
		return nil, err
	}
	if d.Status != domain.LiveDesignLive {
		return nil, domain.ErrLiveDesignEnded
	}
	if err := change(tx, d); err != nil {
		return nil, err
	}
	if d, err = scanLiveDesign(tx.QueryRow(liveDesignQuery+"WHERE d.id = $1", id).Scan); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return d, nil
}

// PublishLiveDesignRevision stores a new revision. See domain.LiveDesignStore.
func (s *Store) PublishLiveDesignRevision(r domain.LiveDesignRevision) (*domain.LiveDesign, error) {
	return s.changeLiveDesign(r.ID, func(tx *sql.Tx, d *domain.LiveDesign) error {
		if d.Revision == math.MaxInt64 || (r.Revision != nil && *r.Revision <= d.Revision) {
			return domain.ErrLiveDesignStale
		}
		d.Revision++
		if r.Revision != nil {
			d.Revision = *r.Revision
		}
		if r.Title != nil {
			d.Title = *r.Title
		}
		if r.PreviewRef != nil {
			d.PreviewRef = *r.PreviewRef
		}
		if r.AttachmentID != nil {
			d.AttachmentID = *r.AttachmentID
			if err := useLiveDesignAttachment(tx, d.AttachmentID, d.ChannelID, d.MessageID, r.ByIdentityID, r.At); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("UPDATE live_designs SET revision = $1, title = $2, attachment_id = $3, preview_ref = $4, updated_at = $5 WHERE id = $6",
			d.Revision, d.Title, d.AttachmentID, d.PreviewRef, r.At, d.ID); err != nil {
			return liveDesignError("publish live design", err)
		}
		return nil
	})
}

// EndLiveDesign ends a live design for good. See domain.LiveDesignStore.
func (s *Store) EndLiveDesign(e domain.LiveDesignEnd) (*domain.LiveDesign, error) {
	return s.changeLiveDesign(e.ID, func(tx *sql.Tx, d *domain.LiveDesign) error {
		if e.SnapshotAttachmentID != "" {
			if err := useLiveDesignAttachment(tx, e.SnapshotAttachmentID, d.ChannelID, d.MessageID, e.ByIdentityID, e.At); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("UPDATE live_designs SET status = 'ended', ended_snapshot_attachment_id = $1, updated_at = $2, ended_at = $3 WHERE id = $4",
			e.SnapshotAttachmentID, e.At, e.At, d.ID); err != nil {
			return fmt.Errorf("end live design: %w", err)
		}
		return nil
	})
}
