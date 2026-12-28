// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const countSendersQuery = `
	SELECT COUNT(DISTINCT CASE WHEN i.type IN ('user', 'id-token') THEN m.identity_id END),
	       COUNT(DISTINCT CASE WHEN i.type = 'agent' THEN m.identity_id END)
	FROM messages m JOIN identities i ON i.id = m.identity_id
	WHERE m.created_at >= ? AND m.created_at < ?`

// nextSecond rounds up to a whole second. Messages are stored with whole
// seconds, so comparing with a bound rounded up is the same as comparing with
// the bound itself, while rounding down would let in earlier messages.
func nextSecond(t time.Time) time.Time {
	if whole := t.Truncate(time.Second); !whole.Equal(t) {
		return whole.Add(time.Second)
	}
	return t
}

func (s *Store) CountSenders(ctx context.Context, from, to time.Time) (domain.SenderCounts, error) {
	var n domain.SenderCounts
	err := s.db.QueryRowContext(ctx, countSendersQuery, sqliteTime(nextSecond(from)), sqliteTime(nextSecond(to))).Scan(&n.People, &n.Agents)
	if err != nil {
		return domain.SenderCounts{}, fmt.Errorf("count senders: %w", err)
	}
	return n, nil
}
