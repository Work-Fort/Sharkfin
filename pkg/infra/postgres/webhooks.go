// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func (s *Store) RegisterWebhook(identityID, url, format string) (*domain.IdentityWebhook, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("generate webhook id: %w", err)
	}
	id := hex.EncodeToString(buf)
	h := domain.IdentityWebhook{IdentityID: identityID, URL: url, Active: true}
	err := s.db.QueryRow(`
		INSERT INTO identity_webhooks (id, identity_id, url, format)
		VALUES ($1, $2, $3, COALESCE(NULLIF($4::text, ''), 'legacy'))
		ON CONFLICT (identity_id, url) DO UPDATE SET active = true,
			format = COALESCE(NULLIF($4::text, ''), identity_webhooks.format)
		RETURNING id, format
	`, id, identityID, url, format).Scan(&h.ID, &h.Format)
	if err != nil {
		return nil, fmt.Errorf("register webhook: %w", err)
	}
	return &h, nil
}

func (s *Store) SetWebhookFormat(identityID, webhookID, format string) (*domain.IdentityWebhook, error) {
	h := domain.IdentityWebhook{ID: webhookID, IdentityID: identityID, Active: true}
	err := s.db.QueryRow(`
		UPDATE identity_webhooks SET format = $1
		WHERE id = $2 AND identity_id = $3 AND active = true
		RETURNING url, format
	`, format, webhookID, identityID).Scan(&h.URL, &h.Format)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrWebhookNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("set webhook format: %w", err)
	}
	return &h, nil
}

func (s *Store) UnregisterWebhook(identityID, webhookID string) error {
	_, err := s.db.Exec(
		`DELETE FROM identity_webhooks WHERE id = $1 AND identity_id = $2`,
		webhookID, identityID,
	)
	if err != nil {
		return fmt.Errorf("unregister webhook: %w", err)
	}
	return nil
}

func (s *Store) GetActiveWebhooksForIdentity(identityID string) ([]domain.IdentityWebhook, error) {
	rows, err := s.db.Query(
		`SELECT id, identity_id, url, format FROM identity_webhooks WHERE identity_id = $1 AND active = true`,
		identityID,
	)
	if err != nil {
		return nil, fmt.Errorf("get webhooks: %w", err)
	}
	return scanWebhooks(rows)
}

func (s *Store) GetWebhooksForChannel(channelID int64) ([]domain.IdentityWebhook, error) {
	rows, err := s.db.Query(`
		SELECT iw.id, iw.identity_id, iw.url, iw.format
		FROM identity_webhooks iw
		JOIN identities i ON iw.identity_id = i.id
		JOIN channel_members cm ON cm.identity_id = i.id AND cm.channel_id = $1
		WHERE iw.active = true
		  AND i.type = 'service'
	`, channelID)
	if err != nil {
		return nil, fmt.Errorf("get channel webhooks: %w", err)
	}
	return scanWebhooks(rows)
}

func (s *Store) GetActiveWebhooksByFormat(format string) ([]domain.IdentityWebhook, error) {
	rows, err := s.db.Query(
		`SELECT id, identity_id, url, format FROM identity_webhooks WHERE format = $1 AND active = true`,
		format,
	)
	if err != nil {
		return nil, fmt.Errorf("get webhooks by format: %w", err)
	}
	return scanWebhooks(rows)
}

// scanWebhooks reads and closes rows of id, identity_id, url and format of
// active webhooks.
func scanWebhooks(rows *sql.Rows) ([]domain.IdentityWebhook, error) {
	defer rows.Close()
	var hooks []domain.IdentityWebhook
	for rows.Next() {
		h := domain.IdentityWebhook{Active: true}
		if err := rows.Scan(&h.ID, &h.IdentityID, &h.URL, &h.Format); err != nil {
			return nil, fmt.Errorf("scan webhook: %w", err)
		}
		hooks = append(hooks, h)
	}
	return hooks, rows.Err()
}
