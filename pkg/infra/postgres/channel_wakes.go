// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const channelWakeColumns = "generation, channel_id, identity_id, created_at"

func scanChannelWake(row interface{ Scan(...any) error }) (domain.ChannelWakeOptIn, error) {
	var o domain.ChannelWakeOptIn
	err := row.Scan(&o.Generation, &o.ChannelID, &o.IdentityID, &o.CreatedAt)
	o.CreatedAt = o.CreatedAt.UTC()
	return o, err
}

// SetChannelWake implements domain.ChannelWakeStore.
func (s *Store) SetChannelWake(channelID int64, identityID string, now time.Time) (domain.ChannelWakeOptIn, bool, error) {
	now = now.UTC().Truncate(time.Microsecond)
	res, err := s.db.Exec(`INSERT INTO channel_wake_opt_ins (channel_id, identity_id, created_at, updated_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (channel_id, identity_id) DO NOTHING`, channelID, identityID, now, now)
	if err != nil {
		return domain.ChannelWakeOptIn{}, false, fmt.Errorf("set channel wake: %w", err)
	}
	added, err := res.RowsAffected()
	if err != nil {
		return domain.ChannelWakeOptIn{}, false, fmt.Errorf("set channel wake: %w", err)
	}
	o, err := scanChannelWake(s.db.QueryRow("SELECT "+channelWakeColumns+" FROM channel_wake_opt_ins WHERE channel_id = $1 AND identity_id = $2", channelID, identityID))
	if err != nil {
		return domain.ChannelWakeOptIn{}, false, fmt.Errorf("get channel wake: %w", err)
	}
	return o, added > 0, nil
}

// RemoveChannelWake implements domain.ChannelWakeStore.
func (s *Store) RemoveChannelWake(channelID int64, identityID string) (bool, error) {
	res, err := s.db.Exec("DELETE FROM channel_wake_opt_ins WHERE channel_id = $1 AND identity_id = $2", channelID, identityID)
	if err != nil {
		return false, fmt.Errorf("remove channel wake: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) listChannelWakes(query string, arg any) ([]domain.ChannelWakeOptIn, error) {
	rows, err := s.db.Query(query, arg)
	if err != nil {
		return nil, fmt.Errorf("list channel wakes: %w", err)
	}
	defer rows.Close()
	var out []domain.ChannelWakeOptIn
	for rows.Next() {
		o, err := scanChannelWake(rows)
		if err != nil {
			return nil, fmt.Errorf("scan channel wake: %w", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ListChannelWakesOfIdentity implements domain.ChannelWakeStore.
func (s *Store) ListChannelWakesOfIdentity(identityID string) ([]domain.ChannelWakeOptIn, error) {
	return s.listChannelWakes("SELECT "+channelWakeColumns+" FROM channel_wake_opt_ins WHERE identity_id = $1", identityID)
}

// ListChannelWakesOfChannel implements domain.ChannelWakeStore.
func (s *Store) ListChannelWakesOfChannel(channelID int64) ([]domain.ChannelWakeOptIn, error) {
	return s.listChannelWakes("SELECT "+channelWakeColumns+" FROM channel_wake_opt_ins WHERE channel_id = $1", channelID)
}

// RecordChannelWakes implements domain.ChannelWakeStore.
func (s *Store) RecordChannelWakes(messageID int64, wakes []domain.ChannelWake, now time.Time) ([]domain.ChannelWake, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	var recorded []domain.ChannelWake
	for _, w := range wakes {
		res, err := tx.Exec(`INSERT INTO channel_wake_deliveries (message_id, identity_id, opt_in_generation, created_at)
			SELECT m.id, o.identity_id, o.generation, $1::timestamptz
			FROM channel_wake_opt_ins o JOIN messages m ON m.channel_id = o.channel_id
			WHERE m.id = $2 AND o.generation = $3 AND o.identity_id = $4
			ON CONFLICT (identity_id, message_id) DO NOTHING`,
			now.UTC().Truncate(time.Microsecond), messageID, w.Generation, w.IdentityID)
		if err != nil {
			return nil, fmt.Errorf("record channel wake: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return nil, fmt.Errorf("record channel wake: %w", err)
		} else if n > 0 {
			recorded = append(recorded, w)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return recorded, nil
}

// HasChannelWakeDelivery implements domain.ChannelWakeStore.
func (s *Store) HasChannelWakeDelivery(messageID int64, identityID string) (bool, error) {
	o, err := s.GetChannelWakeDelivery(messageID, identityID)
	return o != nil, err
}

// GetChannelWakeDelivery implements domain.ChannelWakeStore.
func (s *Store) GetChannelWakeDelivery(messageID int64, identityID string) (*domain.ChannelWakeOptIn, error) {
	o, err := scanChannelWake(s.db.QueryRow(`SELECT o.generation, o.channel_id, o.identity_id, o.created_at FROM channel_wake_deliveries d
		JOIN channel_wake_opt_ins o ON o.generation = d.opt_in_generation AND o.identity_id = d.identity_id
		WHERE d.message_id = $1 AND d.identity_id = $2`, messageID, identityID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get channel wake delivery: %w", err)
	}
	return &o, nil
}

// PruneChannelWakeDeliveries implements domain.ChannelWakeStore.
func (s *Store) PruneChannelWakeDeliveries(before time.Time, limit int) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM channel_wake_deliveries WHERE (identity_id, message_id) IN (
		SELECT identity_id, message_id FROM channel_wake_deliveries WHERE created_at < $1 ORDER BY created_at LIMIT $2)`,
		before.UTC().Truncate(time.Microsecond), limit)
	if err != nil {
		return 0, fmt.Errorf("prune channel wake deliveries: %w", err)
	}
	return res.RowsAffected()
}
