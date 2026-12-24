// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// sqliteTime writes a moment the way CURRENT_TIMESTAMP does. Stored times are
// UTC text starting like this, so they compare in order of time.
func sqliteTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") }

// Imported times have a zone name after the seconds, which strftime can't read.
const messageBucketsQuery = `
	SELECT CAST(strftime('%s', substr(m.created_at, 1, 19)) AS INTEGER) / 900 AS quarter, i.type, COUNT(*)
	FROM messages m JOIN identities i ON i.id = m.identity_id
	WHERE m.created_at >= ?
	GROUP BY quarter, i.type ORDER BY quarter, i.type`

// The + keeps SQLite from reading every message in channel order instead of
// the recent ones by time.
const countByChannelQuery = `
	SELECT m.channel_id, COUNT(*)
	FROM messages m JOIN channels c ON c.id = m.channel_id
	WHERE m.created_at >= ? AND c.type != 'dm'
	GROUP BY +m.channel_id`

func (s *Store) CountMessages(from, to time.Time) (int64, error) {
	q := "SELECT COUNT(*) FROM messages WHERE 1 = 1"
	var args []any
	if !from.IsZero() {
		q += " AND created_at >= ?"
		args = append(args, sqliteTime(from))
	}
	if !to.IsZero() {
		q += " AND created_at < ?"
		args = append(args, sqliteTime(to))
	}
	var n int64
	if err := s.db.QueryRow(q, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count messages: %w", err)
	}
	return n, nil
}

func (s *Store) MessageBuckets(since time.Time) ([]domain.MessageBucket, error) {
	rows, err := s.db.Query(messageBucketsQuery, sqliteTime(since))
	if err != nil {
		return nil, fmt.Errorf("message buckets: %w", err)
	}
	defer rows.Close()
	var out []domain.MessageBucket
	for rows.Next() {
		var quarter int64
		var b domain.MessageBucket
		if err := rows.Scan(&quarter, &b.SenderType, &b.Count); err != nil {
			return nil, fmt.Errorf("scan message bucket: %w", err)
		}
		b.Start = time.Unix(quarter*900, 0).UTC()
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) CountMessagesByChannel(since time.Time) (map[int64]int64, error) {
	rows, err := s.db.Query(countByChannelQuery, sqliteTime(since))
	if err != nil {
		return nil, fmt.Errorf("count messages by channel: %w", err)
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id, n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("scan channel count: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}
