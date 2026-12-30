// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/messagesearch"
)

// searchIndexLock is the advisory lock of the server that makes the search index.
const searchIndexLock = 0x7366736561726368 // "sfsearch"

// SearchMessages implements domain.MessageStore.SearchMessages.
func (s *Store) SearchMessages(ctx context.Context, q domain.MessageSearchQuery) (domain.MessageSearchPage, error) {
	channels, err := s.searchChannels(ctx, q)
	if err != nil {
		return domain.MessageSearchPage{}, err
	}
	args := []any{channelIDs(channels)}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	where := "m.channel_id = ANY($1)"
	if q.From != "" {
		where += " AND i.username = " + arg(q.From)
	}
	// The store has microseconds, and the bounds may be finer: a message after
	// 0.5 µs is one after 0 µs, and one before 0.5 µs is one before 1 µs.
	if !q.After.IsZero() {
		where += " AND m.created_at > " + arg(q.After.UTC().Truncate(time.Microsecond))
	}
	if !q.Before.IsZero() {
		before := q.Before.UTC().Truncate(time.Microsecond)
		if before.Before(q.Before) {
			before = before.Add(time.Microsecond)
		}
		where += " AND m.created_at < " + arg(before)
	}
	// The query is cut like the bodies. None of its words may be of a script that
	// the index has: then it selects nothing, and every message is read.
	var words sql.NullString
	if err := s.db.QueryRowContext(ctx, `
		SELECT string_agg(quote_literal(w), ' & ') FROM unnest(tsvector_to_array(message_search_vector($1))) w`,
		strings.Join(q.Tokens, " ")).Scan(&words); err != nil {
		return domain.MessageSearchPage{}, fmt.Errorf("cut search query: %w", err)
	}
	if words.Valid {
		matches := "message_search_vector(%s.body) @@ " + arg("("+words.String+") | 'searchall'") + "::tsquery"
		if messagesearch.MayMatchRedaction(q.Tokens) {
			where += " AND m.id IN (SELECT f.id FROM messages f WHERE " + fmt.Sprintf(matches, "f") +
				" UNION ALL SELECT message_id FROM message_custom_emojis UNION ALL SELECT message_id FROM message_stickers)"
		} else {
			where += " AND " + fmt.Sprintf(matches, "m")
		}
	}

	return messagesearch.Collect(ctx, q, messagesearch.Source{
		Channels: channels,
		Candidates: func(beyond *domain.MessageSearchCursor, n int) ([]domain.Message, error) {
			where, args := where, append(args[:len(args):len(args)], n)
			limit := fmt.Sprintf("$%d", len(args))
			if beyond != nil {
				where += fmt.Sprintf(" AND (m.created_at, m.id) < ($%d, $%d)", len(args)+1, len(args)+2)
				args = append(args, beyond.CreatedAt.UTC(), beyond.ID)
			}
			rows, err := s.db.QueryContext(ctx, `
				SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata
				FROM messages m
				JOIN identities i ON m.identity_id = i.id
				WHERE `+where+`
				ORDER BY m.created_at DESC, m.id DESC
				LIMIT `+limit, args...)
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
		where, args = " WHERE c.uuid = $2", append(args, id.String())
	} else if q.Channel != "" {
		where, args = " WHERE c.name = $2", append(args, q.Channel)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+channelSelectCols+`, cm.identity_id IS NOT NULL
		FROM channels c
		LEFT JOIN channels p ON c.parent_id = p.id
		LEFT JOIN channel_members cm ON cm.channel_id = c.id AND cm.identity_id = $1`+where, args...)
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

// IndexMessages implements domain.MessageStore.IndexMessages: it makes the search
// index when there is none, without blocking writes. Postgres keeps it current.
func (s *Store) IndexMessages(ctx context.Context) (more bool, err error) {
	if ready, _, err := s.searchIndex(ctx, s.db); err != nil || ready {
		return false, err
	}
	// Advisory locks belong to a connection.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return false, fmt.Errorf("connect to index messages: %w", err)
	}
	defer conn.Close()
	var locked bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", int64(searchIndexLock)).Scan(&locked); err != nil {
		return false, fmt.Errorf("lock search index: %w", err)
	}
	if !locked {
		return false, nil // Another server is at it.
	}
	defer func() {
		_, unlockErr := conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", int64(searchIndexLock))
		err = errors.Join(err, unlockErr)
	}()
	ready, exists, err := s.searchIndex(ctx, conn)
	if err != nil || ready {
		return false, err
	}
	if exists {
		// An attempt was cut off and left an index that Postgres doesn't use.
		if _, err := conn.ExecContext(ctx, "DROP INDEX CONCURRENTLY IF EXISTS idx_messages_search"); err != nil {
			return false, fmt.Errorf("drop unfinished search index: %w", err)
		}
	}
	if _, err := conn.ExecContext(ctx, "CREATE INDEX CONCURRENTLY idx_messages_search ON messages USING gin (message_search_vector(body))"); err != nil {
		return false, fmt.Errorf("make search index: %w", err)
	}
	return false, nil
}

// searchIndex reports whether the search index exists and can be used.
func (s *Store) searchIndex(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (ready, exists bool, err error) {
	err = q.QueryRowContext(ctx, "SELECT indisvalid FROM pg_index WHERE indexrelid = to_regclass('idx_messages_search')").Scan(&ready)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("look up search index: %w", err)
	}
	return ready, true, nil
}
