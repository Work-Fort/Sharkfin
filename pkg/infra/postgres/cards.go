// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// insertCardTx stores revision 1 of a card and its readers.
func insertCardTx(tx *sql.Tx, messageID int64, c *domain.NewCard) error {
	if _, err := tx.Exec("INSERT INTO message_card_revisions (message_id, revision, card) VALUES ($1, 1, $2)", messageID, c.Card); err != nil {
		return fmt.Errorf("store card revision: %w", err)
	}
	for _, id := range c.ReaderIDs {
		if _, err := tx.Exec("INSERT INTO message_card_readers (message_id, identity_id) VALUES ($1, $2) ON CONFLICT DO NOTHING", messageID, id); err != nil {
			return fmt.Errorf("store card reader: %w", err)
		}
	}
	return nil
}

func latestCardRevisionTx(tx *sql.Tx, messageID int64, revision int) (*domain.CardRevision, error) {
	var r domain.CardRevision
	q := "SELECT message_id, revision, card, closed, created_at FROM message_card_revisions WHERE message_id = $1"
	args := []any{messageID}
	if revision > 0 {
		q += " AND revision = $2"
		args = append(args, revision)
	} else {
		q += " ORDER BY revision DESC LIMIT 1"
	}
	err := tx.QueryRow(q, args...).Scan(&r.MessageID, &r.Revision, &r.Card, &r.Closed, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, domain.ErrCardRevisionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load card revision: %w", err)
	}
	return &r, nil
}

// GetCardRevision returns a revision of a card (0 is the latest).
func (s *Store) GetCardRevision(messageID int64, revision int) (*domain.CardRevision, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	return latestCardRevisionTx(tx, messageID, revision)
}

// EnsureCardRevision stores revision 1 of a card sent before revisions were.
func (s *Store) EnsureCardRevision(messageID int64, card string, readerIDs []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("SELECT id FROM messages WHERE id = $1 FOR UPDATE", messageID); err != nil {
		return fmt.Errorf("lock message: %w", err)
	}
	var n int
	if err := tx.QueryRow("SELECT COUNT(*) FROM message_card_revisions WHERE message_id = $1", messageID).Scan(&n); err != nil {
		return fmt.Errorf("count card revisions: %w", err)
	}
	if n > 0 {
		return nil
	}
	if err := insertCardTx(tx, messageID, &domain.NewCard{Card: card, ReaderIDs: readerIDs}); err != nil {
		return err
	}
	return tx.Commit()
}

// AppendCardRevision stores the next revision of a card.
func (s *Store) AppendCardRevision(messageID int64, expected int, card string, closed bool) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("SELECT id FROM messages WHERE id = $1 FOR UPDATE", messageID); err != nil {
		return 0, fmt.Errorf("lock message: %w", err)
	}
	latest, err := latestCardRevisionTx(tx, messageID, 0)
	if err != nil {
		return 0, err
	}
	if expected > 0 && expected != latest.Revision {
		return 0, &domain.StaleCardError{Latest: *latest}
	}
	if latest.Closed {
		return 0, domain.ErrCardClosed
	}
	if latest.Revision >= domain.MaxCardRevisions && !closed {
		return 0, domain.ErrCardRevisionLimit
	}
	next := latest.Revision + 1
	card = string(domain.CardWithRevision([]byte(card), next))
	if _, err := tx.Exec("INSERT INTO message_card_revisions (message_id, revision, card, closed) VALUES ($1, $2, $3, $4)", messageID, next, card, closed); err != nil {
		return 0, fmt.Errorf("store card revision: %w", err)
	}
	var md sql.NullString
	if err := tx.QueryRow("SELECT metadata FROM messages WHERE id = $1", messageID).Scan(&md); err != nil {
		return 0, fmt.Errorf("load message metadata: %w", err)
	}
	obj := map[string]json.RawMessage{}
	if md.Valid {
		_ = json.Unmarshal([]byte(md.String), &obj)
	}
	obj[domain.AgentCardKey] = json.RawMessage(card)
	obj[domain.CardUpdatedAtKey], _ = json.Marshal(time.Now().UTC().Format(time.RFC3339))
	if closed {
		obj[domain.CardClosedKey] = json.RawMessage("true")
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec("UPDATE messages SET metadata = $1 WHERE id = $2", string(out), messageID); err != nil {
		return 0, fmt.Errorf("update message card: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return next, nil
}

const cardActionCols = `a.id, a.message_id, a.revision, a.actor_id, a.click_id, a.name, a.source_component_id, a.payload,
	COALESCE(a.reply_message_id, 0), COALESCE(r.seq, 0), a.created_at`

func scanCardAction(row interface{ Scan(...any) error }) (*domain.CardAction, error) {
	var a domain.CardAction
	if err := row.Scan(&a.ID, &a.MessageID, &a.Revision, &a.ActorID, &a.ClickID, &a.Name, &a.SourceComponentID, &a.Payload, &a.ReplyMessageID, &a.ReplySeq, &a.CreatedAt); err != nil {
		return nil, err
	}
	return &a, nil
}

// RecordCardAction stores an action and its reply.
func (s *Store) RecordCardAction(in domain.CardActionInput) (domain.CardActionResult, error) {
	var res domain.CardActionResult
	tx, err := s.db.Begin()
	if err != nil {
		return res, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("SELECT id FROM messages WHERE id = $1 FOR UPDATE", in.MessageID); err != nil {
		return res, fmt.Errorf("lock message: %w", err)
	}

	// A repeat of a counted click is answered first, also after an update.
	row := tx.QueryRow("SELECT "+cardActionCols+` FROM message_card_actions a LEFT JOIN messages r ON r.id = a.reply_message_id
		WHERE a.message_id = $1 AND a.actor_id = $2 AND a.click_id = $3`, in.MessageID, in.ActorID, in.ClickID)
	if a, err := scanCardAction(row); err == nil {
		res.Action, res.Repeat = *a, true
		return res, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return res, fmt.Errorf("load card action: %w", err)
	}

	latest, err := latestCardRevisionTx(tx, in.MessageID, 0)
	if err != nil {
		return res, err
	}
	if latest.Revision != in.Revision {
		return res, &domain.StaleCardError{Latest: *latest}
	}
	if latest.Closed {
		return res, domain.ErrCardClosed
	}
	// The action row first, so the reply can say which action it is.
	var id int64
	err = tx.QueryRow(`INSERT INTO message_card_actions
		(message_id, revision, actor_id, click_id, name, source_component_id, payload)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		in.MessageID, in.Revision, in.ActorID, in.ClickID, in.Name, in.SourceComponentID, in.Payload).Scan(&id)
	if err != nil {
		return res, fmt.Errorf("store card action: %w", err)
	}
	reply, err := in.Build(id)
	if err != nil {
		return res, err
	}
	msgID, seq, err := insertMessageTx(tx, reply)
	if err != nil {
		return res, err
	}
	if _, err := tx.Exec("UPDATE message_card_actions SET reply_message_id = $1 WHERE id = $2", msgID, id); err != nil {
		return res, fmt.Errorf("link card action: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("commit: %w", err)
	}
	res.Reply = reply
	res.Sent = domain.SendResult{ID: msgID, Seq: seq}
	res.Action = domain.CardAction{
		ID: id, MessageID: in.MessageID, Revision: in.Revision, ActorID: in.ActorID, ClickID: in.ClickID,
		Name: in.Name, SourceComponentID: in.SourceComponentID, Payload: in.Payload, ReplyMessageID: msgID, ReplySeq: seq,
	}
	return res, nil
}

// GetCardAction returns a stored action with its payload.
func (s *Store) GetCardAction(id int64) (*domain.CardAction, error) {
	a, err := scanCardAction(s.db.QueryRow("SELECT "+cardActionCols+` FROM message_card_actions a
		LEFT JOIN messages r ON r.id = a.reply_message_id WHERE a.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrCardActionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load card action: %w", err)
	}
	return a, nil
}

// GetCardActionByClick returns an actor's earlier action with clickID.
func (s *Store) GetCardActionByClick(messageID int64, actorID, clickID string) (*domain.CardAction, error) {
	a, err := scanCardAction(s.db.QueryRow("SELECT "+cardActionCols+` FROM message_card_actions a
		LEFT JOIN messages r ON r.id = a.reply_message_id
		WHERE a.message_id = $1 AND a.actor_id = $2 AND a.click_id = $3`, messageID, actorID, clickID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrCardActionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load card action: %w", err)
	}
	return a, nil
}

// IsCardReader reports whether identityID was saved as a reader of the card.
func (s *Store) IsCardReader(messageID int64, identityID string) (bool, error) {
	var n int
	err := s.db.QueryRow("SELECT COUNT(*) FROM message_card_readers WHERE message_id = $1 AND identity_id = $2", messageID, identityID).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("check card reader: %w", err)
	}
	return n > 0, nil
}

// AddCardError keeps a reported error of a card revision (see domain.CardError).
func (s *Store) AddCardError(messageID int64, revision int, e domain.CardError) (bool, error) {
	res, err := s.db.Exec(`INSERT INTO message_card_errors (message_id, revision, code, component_id, path)
		SELECT $1::bigint, $2::integer, $3::text, $4::text, $5::text WHERE (SELECT COUNT(*) FROM message_card_errors WHERE message_id = $1 AND revision = $2) < $6
		ON CONFLICT DO NOTHING`, messageID, revision, e.Code, e.ComponentID, e.Path, domain.MaxCardErrorsPerRevision)
	if err != nil {
		return false, fmt.Errorf("store card error: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ListCardErrors returns the errors kept for a revision of a card.
func (s *Store) ListCardErrors(messageID int64, revision int) ([]domain.CardError, error) {
	rows, err := s.db.Query("SELECT code, component_id, path FROM message_card_errors WHERE message_id = $1 AND revision = $2 ORDER BY code, component_id, path", messageID, revision)
	if err != nil {
		return nil, fmt.Errorf("list card errors: %w", err)
	}
	defer rows.Close()
	var out []domain.CardError
	for rows.Next() {
		var e domain.CardError
		if err := rows.Scan(&e.Code, &e.ComponentID, &e.Path); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
