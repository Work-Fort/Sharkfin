// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/msgref"
	"github.com/Work-Fort/sharkfin/pkg/seqrewrite"
)

// sentAtKey is messages.created_at, of the table with the given alias, as text that
// sorts by time. SQLite's own default and the driver write the same time in
// different ways.
func sentAtKey(table string) string {
	at := "replace(CAST(" + table + ".created_at AS TEXT), ' +0000 UTC', '')"
	return "CASE WHEN instr(" + at + ", '.') > 0 THEN rtrim(rtrim(" + at + ", '0'), '.') ELSE " + at + " END"
}

// referencedChannel returns the ID of the channel that ref leads to now, as
// GetChannelByRef does, or 0.
func referencedChannel(tx *sql.Tx, ref string) (int64, error) {
	var id int64
	if _, err := uuid.Parse(ref); err == nil {
		err := tx.QueryRow("SELECT id FROM channels WHERE uuid = ?", strings.ToLower(ref)).Scan(&id)
		if err == nil {
			return id, nil
		}
		if err != sql.ErrNoRows {
			return 0, fmt.Errorf("resolve channel: %w", err)
		}
	}
	err := tx.QueryRow("SELECT id FROM channels WHERE name = ?", ref).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, fmt.Errorf("resolve channel: %w", err)
	}
	return aliasOwner(tx, domain.NormalizeChannelAlias(ref))
}

// insertReferencesTx resolves refs in the message to other messages that exist now.
func insertReferencesTx(tx *sql.Tx, messageID int64, refs []msgref.Ref) error {
	for ref, seqs := range msgref.SeqsByChannel(refs) {
		channelID, err := referencedChannel(tx, ref)
		if err != nil {
			return err
		}
		if channelID == 0 {
			continue
		}
		list, err := json.Marshal(seqs)
		if err != nil {
			return fmt.Errorf("encode references: %w", err)
		}
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO message_references (source_message_id, target_channel_id, target_seq)
			SELECT ?, channel_id, seq FROM messages
			WHERE channel_id = ? AND id <> ? AND seq IN (SELECT value FROM json_each(?))`,
			messageID, channelID, messageID, string(list)); err != nil {
			return fmt.Errorf("insert references: %w", err)
		}
	}
	return nil
}

// editReferencesTx follows an edit of a message's body: links that stay keep what
// they were resolved to.
func editReferencesTx(tx *sql.Tx, messageID int64, before, after string) error {
	edit := msgref.Diff(before, after)
	for _, r := range edit.Removed {
		// The table has no names, so another link to the same number that stays
		// needs a look at where both lead.
		keep := map[int64]bool{}
		others := false
		for _, k := range edit.Kept {
			if k.Seq != r.Seq {
				continue
			}
			others = true
			id, err := referencedChannel(tx, k.Channel)
			if err != nil {
				return err
			}
			keep[id] = true
		}
		if !others {
			if _, err := tx.Exec("DELETE FROM message_references WHERE source_message_id = ? AND target_seq = ?", messageID, r.Seq); err != nil {
				return fmt.Errorf("delete reference: %w", err)
			}
			continue
		}
		id, err := referencedChannel(tx, r.Channel)
		if err != nil {
			return err
		}
		if keep[id] {
			continue
		}
		if _, err := tx.Exec("DELETE FROM message_references WHERE source_message_id = ? AND target_channel_id = ? AND target_seq = ?", messageID, id, r.Seq); err != nil {
			return fmt.Errorf("delete reference: %w", err)
		}
	}
	return insertReferencesTx(tx, messageID, edit.Added)
}

// ListMessageReferences implements domain.MessageStore.ListMessageReferences.
func (s *Store) ListMessageReferences(q domain.MessageReferenceQuery) (domain.MessageReferencePage, error) {
	var page domain.MessageReferencePage
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return page, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var target domain.MessagePosition
	err = tx.QueryRow("SELECT m.id, "+sentAtKey("m")+" FROM messages m WHERE m.channel_id = ? AND m.seq = ?", q.TargetChannelID, q.TargetSeq).Scan(&target.ID, &target.SentAt)
	if err == sql.ErrNoRows {
		return page, domain.ErrMessageNotFound
	}
	if err != nil {
		return page, fmt.Errorf("get referenced message: %w", err)
	}
	channels, err := referencingChannels(tx, q)
	if err != nil || len(channels) == 0 {
		return page, err
	}
	in, ids := channelIDs(channels)
	args := append([]any{q.TargetChannelID, q.TargetSeq, target.SentAt, target.ID}, ids...)
	beyond, direction, after := ">", "ASC", ""
	if q.NewestFirst {
		beyond, direction = "<", "DESC"
	}
	if q.After != nil {
		after = " AND (" + sentAtKey("m") + ", m.id) " + beyond + " (?, ?)"
		args = append(args, q.After.SentAt, q.After.ID)
	}
	args = append(args, q.Limit+1)
	rows, err := tx.Query(`
		SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata, `+sentAtKey("m")+` AS sent_key
		FROM message_references r
		JOIN messages m ON m.id = r.source_message_id
		JOIN identities i ON i.id = m.identity_id
		WHERE r.target_channel_id = ? AND r.target_seq = ?
			AND (`+sentAtKey("m")+`, m.id) > (?, ?)
			AND m.channel_id IN (`+in+`)`+after+`
		ORDER BY sent_key `+direction+`, m.id `+direction+`
		LIMIT ?`, args...)
	if err != nil {
		return page, fmt.Errorf("list references: %w", err)
	}
	defer rows.Close()
	var msgs []domain.Message
	var last domain.MessagePosition
	for rows.Next() {
		if len(msgs) == q.Limit {
			page.Next = &last
			break
		}
		var m domain.Message
		if err := rows.Scan(&m.ID, &m.Seq, &m.ChannelID, &m.IdentityID, &m.Body, &m.CreatedAt, &m.From, &m.FromType, &m.ThreadID, &m.Metadata, &last.SentAt); err != nil {
			return page, fmt.Errorf("scan reference: %w", err)
		}
		last.ID = m.ID
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return page, fmt.Errorf("list references: %w", err)
	}
	rows.Close()
	if err := loadMentions(tx, msgs); err != nil {
		return page, err
	}
	if err := loadReactions(tx, msgs); err != nil {
		return page, err
	}
	if err := loadAttachments(tx, msgs); err != nil {
		return page, err
	}
	for _, m := range msgs {
		page.References = append(page.References, domain.MessageReference{Message: m, Channel: channels[m.ChannelID]})
	}
	return page, nil
}

// referencingChannels returns the channels with a link to q's target that q's
// identity may read.
func referencingChannels(tx *sql.Tx, q domain.MessageReferenceQuery) (map[int64]domain.Channel, error) {
	rows, err := tx.Query(`
		SELECT `+channelSelectCols+`, cm.identity_id IS NOT NULL
		FROM channels c
		LEFT JOIN channels p ON c.parent_id = p.id
		LEFT JOIN channel_members cm ON cm.channel_id = c.id AND cm.identity_id = ?
		WHERE c.id IN (
			SELECT m.channel_id FROM message_references r JOIN messages m ON m.id = r.source_message_id
			WHERE r.target_channel_id = ? AND r.target_seq = ?)`, q.IdentityID, q.TargetChannelID, q.TargetSeq)
	if err != nil {
		return nil, fmt.Errorf("list channels with references: %w", err)
	}
	defer rows.Close()
	out := map[int64]domain.Channel{}
	for rows.Next() {
		var member bool
		ch, err := scanChannel(func(dest ...any) error { return rows.Scan(append(dest, &member)...) })
		if err != nil {
			return nil, fmt.Errorf("scan channel with references: %w", err)
		}
		if q.Readable(&ch, member) {
			out[ch.ID] = ch
		}
	}
	return out, rows.Err()
}

// ListStoredReferences implements domain.MessageStore.ListStoredReferences.
func (s *Store) ListStoredReferences() ([]domain.StoredReference, error) {
	rows, err := s.db.Query(`
		SELECT r.source_message_id, c.uuid, r.target_seq
		FROM message_references r JOIN channels c ON c.id = r.target_channel_id
		ORDER BY r.source_message_id, r.target_channel_id, r.target_seq`)
	if err != nil {
		return nil, fmt.Errorf("list stored references: %w", err)
	}
	defer rows.Close()
	var out []domain.StoredReference
	for rows.Next() {
		var r domain.StoredReference
		if err := rows.Scan(&r.SourceMessageID, &r.TargetChannelUUID, &r.TargetSeq); err != nil {
			return nil, fmt.Errorf("scan stored reference: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ImportMessageReferences implements domain.BackupStore.ImportMessageReferences.
func (s *Store) ImportMessageReferences(refs []domain.StoredReference) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	for _, r := range refs {
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO message_references (source_message_id, target_channel_id, target_seq)
			SELECT ?, id, ? FROM channels WHERE uuid = ?`, r.SourceMessageID, r.TargetSeq, strings.ToLower(r.TargetChannelUUID)); err != nil {
			return fmt.Errorf("import reference: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// BackfillMessageReferences implements domain.BackupStore.BackfillMessageReferences.
func (s *Store) BackfillMessageReferences() error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	if err := backfillReferencesTx(tx, time.Time{}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// backfillReferences is the migration after 067_message_references.sql.
var backfillReferences = goose.NewGoMigration(68, &goose.GoFunc{RunTx: func(_ context.Context, tx *sql.Tx) error {
	// Before messages had numbers, N was a global ID. "sharkfin admin rewrite-refs"
	// changes those; until it has run, N says nothing in messages that old.
	var numbered time.Time
	var rewritten int
	if err := tx.QueryRow("SELECT COUNT(*) FROM settings WHERE key = ?", seqrewrite.GuardSetting).Scan(&rewritten); err != nil {
		return fmt.Errorf("read setting: %w", err)
	}
	if rewritten == 0 {
		if err := tx.QueryRow("SELECT tstamp FROM goose_db_version WHERE version_id = 29 ORDER BY id DESC LIMIT 1").Scan(&numbered); err != nil && err != sql.ErrNoRows {
			return fmt.Errorf("read when messages got numbers: %w", err)
		}
	}
	return backfillReferencesTx(tx, numbered)
}}, &goose.GoFunc{RunTx: func(_ context.Context, tx *sql.Tx) error {
	_, err := tx.Exec("DELETE FROM message_references")
	return err
}})

// backfillBatch is how many messages the backfill holds in memory.
const backfillBatch = 500

// backfillReferencesTx resolves the links to earlier messages whose channel is
// beyond doubt, in messages sent after the given time.
func backfillReferencesTx(tx *sql.Tx, sentAfter time.Time) error {
	history, err := referenceHistory(tx)
	if err != nil {
		return err
	}
	type source struct {
		id   int64
		body string
		at   time.Time
	}
	var lastID int64
	for {
		rows, err := tx.Query("SELECT id, body, created_at FROM messages WHERE id > ? AND body LIKE '%#%' ORDER BY id LIMIT ?", lastID, backfillBatch)
		if err != nil {
			return fmt.Errorf("list messages to backfill: %w", err)
		}
		var batch []source
		for rows.Next() {
			var m source
			if err := rows.Scan(&m.id, &m.body, &m.at); err != nil {
				rows.Close()
				return fmt.Errorf("scan message to backfill: %w", err)
			}
			batch = append(batch, m)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("list messages to backfill: %w", err)
		}
		for _, m := range batch {
			lastID = m.id
			if !m.at.After(sentAfter) {
				continue
			}
			for ref, seqs := range msgref.SeqsByChannel(msgref.Parse(m.body)) {
				channelID, ok := history.Resolve(ref, m.at)
				if !ok {
					continue
				}
				list, err := json.Marshal(seqs)
				if err != nil {
					return fmt.Errorf("encode references: %w", err)
				}
				if _, err := tx.Exec(`
					INSERT OR IGNORE INTO message_references (source_message_id, target_channel_id, target_seq)
					SELECT m.id, t.channel_id, t.seq
					FROM messages m JOIN messages t ON t.channel_id = ? AND t.seq IN (SELECT value FROM json_each(?))
					WHERE m.id = ? AND (`+sentAtKey("t")+`, t.id) < (`+sentAtKey("m")+`, m.id)`,
					channelID, string(list), m.id); err != nil {
					return fmt.Errorf("backfill references: %w", err)
				}
			}
		}
		if len(batch) < backfillBatch {
			return nil
		}
	}
}

// referenceHistory reads the names, aliases and UUIDs of all channels.
func referenceHistory(tx *sql.Tx) (*msgref.History, error) {
	var names []msgref.Name
	uuids := map[string]int64{}
	// Two queries: in a UNION, SQLite loses that created_at is a time.
	channels, err := tx.Query("SELECT id, uuid, name FROM channels")
	if err != nil {
		return nil, fmt.Errorf("list channel names: %w", err)
	}
	defer channels.Close()
	for channels.Next() {
		var n msgref.Name
		var chUUID string
		if err := channels.Scan(&n.ChannelID, &chUUID, &n.Name); err != nil {
			return nil, fmt.Errorf("scan channel name: %w", err)
		}
		uuids[strings.ToLower(chUUID)] = n.ChannelID
		names = append(names, n)
	}
	if err := channels.Err(); err != nil {
		return nil, fmt.Errorf("list channel names: %w", err)
	}
	channels.Close()

	aliases, err := tx.Query("SELECT channel_id, alias, created_at FROM channel_aliases")
	if err != nil {
		return nil, fmt.Errorf("list channel aliases: %w", err)
	}
	defer aliases.Close()
	for aliases.Next() {
		var n msgref.Name
		if err := aliases.Scan(&n.ChannelID, &n.Name, &n.AliasSince); err != nil {
			return nil, fmt.Errorf("scan channel alias: %w", err)
		}
		names = append(names, n)
	}
	if err := aliases.Err(); err != nil {
		return nil, fmt.Errorf("list channel aliases: %w", err)
	}
	return msgref.NewHistory(names, uuids), nil
}
