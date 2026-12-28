// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func (s *Store) CountSenders(ctx context.Context, from, to time.Time) (domain.SenderCounts, error) {
	var n domain.SenderCounts
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT m.identity_id) FILTER (WHERE i.type IN ('user', 'id-token')),
		       COUNT(DISTINCT m.identity_id) FILTER (WHERE i.type = 'agent')
		FROM messages m JOIN identities i ON i.id = m.identity_id
		WHERE m.created_at >= $1 AND m.created_at < $2`, from, to).Scan(&n.People, &n.Agents)
	if err != nil {
		return domain.SenderCounts{}, fmt.Errorf("count senders: %w", err)
	}
	return n, nil
}
