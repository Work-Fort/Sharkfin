// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestMessageStats(t *testing.T) { storetest.MessageStats(t, openIdentityStore) }

// Reading every message for the statistics would hold up the only connection.
func TestMessageStatsUseTheTimeIndex(t *testing.T) {
	s := openIdentityStore(t).(*Store)
	for _, q := range []string{
		"SELECT COUNT(*) FROM messages WHERE 1 = 1 AND created_at < ?", // CountMessages
		messageBucketsQuery,
		countByChannelQuery,
		countSendersQuery,
	} {
		args := []any{"2026-12-24 00:00:00", "2026-12-25 00:00:00"}[:strings.Count(q, "?")]
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+q, args...)
		require.NoError(t, err)
		var plan string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
			plan += detail + "\n"
		}
		require.NoError(t, rows.Close())
		require.Contains(t, plan, "USING COVERING INDEX idx_messages_created_at (created_at", q)
	}
}
