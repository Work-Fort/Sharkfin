// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// insertPromptTargetsTx binds the names of a question or checklist card to the
// identities that have them now. Other messages get no rows.
func insertPromptTargetsTx(tx *sql.Tx, messageID int64, metadata *string) error {
	p, ok := domain.ParsePrompt(metadata)
	if !ok {
		return nil
	}
	items := 0
	if p.IsChecklist() {
		items = len(p.Options)
	}
	if len(p.For) == 0 {
		if _, err := tx.Exec("INSERT INTO prompt_targets (message_id, position, username, untargeted, items) VALUES ($1, 0, '', TRUE, $2)", messageID, items); err != nil {
			return fmt.Errorf("insert untargeted prompt: %w", err)
		}
		return nil
	}
	for i, name := range p.For {
		if _, err := tx.Exec(
			"INSERT INTO prompt_targets (message_id, position, username, identity_id, items) VALUES ($1, $2, $3, (SELECT id FROM identities WHERE username = $3), $4)",
			messageID, i, name, items,
		); err != nil {
			return fmt.Errorf("insert prompt target: %w", err)
		}
	}
	return nil
}

// ListPromptTargets implements domain.MessageStore.ListPromptTargets.
func (s *Store) ListPromptTargets(messageID int64) ([]domain.PromptTarget, error) {
	rows, err := s.db.Query("SELECT username, COALESCE(identity_id, '') FROM prompt_targets WHERE message_id = $1 AND NOT untargeted ORDER BY position", messageID)
	if err != nil {
		return nil, fmt.Errorf("list prompt targets: %w", err)
	}
	defer rows.Close()
	var out []domain.PromptTarget
	for rows.Next() {
		var t domain.PromptTarget
		if err := rows.Scan(&t.Username, &t.IdentityID); err != nil {
			return nil, fmt.Errorf("scan prompt target: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// openPrompt is the condition for a row t of prompt_targets whose card is open:
// any response closes it, and a checklist also needs an unticked item.
const openPrompt = `NOT EXISTS (SELECT 1 FROM message_prompt_responses r WHERE r.message_id = t.message_id)
	AND (t.items = 0 OR t.items > (SELECT COUNT(*) FROM message_checklist_items ci WHERE ci.message_id = t.message_id AND ci.checked))`

// ListDecisions implements domain.MessageStore.ListDecisions.
func (s *Store) ListDecisions(q domain.DecisionQuery) (domain.DecisionPage, error) {
	var page domain.DecisionPage
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return page, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	const forMe = "t.identity_id = $1"
	mine, err := decisionChannels(tx, q, false, forMe)
	if err != nil {
		return page, err
	}
	if len(mine) > 0 {
		err := tx.QueryRow(`SELECT COUNT(DISTINCT m.id) FROM prompt_targets t JOIN messages m ON m.id = t.message_id
			WHERE `+forMe+` AND `+openPrompt+` AND m.channel_id = ANY($2)`, q.IdentityID, channelIDs(mine)).Scan(&page.OpenCount)
		if err != nil {
			return page, fmt.Errorf("count decisions: %w", err)
		}
	}

	channels, which := mine, forMe
	switch q.Scope {
	case domain.DecisionsUntargeted:
		which = "t.untargeted"
		channels, err = decisionChannels(tx, q, true, which)
	case domain.DecisionsSent:
		which = "m.identity_id = $1"
		channels, err = decisionChannels(tx, q, false, which)
	}
	if err != nil {
		return page, err
	}
	if len(channels) == 0 {
		return page, nil
	}
	args := []any{channelIDs(channels), q.Limit + 1}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	var selected, after string
	switch q.Scope {
	case domain.DecisionsUntargeted:
		selected = "t.untargeted"
	case domain.DecisionsSent:
		selected = "m.identity_id = " + arg(q.IdentityID)
	default:
		selected = "t.identity_id = " + arg(q.IdentityID)
	}
	beyond, direction := ">", "ASC"
	if q.Order == domain.DecisionsNewestFirst {
		beyond, direction = "<", "DESC"
	}
	if q.After != nil {
		if _, err := time.Parse(time.RFC3339Nano, q.After.SentAt); err != nil {
			return page, domain.ErrInvalidDecisionCursor
		}
		after = " AND (m.created_at, m.id) " + beyond + " (" + arg(q.After.SentAt) + "::timestamptz, " + arg(q.After.ID) + ")"
	}
	rows, err := tx.Query(`
		SELECT m.id, m.seq, m.channel_id, m.identity_id, m.body, m.created_at, i.username, i.type, m.thread_id, m.metadata, to_char(m.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
		FROM messages m
		JOIN identities i ON m.identity_id = i.id
		WHERE m.id IN (SELECT t.message_id FROM prompt_targets t JOIN messages m ON m.id = t.message_id WHERE `+selected+` AND `+openPrompt+`)
			AND m.channel_id = ANY($1)`+after+`
		ORDER BY m.created_at `+direction+`, m.id `+direction+`
		LIMIT $2`, args...)
	if err != nil {
		return page, fmt.Errorf("list decisions: %w", err)
	}
	defer rows.Close()
	var msgs []domain.Message
	var last domain.DecisionCursor
	for rows.Next() {
		if len(msgs) == q.Limit {
			page.Next = &last
			break
		}
		var m domain.Message
		if err := rows.Scan(&m.ID, &m.Seq, &m.ChannelID, &m.IdentityID, &m.Body, &m.CreatedAt, &m.From, &m.FromType, &m.ThreadID, &m.Metadata, &last.SentAt); err != nil {
			return page, fmt.Errorf("scan decision: %w", err)
		}
		last.ID = m.ID
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return page, fmt.Errorf("list decisions: %w", err)
	}
	rows.Close()
	if err := loadMentionsTx(tx, msgs); err != nil {
		return page, err
	}
	if err := loadReactionsTx(tx, msgs); err != nil {
		return page, err
	}
	if err := loadAttachmentsWithQuerier(tx, msgs); err != nil {
		return page, err
	}
	for _, m := range msgs {
		page.Decisions = append(page.Decisions, domain.Decision{Message: m, Channel: channels[m.ChannelID]})
	}
	return page, nil
}

// decisionChannels returns the channels that aren't archived, that q's identity
// may read and that have an open card selected by which. joined leaves out DMs
// and channels that the identity isn't a member of.
func decisionChannels(tx *sql.Tx, q domain.DecisionQuery, joined bool, which string) (map[int64]domain.Channel, error) {
	rows, err := tx.Query(`
		SELECT `+channelSelectCols+`, cm.identity_id IS NOT NULL
		FROM channels c
		LEFT JOIN channels p ON c.parent_id = p.id
		LEFT JOIN channel_members cm ON cm.channel_id = c.id AND cm.identity_id = $1
		WHERE c.archived_at IS NULL AND c.id IN (
			SELECT m.channel_id FROM prompt_targets t JOIN messages m ON m.id = t.message_id
			WHERE `+which+` AND `+openPrompt+`)`, q.IdentityID)
	if err != nil {
		return nil, fmt.Errorf("list channels with decisions: %w", err)
	}
	defer rows.Close()
	out := map[int64]domain.Channel{}
	for rows.Next() {
		var member bool
		ch, err := scanChannel(func(dest ...any) error { return rows.Scan(append(dest, &member)...) })
		if err != nil {
			return nil, fmt.Errorf("scan channel with decisions: %w", err)
		}
		if joined && (!member || ch.Type != "channel") {
			continue
		}
		if q.Readable(&ch, member) {
			out[ch.ID] = ch
		}
	}
	return out, rows.Err()
}

// channelIDs returns the IDs of channels.
func channelIDs(channels map[int64]domain.Channel) []int64 {
	return slices.Collect(maps.Keys(channels))
}
