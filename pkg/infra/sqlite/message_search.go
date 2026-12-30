// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/messagesearch"
)

// searchTime is created_at as text that sorts by the instant: UTC with nine
// digits of a second, whichever way it was stored.
const (
	searchTimeText   = `replace(replace(replace(CAST(m.created_at AS TEXT), ' +0000 UTC', ''), 'T', ' '), 'Z', '')`
	searchTime       = `substr(` + searchTimeText + ` || CASE WHEN instr(` + searchTimeText + `, '.') > 0 THEN '' ELSE '.' END || '000000000', 1, 29)`
	searchTimeLayout = "2006-01-02 15:04:05.000000000"
)

// indexBatch is how many messages IndexMessages does at once. There is only one
// connection, which nothing else can use meanwhile.
const indexBatch = 200

// SearchMessages implements domain.MessageStore.SearchMessages.
func (s *Store) SearchMessages(ctx context.Context, q domain.MessageSearchQuery) (domain.MessageSearchPage, error) {
	channels, err := s.searchChannels(ctx, q)
	if err != nil {
		return domain.MessageSearchPage{}, err
	}
	in, ids := channelIDs(channels)
	where, args := "m.channel_id IN ("+in+")", ids
	add := func(cond string, vals ...any) {
		where += " AND " + cond
		args = append(args, vals...)
	}
	if q.From != "" {
		add("i.username = ?", q.From)
	}
	if !q.After.IsZero() {
		add(searchTime+" > ?", q.After.UTC().Format(searchTimeLayout))
	}
	if !q.Before.IsZero() {
		add(searchTime+" < ?", q.Before.UTC().Format(searchTimeLayout))
	}
	preselected := "SELECT rowid FROM message_search WHERE message_search MATCH ? UNION ALL SELECT message_id FROM message_search_pending"
	if messagesearch.MayMatchRedaction(q.Tokens) {
		preselected += " UNION ALL SELECT message_id FROM message_custom_emojis UNION ALL SELECT message_id FROM message_stickers"
	}
	// Words have only letters, marks and numbers, so quoted ones are no syntax.
	add("m.id IN ("+preselected+")", `"`+strings.Join(q.Tokens, `" "`)+`"`)

	return messagesearch.Collect(ctx, q, messagesearch.Source{
		Channels: channels,
		Candidates: func(beyond *domain.MessageSearchCursor, n int) ([]domain.Message, error) {
			where, args := where, args[:len(args):len(args)]
			if beyond != nil {
				where += " AND (" + searchTime + ", m.id) < (?, ?)"
				args = append(args, beyond.CreatedAt.UTC().Format(searchTimeLayout), beyond.ID)
			}
			rows, err := s.db.QueryContext(ctx, `
				SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata
				FROM messages m
				JOIN identities i ON m.identity_id = i.id
				WHERE `+where+`
				ORDER BY `+searchTime+` DESC, m.id DESC
				LIMIT ?`, append(args, n)...)
			if err != nil {
				return nil, fmt.Errorf("search messages: %w", err)
			}
			defer rows.Close()
			var out []domain.Message
			for rows.Next() {
				var m domain.Message
				if err := rows.Scan(&m.ID, &m.Seq, &m.ChannelID, &m.IdentityID, &m.Body, &m.CreatedAt, &m.From, &m.FromType, &m.ThreadID, &m.Metadata); err != nil {
					return nil, fmt.Errorf("scan found message: %w", err)
				}
				out = append(out, m)
			}
			return out, rows.Err()
		},
		Load: func(msgs []domain.Message) error {
			if err := s.loadReactions(msgs); err != nil {
				return err
			}
			return s.loadAttachments(msgs)
		},
	})
}

// searchChannels returns the channels and DMs, archived ones too, that q selects
// and its identity may read.
func (s *Store) searchChannels(ctx context.Context, q domain.MessageSearchQuery) (map[int64]domain.Channel, error) {
	where, args := "", []any{q.IdentityID}
	if id, err := uuid.Parse(q.Channel); err == nil {
		where, args = " WHERE c.uuid = ?", append(args, id.String())
	} else if q.Channel != "" {
		where, args = " WHERE c.name = ?", append(args, q.Channel)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+channelSelectCols+`, cm.identity_id IS NOT NULL
		FROM channels c
		LEFT JOIN channels p ON c.parent_id = p.id
		LEFT JOIN channel_members cm ON cm.channel_id = c.id AND cm.identity_id = ?`+where, args...)
	if err != nil {
		return nil, fmt.Errorf("list channels to search: %w", err)
	}
	defer rows.Close()
	out := map[int64]domain.Channel{}
	for rows.Next() {
		var member bool
		ch, err := scanChannel(func(dest ...any) error { return rows.Scan(append(dest, &member)...) })
		if err != nil {
			return nil, fmt.Errorf("scan channel to search: %w", err)
		}
		if q.Readable(&ch, member) {
			out[ch.ID] = ch
		}
	}
	return out, rows.Err()
}

// IndexMessages implements domain.MessageStore.IndexMessages: it indexes some of
// the pending messages, newest first.
func (s *Store) IndexMessages(ctx context.Context) (bool, error) {
	// Without the write lock that a transaction takes, as mostly there are none.
	var pending bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM message_search_pending)").Scan(&pending); err != nil || !pending {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		SELECT p.message_id, COALESCE(m.body, '')
		FROM message_search_pending p LEFT JOIN messages m ON m.id = p.message_id
		ORDER BY p.message_id DESC LIMIT ?`, indexBatch)
	if err != nil {
		return false, fmt.Errorf("list messages to index: %w", err)
	}
	defer rows.Close()
	var msgs []domain.MessageBody
	for rows.Next() {
		var m domain.MessageBody
		if err := rows.Scan(&m.ID, &m.Body); err != nil {
			return false, fmt.Errorf("scan message to index: %w", err)
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("list messages to index: %w", err)
	}
	rows.Close()
	for _, m := range msgs {
		if _, err := tx.ExecContext(ctx, "DELETE FROM message_search WHERE rowid = ?", m.ID); err != nil {
			return false, fmt.Errorf("clear index of message: %w", err)
		}
		if words := messagesearch.Tokens(m.Body); len(words) > 0 {
			if _, err := tx.ExecContext(ctx, "INSERT INTO message_search (rowid, words) VALUES (?, ?)", m.ID, strings.Join(words, " ")); err != nil {
				return false, fmt.Errorf("index message: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM message_search_pending WHERE message_id = ?", m.ID); err != nil {
			return false, fmt.Errorf("mark message as indexed: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return len(msgs) == indexBatch, nil
}
