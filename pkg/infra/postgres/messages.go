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
	"github.com/Work-Fort/sharkfin/pkg/msgref"
)

// SendMessage inserts a message into a channel with optional thread, mentions, and metadata.
func (s *Store) SendMessage(channelID int64, identityID string, body string, threadID *int64, mentionIdentityIDs []string, metadata *string) (int64, int64, error) {
	return s.SendMessageWithAttachments(channelID, identityID, body, threadID, mentionIdentityIDs, metadata, nil)
}

// SendMessageWithAttachments inserts a message and binds pending attachments
// to it in one transaction.
func (s *Store) SendMessageWithAttachments(channelID int64, identityID string, body string, threadID *int64, mentionIdentityIDs []string, metadata *string, attachmentIDs []string) (int64, int64, error) {
	res, err := s.SendMessageOnce(domain.NewMessage{
		ChannelID:          channelID,
		IdentityID:         identityID,
		Body:               body,
		ThreadID:           threadID,
		MentionIdentityIDs: mentionIdentityIDs,
		Metadata:           metadata,
		AttachmentIDs:      attachmentIDs,
	})
	return res.ID, res.Seq, err
}

// SendMessageOnce inserts a message. See domain.MessageStore.
func (s *Store) SendMessageOnce(m domain.NewMessage) (domain.SendResult, error) {
	if m.IdempotencyKey != nil {
		if res, found, err := s.findByIdempotencyKey(m); err != nil || found {
			return res, err
		}
	}
	id, seq, err := s.insertMessage(m)
	if errors.Is(err, errIdempotencyKeyTaken) {
		// A concurrent send with this key won; its message is committed.
		res, found, err := s.findByIdempotencyKey(m)
		if err == nil && !found {
			err = fmt.Errorf("send message: %w", errIdempotencyKeyTaken)
		}
		return res, err
	}
	if err != nil {
		return domain.SendResult{}, err
	}
	return domain.SendResult{ID: id, Seq: seq}, nil
}

// errIdempotencyKeyTaken reports that the insert lost to an existing message
// with the same sender and idempotency key.
var errIdempotencyKeyTaken = errors.New("idempotency key already used")

// findByIdempotencyKey looks up the sender's earlier message with m's key. It
// returns ErrIdempotencyKeyConflict when that message is in another channel.
func (s *Store) findByIdempotencyKey(m domain.NewMessage) (domain.SendResult, bool, error) {
	var channelID int64
	res := domain.SendResult{Duplicate: true}
	err := s.db.QueryRow(
		"SELECT id, seq, channel_id FROM messages WHERE identity_id = $1 AND idempotency_key = $2",
		m.IdentityID, *m.IdempotencyKey,
	).Scan(&res.ID, &res.Seq, &channelID)
	if err == sql.ErrNoRows {
		return domain.SendResult{}, false, nil
	}
	if err != nil {
		return domain.SendResult{}, false, fmt.Errorf("find idempotency key: %w", err)
	}
	if channelID != m.ChannelID {
		return domain.SendResult{}, false, domain.ErrIdempotencyKeyConflict
	}
	return res, true, nil
}

// insertMessage stores m, its mentions and attachments in one transaction.
func (s *Store) insertMessage(m domain.NewMessage) (int64, int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	msgID, seq, err := insertMessageTx(tx, m)
	if err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("commit: %w", err)
	}
	return msgID, seq, nil
}

// insertMessageTx stores m, its mentions and attachments inside tx.
func insertMessageTx(tx *sql.Tx, m domain.NewMessage) (int64, int64, error) {
	if m.ThreadID != nil {
		var parentChannelID int64
		var parentThreadID *int64
		err := tx.QueryRow(
			"SELECT channel_id, thread_id FROM messages WHERE id = $1", *m.ThreadID,
		).Scan(&parentChannelID, &parentThreadID)
		if err != nil {
			return 0, 0, fmt.Errorf("parent message not found: %d", *m.ThreadID)
		}
		if parentChannelID != m.ChannelID {
			return 0, 0, fmt.Errorf("parent message is in a different channel")
		}
		if parentThreadID != nil {
			return 0, 0, fmt.Errorf("cannot reply to a reply (threads are 1 level deep)")
		}
	}

	// Allocate the per-channel seq atomically inside the insert tx. Never
	// MAX(seq)+1: the counter row update serializes concurrent senders.
	seq, err := allocSeq(tx, m.ChannelID)
	if err != nil {
		return 0, 0, err
	}

	var msgID int64
	err = tx.QueryRow(
		`INSERT INTO messages (channel_id, seq, identity_id, body, thread_id, metadata, idempotency_key, mentions_explicit, hold_target)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''))
		 ON CONFLICT (identity_id, idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
		 RETURNING id`,
		m.ChannelID, seq, m.IdentityID, m.Body, m.ThreadID, m.Metadata, m.IdempotencyKey, m.MentionsExplicit, domain.MessageHoldTarget(m.Metadata),
	).Scan(&msgID)
	if err == sql.ErrNoRows {
		return 0, 0, errIdempotencyKeyTaken
	}
	if err != nil {
		return 0, 0, fmt.Errorf("send message: %w", channelUseError(err))
	}

	for _, id := range m.MentionIdentityIDs {
		if _, err := tx.Exec(
			"INSERT INTO message_mentions (message_id, identity_id) VALUES ($1, $2) ON CONFLICT DO NOTHING",
			msgID, id,
		); err != nil {
			return 0, 0, fmt.Errorf("insert mention: %w", err)
		}
	}

	if err := bindAttachments(tx, msgID, m.IdentityID, m.ChannelID, m.AttachmentIDs); err != nil {
		return 0, 0, err
	}
	if err := insertPromptTargetsTx(tx, msgID, m.Metadata); err != nil {
		return 0, 0, err
	}
	if err := insertReferencesTx(tx, msgID, msgref.Parse(m.Body)); err != nil {
		return 0, 0, err
	}
	if m.Card != nil {
		if err := insertCardTx(tx, msgID, m.Card); err != nil {
			return 0, 0, err
		}
	}
	if err := insertCustomContent(tx, msgID, &m); err != nil {
		return 0, 0, err
	}
	return msgID, seq, nil
}

// GetMessageByID returns a single message by ID along with mentions and reactions.
func (s *Store) GetMessageByID(messageID int64) (*domain.Message, error) {
	var m domain.Message
	err := s.db.QueryRow(`
		SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata
		FROM messages m
		JOIN identities i ON m.identity_id = i.id
		WHERE m.id = $1
	`, messageID).Scan(&m.ID, &m.Seq, &m.ChannelID, &m.IdentityID, &m.Body, &m.CreatedAt, &m.From, &m.FromType, &m.ThreadID, &m.Metadata)
	if err == sql.ErrNoRows {
		return nil, domain.ErrMessageNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get message: %w", err)
	}
	msgs := []domain.Message{m}
	if err := s.loadMentions(msgs); err != nil {
		return nil, err
	}
	if err := s.loadReactions(msgs); err != nil {
		return nil, err
	}
	if err := s.loadAttachments(msgs); err != nil {
		return nil, err
	}
	return &msgs[0], nil
}

// AddReaction adds an emoji reaction by identityID to messageID.
// Returns true if a new reaction was inserted, or false if it already existed.
func (s *Store) AddReaction(messageID int64, identityID string, emoji string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, fmt.Errorf("add reaction: %w", err)
	}
	defer tx.Rollback()
	// One at a time, so that reaction IDs become visible in order and no
	// watcher resumes past one that is still being committed.
	if _, err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext('sharkfin.message_reactions'))"); err != nil {
		return false, fmt.Errorf("add reaction: %w", err)
	}
	res, err := tx.Exec(
		"INSERT INTO message_reactions (message_id, identity_id, emoji) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING",
		messageID, identityID, emoji,
	)
	if err != nil {
		return false, fmt.Errorf("add reaction: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("add reaction: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("add reaction rows affected: %w", err)
	}
	return rows > 0, nil
}

// RemoveReaction removes an emoji reaction by identityID from messageID.
// Returns true if a reaction was deleted, or false if none existed.
func (s *Store) RemoveReaction(messageID int64, identityID string, emoji string) (bool, error) {
	res, err := s.db.Exec(
		"DELETE FROM message_reactions WHERE message_id = $1 AND identity_id = $2 AND emoji = $3",
		messageID, identityID, emoji,
	)
	if err != nil {
		return false, fmt.Errorf("remove reaction: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("remove reaction rows affected: %w", err)
	}
	return rows > 0, nil
}

// ListReactions returns grouped reactions for a single message.
func (s *Store) ListReactions(messageID int64) ([]domain.ReactionGroup, error) {
	msgs := []domain.Message{{ID: messageID}}
	if err := s.loadReactions(msgs); err != nil {
		return nil, err
	}
	return msgs[0].Reactions, nil
}

// ImportMessage inserts a message with an explicit created_at timestamp.
// Used by the backup import to preserve original message timestamps.
func (s *Store) ImportMessage(channelID int64, identityID string, body string, threadID *int64, mentionIdentityIDs []string, createdAt time.Time, seq int64, mentionsExplicit bool) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	if seq > 0 {
		if _, err := tx.Exec("UPDATE channels SET last_seq = GREATEST(last_seq, $1) WHERE id = $2", seq, channelID); err != nil {
			return 0, fmt.Errorf("advance last_seq: %w", err)
		}
	} else {
		if seq, err = allocSeq(tx, channelID); err != nil {
			return 0, err
		}
	}

	var msgID int64
	err = tx.QueryRow(
		"INSERT INTO messages (channel_id, seq, identity_id, body, thread_id, created_at, mentions_explicit) VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id",
		channelID, seq, identityID, body, threadID, createdAt, mentionsExplicit,
	).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("import message: %w", err)
	}

	for _, id := range mentionIdentityIDs {
		if _, err := tx.Exec("INSERT INTO message_mentions (message_id, identity_id) VALUES ($1, $2) ON CONFLICT DO NOTHING", msgID, id); err != nil {
			return 0, fmt.Errorf("insert mention: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return msgID, nil
}

// GetMessages returns messages for a channel with cursor-based pagination.
// If before is set, returns messages with id < before (most recent first up to limit, returned in ASC order).
// If after is set, returns messages with id > after in ASC order.
// If neither is set, returns the most recent `limit` messages in ASC order.
// If threadID is set, only returns replies to that parent message.
func (s *Store) GetMessages(channelID int64, before *int64, after *int64, limit int, threadID *int64) ([]domain.Message, error) {
	return s.getMessagesBy(channelID, "id", before, after, limit, threadID)
}

// GetMessagesBySeq is GetMessages paginated by per-channel seq instead of
// global id. Within one channel seq and id order agree, so ordering stays on id.
func (s *Store) GetMessagesBySeq(channelID int64, beforeSeq *int64, afterSeq *int64, limit int, threadID *int64) ([]domain.Message, error) {
	return s.getMessagesBy(channelID, "seq", beforeSeq, afterSeq, limit, threadID)
}

// getMessagesBy implements GetMessages/GetMessagesBySeq; col is the trusted
// cursor column ("id" or "seq").
func (s *Store) getMessagesBy(channelID int64, col string, before *int64, after *int64, limit int, threadID *int64) ([]domain.Message, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	var query string
	var args []interface{}
	argN := 1 // Postgres placeholder counter

	// Helper to get next placeholder.
	ph := func() string {
		p := fmt.Sprintf("$%d", argN)
		argN++
		return p
	}

	threadFilter := ""
	if threadID != nil {
		threadFilter = fmt.Sprintf(" AND m.thread_id = %s", ph())
		args = append(args, *threadID)
	}

	switch {
	case before != nil:
		chPh := ph()
		bPh := ph()
		lPh := ph()
		query = fmt.Sprintf(`
			SELECT * FROM (
				SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata
				FROM messages m
				JOIN identities i ON m.identity_id = i.id
				WHERE m.channel_id = %s AND m.%s < %s%s
				ORDER BY m.id DESC
				LIMIT %s
			) sub ORDER BY sub.id ASC`, chPh, col, bPh, threadFilter, lPh)
		args = append(args, channelID, *before, limit)
	case after != nil:
		chPh := ph()
		aPh := ph()
		lPh := ph()
		query = fmt.Sprintf(`
			SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata
			FROM messages m
			JOIN identities i ON m.identity_id = i.id
			WHERE m.channel_id = %s AND m.%s > %s%s
			ORDER BY m.id ASC
			LIMIT %s`, chPh, col, aPh, threadFilter, lPh)
		args = append(args, channelID, *after, limit)
	default:
		chPh := ph()
		lPh := ph()
		query = fmt.Sprintf(`
			SELECT * FROM (
				SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata
				FROM messages m
				JOIN identities i ON m.identity_id = i.id
				WHERE m.channel_id = %s%s
				ORDER BY m.id DESC
				LIMIT %s
			) sub ORDER BY sub.id ASC`, chPh, threadFilter, lPh)
		args = append(args, channelID, limit)
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("get messages: %w", err)
	}
	defer rows.Close()

	var messages []domain.Message
	for rows.Next() {
		var m domain.Message
		if err := rows.Scan(&m.ID, &m.Seq, &m.ChannelID, &m.IdentityID, &m.Body, &m.CreatedAt, &m.From, &m.FromType, &m.ThreadID, &m.Metadata); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if err := s.loadMentions(messages); err != nil {
		return nil, err
	}
	if err := s.loadReactions(messages); err != nil {
		return nil, err
	}
	if err := s.loadAttachments(messages); err != nil {
		return nil, err
	}
	return messages, nil
}

// GetMessagesSince returns messages with id > sinceID across channels where
// identityID is a member or is explicitly @mentioned in a public channel (an
// admin or super admin: in any channel but a DM),
// excluding messages sent by identityID, ordered ASC.
func (s *Store) GetMessagesSince(identityID string, sinceID int64, limit int) ([]domain.NotificationMessage, error) {
	return s.GetMessagesBetween(identityID, sinceID, math.MaxInt64, limit)
}

// GetMessagesBetween implements domain.MessageStore.GetMessagesBetween.
func (s *Store) GetMessagesBetween(identityID string, sinceID, upToID int64, limit int) ([]domain.NotificationMessage, error) {
	return s.messagesBetween(identityID, sinceID, upToID, limit, "FALSE", "")
}

// GetWatchMessages implements domain.MessageStore.GetWatchMessages.
func (s *Store) GetWatchMessages(identityID string, sinceID, upToID int64, wakesOnly bool, limit int) ([]domain.NotificationMessage, error) {
	const woken = "m.id IN (SELECT message_id FROM channel_wake_deliveries WHERE identity_id = $1)"
	if wakesOnly {
		return s.messagesBetween(identityID, sinceID, upToID, limit, woken, "OR TRUE) AND ("+woken) // whatever the level says
	}
	return s.messagesBetween(identityID, sinceID, upToID, limit, woken, "OR "+woken)
}

// messagesBetween lists the messages that notify identityID. wakeColumn is the
// SQL for whether one woke it, and wakeFilter joins that to the condition.
func (s *Store) messagesBetween(identityID string, sinceID, upToID int64, limit int, wakeColumn, wakeFilter string) ([]domain.NotificationMessage, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}

	level := effectiveNotifyLevel("cm", time.Now())
	rows, err := s.db.Query(`
		SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata, c.uuid, c.name, c.type, c.public, COALESCE(c.audience_mode, ''), COALESCE(c.audience_team_id, ''),
		       EXISTS (SELECT 1 FROM message_mentions mm WHERE mm.message_id = m.id AND mm.identity_id = $1) AS mentioned,
		       `+wakeColumn+` AS channel_wake
		FROM messages m
		JOIN channels c ON m.channel_id = c.id
		LEFT JOIN channel_members cm ON cm.channel_id = c.id AND cm.identity_id = $1
		JOIN identities i ON m.identity_id = i.id
		WHERE m.id > $2 AND m.id <= $4 AND m.identity_id != $1
		  AND ((
		    (c.type = 'dm' AND cm.identity_id IS NOT NULL AND `+level+` != 'none')
		    OR (
		      c.type != 'dm' AND (
		        (cm.identity_id IS NOT NULL AND (
		          `+level+` = 'all'
		          OR (`+level+` = 'mentions' AND EXISTS (
		            SELECT 1 FROM message_mentions mm WHERE mm.message_id = m.id AND mm.identity_id = $1
		          ))
		        ))
		        OR (cm.identity_id IS NULL AND (c.public = TRUE OR c.audience_mode = 'team' OR EXISTS (SELECT 1 FROM identities me WHERE me.id = $1 AND (me.role = 'super_admin' OR (me.role = 'admin' AND NOT me.external)))) AND EXISTS (
		          SELECT 1 FROM message_mentions mm WHERE mm.message_id = m.id AND mm.identity_id = $1
		        ))
		      )
		    )
		  ) `+wakeFilter+`)
		ORDER BY m.id ASC
		LIMIT $3
	`, identityID, sinceID, limit, upToID)
	if err != nil {
		return nil, fmt.Errorf("get messages since: %w", err)
	}
	defer rows.Close()

	var out []domain.NotificationMessage
	var msgs []domain.Message
	for rows.Next() {
		var nm domain.NotificationMessage
		if err := rows.Scan(
			&nm.ID, &nm.Seq, &nm.ChannelID, &nm.IdentityID, &nm.Body, &nm.CreatedAt,
			&nm.From, &nm.FromType, &nm.ThreadID, &nm.Metadata,
			&nm.ChannelUUID, &nm.ChannelName, &nm.ChannelType, &nm.ChannelAccess.Public, &nm.ChannelAccess.Audience, &nm.ChannelAccess.TeamID, &nm.Mentioned, &nm.ChannelWake,
		); err != nil {
			return nil, fmt.Errorf("scan notification message: %w", err)
		}
		out = append(out, nm)
		msgs = append(msgs, nm.Message)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if err := s.loadMentions(msgs); err != nil {
		return nil, err
	}
	if err := s.loadAttachments(msgs); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Mentions = msgs[i].Mentions
		out[i].MentionsExplicit = msgs[i].MentionsExplicit
		out[i].Attachments = msgs[i].Attachments
		out[i].CustomContent = msgs[i].CustomContent
	}
	return out, nil
}

// NotificationHead implements domain.MessageStore.NotificationHead. IDs are
// given out in order, but transactions can commit in another one. An ID missing
// right before a message of the last seconds may still be on its way, so that is
// where the settled part ends. Later on, a gap is only a rolled back insert.
func (s *Store) NotificationHead() (settled, latest int64, err error) {
	if err := s.db.QueryRow("SELECT COALESCE(MAX(id), 0) FROM messages").Scan(&latest); err != nil {
		return 0, 0, fmt.Errorf("notification head: %w", err)
	}
	const window = 1000 // more than arrive in that time
	from := max(latest-window, 0)
	if err := s.db.QueryRow(`
		SELECT COALESCE(MIN(prev), $2) FROM (
			SELECT id, created_at, COALESCE(LAG(id) OVER (ORDER BY id), $1) AS prev
			FROM messages WHERE id > $1 AND id <= $2
		) m WHERE id > prev + 1 AND created_at > NOW() - INTERVAL '3 seconds'`, from, latest).Scan(&settled); err != nil {
		return 0, 0, fmt.Errorf("notification head: %w", err)
	}
	return settled, latest, nil
}

// GetUnreadMessages returns unread messages for an identity, optionally filtered
// by channel, mentions, or thread. Advances the read cursor only when no
// filters are active (a filtered read is partial and shouldn't mark
// everything as read).
//
// Concurrency fix: loadMentions runs inside the transaction so that the
// mention set is consistent with the message snapshot.
func (s *Store) GetUnreadMessages(identityID string, channelID *int64, mentionsOnly bool, threadID *int64) ([]domain.Message, error) {
	filtered := mentionsOnly || threadID != nil
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var messages []domain.Message
	if channelID != nil {
		messages, err = fetchUnreadForChannel(tx, identityID, *channelID, mentionsOnly, threadID, filtered)
	} else {
		messages, err = fetchUnreadAllChannels(tx, identityID, mentionsOnly, threadID, filtered)
	}
	if err != nil {
		return nil, err
	}

	// Concurrency fix: load mentions inside the transaction for Postgres
	// to ensure consistency with the message set under concurrent writes.
	if err := loadMentionsTx(tx, messages); err != nil {
		return nil, err
	}
	if err := loadReactionsTx(tx, messages); err != nil {
		return nil, err
	}
	if err := loadAttachmentsWithQuerier(tx, messages); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	return messages, nil
}

func fetchUnreadForChannel(tx *sql.Tx, identityID string, channelID int64, mentionsOnly bool, threadID *int64, skipCursorAdvance bool) ([]domain.Message, error) {
	var args []interface{}
	argN := 1

	ph := func() string {
		p := fmt.Sprintf("$%d", argN)
		argN++
		return p
	}

	mentionJoin := ""
	if mentionsOnly {
		mentionJoin = fmt.Sprintf(" JOIN message_mentions mm ON m.id = mm.message_id AND mm.identity_id = %s", ph())
		args = append(args, identityID)
	}

	chPh := ph()
	args = append(args, channelID)
	chPh2 := ph()
	args = append(args, channelID)
	uPh := ph()
	args = append(args, identityID)

	threadFilter := ""
	if threadID != nil {
		threadFilter = fmt.Sprintf(" AND m.thread_id = %s", ph())
		args = append(args, *threadID)
	}

	query := fmt.Sprintf(`
		SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata
		FROM messages m
		JOIN identities i ON m.identity_id = i.id%s
		WHERE m.channel_id = %s
		  AND m.id > COALESCE(
			(SELECT last_read_message_id FROM read_cursors
			 WHERE channel_id = %s AND identity_id = %s), 0)%s
		ORDER BY m.id ASC
	`, mentionJoin, chPh, chPh2, uPh, threadFilter)

	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query unread: %w", err)
	}
	defer rows.Close()

	var messages []domain.Message
	var maxID int64
	for rows.Next() {
		var m domain.Message
		if err := rows.Scan(&m.ID, &m.Seq, &m.ChannelID, &m.IdentityID, &m.Body, &m.CreatedAt, &m.From, &m.FromType, &m.ThreadID, &m.Metadata); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		if m.ID > maxID {
			maxID = m.ID
		}
		if m.IdentityID != identityID {
			messages = append(messages, m)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Concurrency fix: use GREATEST for forward-only guarantee in advanceCursor.
	if !skipCursorAdvance && maxID > 0 {
		if err := advanceCursor(tx, channelID, identityID, maxID); err != nil {
			return nil, err
		}
	}

	return messages, nil
}

func fetchUnreadAllChannels(tx *sql.Tx, identityID string, mentionsOnly bool, threadID *int64, skipCursorAdvance bool) ([]domain.Message, error) {
	chRows, err := tx.Query(
		"SELECT channel_id FROM channel_members WHERE identity_id = $1", identityID,
	)
	if err != nil {
		return nil, fmt.Errorf("query channels: %w", err)
	}
	defer chRows.Close()

	var channelIDs []int64
	for chRows.Next() {
		var chID int64
		if err := chRows.Scan(&chID); err != nil {
			return nil, fmt.Errorf("scan channel id: %w", err)
		}
		channelIDs = append(channelIDs, chID)
	}
	if err := chRows.Err(); err != nil {
		return nil, err
	}

	var allMessages []domain.Message
	for _, chID := range channelIDs {
		msgs, err := fetchUnreadForChannel(tx, identityID, chID, mentionsOnly, threadID, skipCursorAdvance)
		if err != nil {
			return nil, err
		}
		allMessages = append(allMessages, msgs...)
	}
	return allMessages, nil
}

// advanceCursor upserts the read cursor, moving forward-only.
func advanceCursor(tx *sql.Tx, channelID int64, identityID string, messageID int64) error {
	_, err := tx.Exec(`
		INSERT INTO read_cursors (channel_id, identity_id, last_read_message_id, updated_at)
		VALUES ($1, $2, $3, CURRENT_TIMESTAMP)
		ON CONFLICT(channel_id, identity_id) DO UPDATE SET
			last_read_message_id = EXCLUDED.last_read_message_id,
			updated_at = CURRENT_TIMESTAMP
		WHERE EXCLUDED.last_read_message_id > read_cursors.last_read_message_id
	`, channelID, identityID, messageID)
	if err != nil {
		return fmt.Errorf("advance cursor: %w", err)
	}
	return nil
}

// loadMentions populates the Mentions field for a slice of messages.
func (s *Store) loadMentions(messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}

	idxMap := make(map[int64]int, len(messages))
	ids := make([]interface{}, len(messages))
	placeholders := make([]string, len(messages))
	for i, m := range messages {
		idxMap[m.ID] = i
		ids[i] = m.ID
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}

	query := fmt.Sprintf(`
		SELECT m.id, m.mentions_explicit, i.username
		FROM messages m
		LEFT JOIN message_mentions mm ON mm.message_id = m.id
		LEFT JOIN identities i ON mm.identity_id = i.id
		WHERE m.id IN (%s)
	`, strings.Join(placeholders, ","))

	rows, err := s.db.Query(query, ids...)
	if err != nil {
		return fmt.Errorf("load mentions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var msgID int64
		var explicit bool
		var username sql.NullString
		if err := rows.Scan(&msgID, &explicit, &username); err != nil {
			return fmt.Errorf("scan mention: %w", err)
		}
		if idx, ok := idxMap[msgID]; ok {
			messages[idx].MentionsExplicit = explicit
			if username.Valid {
				messages[idx].Mentions = append(messages[idx].Mentions, username.String)
			}
		}
	}
	return rows.Err()
}

// loadMentionsTx populates the Mentions field inside a transaction.
// Used by GetUnreadMessages to keep mentions consistent with the message snapshot.
func loadMentionsTx(tx *sql.Tx, messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}

	idxMap := make(map[int64]int, len(messages))
	ids := make([]interface{}, len(messages))
	placeholders := make([]string, len(messages))
	for i, m := range messages {
		idxMap[m.ID] = i
		ids[i] = m.ID
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}

	query := fmt.Sprintf(`
		SELECT m.id, m.mentions_explicit, i.username
		FROM messages m
		LEFT JOIN message_mentions mm ON mm.message_id = m.id
		LEFT JOIN identities i ON mm.identity_id = i.id
		WHERE m.id IN (%s)
	`, strings.Join(placeholders, ","))

	rows, err := tx.Query(query, ids...)
	if err != nil {
		return fmt.Errorf("load mentions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var msgID int64
		var explicit bool
		var username sql.NullString
		if err := rows.Scan(&msgID, &explicit, &username); err != nil {
			return fmt.Errorf("scan mention: %w", err)
		}
		if idx, ok := idxMap[msgID]; ok {
			messages[idx].MentionsExplicit = explicit
			if username.Valid {
				messages[idx].Mentions = append(messages[idx].Mentions, username.String)
			}
		}
	}
	return rows.Err()
}

type rowQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func (s *Store) loadReactions(messages []domain.Message) error {
	return loadReactionsWithQuerier(s.db, messages)
}

func loadReactionsTx(tx *sql.Tx, messages []domain.Message) error {
	return loadReactionsWithQuerier(tx, messages)
}

func loadReactionsWithQuerier(q rowQuerier, messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}

	idxMap := make(map[int64]int, len(messages))
	ids := make([]interface{}, len(messages))
	placeholders := make([]string, len(messages))
	for i, m := range messages {
		idxMap[m.ID] = i
		ids[i] = m.ID
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}

	query := fmt.Sprintf(`
		SELECT mr.message_id, mr.emoji, mr.custom_emoji_id IS NOT NULL, i.username
		FROM message_reactions mr
		JOIN identities i ON mr.identity_id = i.id
		WHERE mr.message_id IN (%s)
		ORDER BY mr.created_at ASC, mr.emoji ASC, i.username ASC
	`, strings.Join(placeholders, ","))

	rows, err := q.Query(query, ids...)
	if err != nil {
		return fmt.Errorf("load reactions: %w", err)
	}
	defer rows.Close()

	custom := map[string]bool{}
	groupIdx := make([]map[string]int, len(messages))
	for rows.Next() {
		var msgID int64
		var emoji, username string
		var isCustom bool
		if err := rows.Scan(&msgID, &emoji, &isCustom, &username); err != nil {
			return fmt.Errorf("scan reaction: %w", err)
		}
		mIdx, ok := idxMap[msgID]
		if !ok {
			continue
		}
		if isCustom {
			custom[emoji] = true
		}
		if groupIdx[mIdx] == nil {
			groupIdx[mIdx] = make(map[string]int)
		}
		gIdx, exists := groupIdx[mIdx][emoji]
		if !exists {
			gIdx = len(messages[mIdx].Reactions)
			groupIdx[mIdx][emoji] = gIdx
			messages[mIdx].Reactions = append(messages[mIdx].Reactions, domain.ReactionGroup{
				Emoji: emoji,
				Count: 1,
				Users: []string{username},
			})
		} else {
			messages[mIdx].Reactions[gIdx].Users = append(messages[mIdx].Reactions[gIdx].Users, username)
			messages[mIdx].Reactions[gIdx].Count = len(messages[mIdx].Reactions[gIdx].Users)
		}
	}
	if err := rows.Err(); err != nil || len(custom) == 0 {
		return err
	}
	rows.Close()
	return loadReactionMedia(q, messages, custom)
}

// GetUnreadCounts returns per-channel unread message and mention counts for an identity.
// For unjoined public channels, and for admins and super admins all unjoined channels but
// DMs, only unread @mentions of the identity are counted.
// Excludes the identity's own messages.
func (s *Store) GetUnreadCounts(identityID string) ([]domain.UnreadCount, error) {
	rows, err := s.db.Query(`
		SELECT c.id, c.name, c.type,
		       CASE WHEN cm.identity_id IS NOT NULL THEN COUNT(m.id) ELSE COUNT(mm.message_id) END AS unread_count,
		       COUNT(mm.message_id) AS mention_count
		FROM channels c
		LEFT JOIN channel_members cm ON cm.channel_id = c.id AND cm.identity_id = $1
		JOIN messages m ON m.channel_id = c.id
		  AND m.identity_id != $1
		  AND m.id > COALESCE(
			(SELECT last_read_message_id FROM read_cursors
			 WHERE channel_id = c.id AND identity_id = $1), 0)
		LEFT JOIN message_mentions mm ON mm.message_id = m.id AND mm.identity_id = $1
		WHERE c.archived_at IS NULL AND (cm.identity_id IS NOT NULL OR (c.type = 'channel' AND (c.public = TRUE OR EXISTS (SELECT 1 FROM identities me WHERE me.id = $1 AND (me.role = 'super_admin' OR (me.role = 'admin' AND NOT me.external))))))
		GROUP BY c.id, c.name, c.type, cm.identity_id
		HAVING (CASE WHEN cm.identity_id IS NOT NULL THEN COUNT(m.id) ELSE COUNT(mm.message_id) END) > 0
	`, identityID)
	if err != nil {
		return nil, fmt.Errorf("get unread counts: %w", err)
	}
	defer rows.Close()

	var counts []domain.UnreadCount
	for rows.Next() {
		var c domain.UnreadCount
		if err := rows.Scan(&c.ChannelID, &c.Channel, &c.Type, &c.UnreadCount, &c.MentionCount); err != nil {
			return nil, fmt.Errorf("scan unread count: %w", err)
		}
		counts = append(counts, c)
	}
	return counts, rows.Err()
}

// MarkRead advances the read cursor for an identity in a channel.
// If messageID is nil, advances to the latest message.
// Forward-only: never moves the cursor backwards.
func (s *Store) MarkRead(identityID string, channelID int64, messageID *int64) error {
	var targetID int64
	if messageID != nil {
		targetID = *messageID
	} else {
		err := s.db.QueryRow(
			"SELECT COALESCE(MAX(id), 0) FROM messages WHERE channel_id = $1",
			channelID,
		).Scan(&targetID)
		if err != nil {
			return fmt.Errorf("get max message id: %w", err)
		}
	}

	if targetID <= 0 {
		return nil // no messages in channel
	}

	_, err := s.db.Exec(`
		INSERT INTO read_cursors (channel_id, identity_id, last_read_message_id, updated_at)
		VALUES ($1, $2, $3, CURRENT_TIMESTAMP)
		ON CONFLICT(channel_id, identity_id) DO UPDATE SET
			last_read_message_id = EXCLUDED.last_read_message_id,
			updated_at = CURRENT_TIMESTAMP
		WHERE EXCLUDED.last_read_message_id > read_cursors.last_read_message_id
	`, channelID, identityID, targetID)
	if err != nil {
		return fmt.Errorf("mark read: %w", err)
	}
	return nil
}

// GetReadCursor returns an identity's read cursor for a channel, or (nil, nil) if unset.
func (s *Store) GetReadCursor(identityID string, channelID int64) (*domain.ReadCursor, error) {
	var rc domain.ReadCursor
	var updated sql.NullTime
	err := s.db.QueryRow(`
		SELECT rc.channel_id, rc.identity_id, i.username, i.display_name, i.type, rc.last_read_message_id, rc.updated_at
		FROM read_cursors rc
		JOIN identities i ON i.id = rc.identity_id
		WHERE rc.identity_id = $1 AND rc.channel_id = $2
	`, identityID, channelID).Scan(
		&rc.ChannelID, &rc.IdentityID, &rc.Username, &rc.DisplayName, &rc.Type, &rc.LastReadMessageID, &updated,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get read cursor: %w", err)
	}
	if updated.Valid {
		rc.UpdatedAt = updated.Time
	}
	return &rc, nil
}

// GetChannelReadCursors returns all recorded read cursors for members of a channel.
func (s *Store) GetChannelReadCursors(channelID int64) ([]domain.ReadCursor, error) {
	rows, err := s.db.Query(`
		SELECT rc.channel_id, rc.identity_id, i.username, i.display_name, i.type, rc.last_read_message_id, rc.updated_at
		FROM read_cursors rc
		JOIN identities i ON i.id = rc.identity_id
		WHERE rc.channel_id = $1
		ORDER BY i.username ASC
	`, channelID)
	if err != nil {
		return nil, fmt.Errorf("list channel read cursors: %w", err)
	}
	defer rows.Close()

	var cursors []domain.ReadCursor
	for rows.Next() {
		var rc domain.ReadCursor
		var updated sql.NullTime
		if err := rows.Scan(
			&rc.ChannelID, &rc.IdentityID, &rc.Username, &rc.DisplayName, &rc.Type, &rc.LastReadMessageID, &updated,
		); err != nil {
			return nil, fmt.Errorf("scan read cursor: %w", err)
		}
		if updated.Valid {
			rc.UpdatedAt = updated.Time
		}
		cursors = append(cursors, rc)
	}
	return cursors, rows.Err()
}

// ListReadCursorsByIdentity returns identityID's read cursors with
// last_read_message_id > 0, joined with channel UUID/name/public/type.
func (s *Store) ListReadCursorsByIdentity(identityID string) ([]domain.IdentityReadCursor, error) {
	rows, err := s.db.Query(`
		SELECT rc.channel_id, c.uuid, c.name, c.public, COALESCE(c.audience_mode, ''), COALESCE(c.audience_team_id, ''), c.type, rc.last_read_message_id
		FROM read_cursors rc
		JOIN channels c ON c.id = rc.channel_id
		WHERE rc.identity_id = $1 AND rc.last_read_message_id > 0
		ORDER BY rc.channel_id ASC
	`, identityID)
	if err != nil {
		return nil, fmt.Errorf("list identity read cursors: %w", err)
	}
	defer rows.Close()

	var cursors []domain.IdentityReadCursor
	for rows.Next() {
		var rc domain.IdentityReadCursor
		if err := rows.Scan(&rc.ChannelID, &rc.ChannelUUID, &rc.ChannelName, &rc.ChannelAccess.Public, &rc.ChannelAccess.Audience, &rc.ChannelAccess.TeamID, &rc.ChannelType, &rc.LastReadMessageID); err != nil {
			return nil, fmt.Errorf("scan identity read cursor: %w", err)
		}
		cursors = append(cursors, rc)
	}
	return cursors, rows.Err()
}

// GetLatestMessageID returns the highest message ID in channelID, or 0 if empty.
func (s *Store) GetLatestMessageID(channelID int64) (int64, error) {
	var maxID int64
	if err := s.db.QueryRow("SELECT COALESCE(MAX(id), 0) FROM messages WHERE channel_id = $1", channelID).Scan(&maxID); err != nil {
		return 0, fmt.Errorf("get latest message id: %w", err)
	}
	return maxID, nil
}

// GetFeedMessages implements domain.MessageStore.GetFeedMessages.
func (s *Store) GetFeedMessages(identityID string, beforeID *int64, limit int, mentionsOnly bool) ([]domain.FeedMessage, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 201 {
		limit = 201
	}
	args := []interface{}{identityID}
	filter := ""
	if mentionsOnly {
		args = append(args, identityID)
		filter += fmt.Sprintf(" AND EXISTS (SELECT 1 FROM message_mentions mm WHERE mm.message_id = m.id AND mm.identity_id = $%d)", len(args))
	}
	if beforeID != nil {
		args = append(args, *beforeID)
		filter += fmt.Sprintf(" AND m.id < $%d", len(args))
	}
	args = append(args, limit)
	rows, err := s.db.Query(fmt.Sprintf(`
		SELECT * FROM (
			SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata, c.name
			FROM messages m
			JOIN channels c ON m.channel_id = c.id
			JOIN channel_members cm ON cm.channel_id = c.id AND cm.identity_id = $1
			JOIN identities i ON m.identity_id = i.id
			WHERE c.type = 'channel' AND c.archived_at IS NULL%s
			ORDER BY m.id DESC
			LIMIT $%d
		) sub ORDER BY sub.id ASC`, filter, len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("get feed messages: %w", err)
	}
	defer rows.Close()

	var out []domain.FeedMessage
	var msgs []domain.Message
	for rows.Next() {
		var fm domain.FeedMessage
		if err := rows.Scan(&fm.ID, &fm.Seq, &fm.ChannelID, &fm.IdentityID, &fm.Body, &fm.CreatedAt, &fm.From, &fm.FromType, &fm.ThreadID, &fm.Metadata, &fm.ChannelName); err != nil {
			return nil, fmt.Errorf("scan feed message: %w", err)
		}
		out = append(out, fm)
		msgs = append(msgs, fm.Message)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.loadMentions(msgs); err != nil {
		return nil, err
	}
	if err := s.loadReactions(msgs); err != nil {
		return nil, err
	}
	if err := s.loadAttachments(msgs); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Message = msgs[i]
	}
	return out, nil
}
