// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// LatestReactionID returns the highest reaction ID, or 0 without reactions.
func (s *Store) LatestReactionID() (int64, error) {
	var id int64
	if err := s.db.QueryRow("SELECT COALESCE(MAX(reaction_id), 0) FROM message_reactions").Scan(&id); err != nil {
		return 0, fmt.Errorf("latest reaction id: %w", err)
	}
	return id, nil
}

// ListReactionWakes returns people's reactions on identityID's messages (and,
// with withReplyTo, on other agents' messages that have a reply_to).
func (s *Store) ListReactionWakes(identityID string, sinceReactionID int64, withReplyTo bool, limit int) ([]domain.ReactionWake, error) {
	rows, err := s.db.Query(`
		SELECT mr.reaction_id, mr.emoji, reactor.username, reactor.type, mr.created_at,
		       m.channel_id, m.id, m.seq, m.identity_id, m.body, m.metadata, mr.custom_emoji_id IS NOT NULL
		FROM message_reactions mr
		JOIN identities reactor ON reactor.id = mr.identity_id
		JOIN messages m ON m.id = mr.message_id
		JOIN identities author ON author.id = m.identity_id
		WHERE mr.reaction_id > $1 AND mr.identity_id != $2
		  AND reactor.type IN ('user', 'id-token')
		  AND (m.identity_id = $3 OR ($4::boolean AND author.type = 'agent' AND m.metadata LIKE '%"reply_to"%'))
		ORDER BY mr.reaction_id
		LIMIT $5`,
		sinceReactionID, identityID, identityID, withReplyTo, limit)
	if err != nil {
		return nil, fmt.Errorf("list reaction wakes: %w", err)
	}
	defer rows.Close()
	var out []domain.ReactionWake
	var msgs []domain.Message
	custom := map[string]bool{}
	for rows.Next() {
		var r domain.ReactionWake
		var isCustom bool
		if err := rows.Scan(&r.ReactionID, &r.Emoji, &r.From, &r.FromType, &r.CreatedAt,
			&r.ChannelID, &r.MessageID, &r.MessageSeq, &r.AuthorID, &r.Body, &r.Metadata, &isCustom); err != nil {
			return nil, fmt.Errorf("scan reaction wake: %w", err)
		}
		if isCustom {
			custom[r.Emoji] = true
		}
		out = append(out, r)
		msgs = append(msgs, domain.Message{ID: r.MessageID})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	known, err := loadCustomMedia(s.db, custom)
	if err != nil {
		return nil, err
	}
	content, err := loadCustomContents(s.db, msgs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if m := known[out[i].Emoji]; m != nil {
			out[i].Emoji, out[i].Custom = ":"+m.Name+":", m
		}
		out[i].CustomContent = content[out[i].MessageID]
	}
	return out, nil
}

// GetReactionWakePreferences returns mode opted_in when none is stored.
func (s *Store) GetReactionWakePreferences(identityID string) (domain.ReactionWakePreferences, error) {
	p := domain.ReactionWakePreferences{Mode: domain.ReactionWakesOptedIn, Channels: map[int64]string{}}
	err := s.db.QueryRow("SELECT reaction_wakes FROM identity_notification_preferences WHERE identity_id = $1", identityID).Scan(&p.Mode)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("get reaction wake mode: %w", err)
	}
	rows, err := s.db.Query("SELECT channel_id, mode FROM channel_reaction_wakes WHERE identity_id = $1", identityID)
	if err != nil {
		return p, fmt.Errorf("get channel reaction wake modes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var mode string
		if err := rows.Scan(&id, &mode); err != nil {
			return p, fmt.Errorf("scan channel reaction wake mode: %w", err)
		}
		p.Channels[id] = mode
	}
	return p, rows.Err()
}

// SetReactionWakeMode stores the identity's general mode.
func (s *Store) SetReactionWakeMode(identityID, mode string) error {
	if !domain.ValidReactionWakeMode(mode) {
		return domain.ErrInvalidReactionWakeMode
	}
	if _, err := s.db.Exec(`INSERT INTO identity_notification_preferences (identity_id, reaction_wakes) VALUES ($1, $2)
		ON CONFLICT (identity_id) DO UPDATE SET reaction_wakes = excluded.reaction_wakes, updated_at = CURRENT_TIMESTAMP`,
		identityID, mode); err != nil {
		return fmt.Errorf("set reaction wake mode: %w", err)
	}
	return nil
}

// SetChannelReactionWakeMode stores the mode for one channel; "" removes it.
func (s *Store) SetChannelReactionWakeMode(identityID string, channelID int64, mode string) error {
	var err error
	switch {
	case mode == "":
		_, err = s.db.Exec("DELETE FROM channel_reaction_wakes WHERE identity_id = $1 AND channel_id = $2", identityID, channelID)
	case !domain.ValidReactionWakeMode(mode):
		return domain.ErrInvalidReactionWakeMode
	default:
		_, err = s.db.Exec(`INSERT INTO channel_reaction_wakes (identity_id, channel_id, mode) VALUES ($1, $2, $3)
			ON CONFLICT (identity_id, channel_id) DO UPDATE SET mode = excluded.mode`, identityID, channelID, mode)
	}
	if err != nil {
		return fmt.Errorf("set channel reaction wake mode: %w", err)
	}
	return nil
}
