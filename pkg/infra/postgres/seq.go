// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// allocSeq atomically bumps channels.last_seq and returns the new value.
// Must run inside the message insert transaction.
func allocSeq(tx *sql.Tx, channelID int64) (int64, error) {
	var seq int64
	err := tx.QueryRow(
		"UPDATE channels SET last_seq = last_seq + 1 WHERE id = $1 RETURNING last_seq", channelID,
	).Scan(&seq)
	if err == sql.ErrNoRows {
		return 0, domain.ErrChannelNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("allocate seq: %w", err)
	}
	return seq, nil
}

// GetMessageBySeq returns a single message by its per-channel seq along with
// mentions, reactions and attachments.
func (s *Store) GetMessageBySeq(channelID int64, seq int64) (*domain.Message, error) {
	var id int64
	err := s.db.QueryRow("SELECT id FROM messages WHERE channel_id = $1 AND seq = $2", channelID, seq).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, domain.ErrMessageNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get message by seq: %w", err)
	}
	return s.GetMessageByID(id)
}

// ExportSeqMap returns (channel name, global id, seq) for every message,
// limited to id <= *maxID when maxID is set, ordered by id.
func (s *Store) ExportSeqMap(maxID *int64) ([]domain.SeqMapEntry, error) {
	query := "SELECT c.name, m.id, m.seq FROM messages m JOIN channels c ON c.id = m.channel_id"
	var args []interface{}
	if maxID != nil {
		query += " WHERE m.id <= $1"
		args = append(args, *maxID)
	}
	query += " ORDER BY m.id ASC"
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("export seq map: %w", err)
	}
	defer rows.Close()
	var out []domain.SeqMapEntry
	for rows.Next() {
		var e domain.SeqMapEntry
		if err := rows.Scan(&e.Channel, &e.ID, &e.Seq); err != nil {
			return nil, fmt.Errorf("scan seq map: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListMessagesUpToID returns (id, body) for every message with id <= maxID.
// It leaves out those with custom emojis: a rewrite would shift their spans.
func (s *Store) ListMessagesUpToID(maxID int64) ([]domain.MessageBody, error) {
	rows, err := s.db.Query("SELECT id, body FROM messages WHERE id <= $1 AND id NOT IN (SELECT message_id FROM message_custom_emojis) ORDER BY id ASC", maxID)
	if err != nil {
		return nil, fmt.Errorf("list message bodies: %w", err)
	}
	defer rows.Close()
	var out []domain.MessageBody
	for rows.Next() {
		var b domain.MessageBody
		if err := rows.Scan(&b.ID, &b.Body); err != nil {
			return nil, fmt.Errorf("scan message body: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// UpdateMessageBodies rewrites message bodies by id in one transaction.
func (s *Store) UpdateMessageBodies(bodies map[int64]string) error {
	if len(bodies) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	for id, body := range bodies {
		var before string
		err := tx.QueryRow("SELECT body FROM messages WHERE id = $1 FOR UPDATE", id).Scan(&before)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return fmt.Errorf("read message %d body: %w", id, err)
		}
		if _, err := tx.Exec("UPDATE messages SET body = $1 WHERE id = $2", body, id); err != nil {
			return fmt.Errorf("update message %d body: %w", id, err)
		}
		if err := editReferencesTx(tx, id, before, body); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
