// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// PushSenderKey implements domain.PushStore.PushSenderKey.
func (s *Store) PushSenderKey() (domain.PushSenderKey, error) {
	k, err := s.readPushSenderKey()
	if !errors.Is(err, sql.ErrNoRows) {
		return k, err
	}
	fresh, err := domain.NewPushSenderKey()
	if err != nil {
		return domain.PushSenderKey{}, err
	}
	// Whoever comes first wins; everyone reads that key.
	if _, err := s.db.Exec(`INSERT INTO push_sender_key (singleton, key_id, seed, created_at) VALUES (1, $1, $2, $3)
		ON CONFLICT (singleton) DO NOTHING`, fresh.ID, fresh.Seed.Reveal(), fresh.CreatedAt); err != nil {
		return domain.PushSenderKey{}, fmt.Errorf("store push sender key: %w", err)
	}
	return s.readPushSenderKey()
}

func (s *Store) readPushSenderKey() (domain.PushSenderKey, error) {
	var k domain.PushSenderKey
	var seed string
	if err := s.db.QueryRow("SELECT key_id, seed, created_at FROM push_sender_key").Scan(&k.ID, &seed, &k.CreatedAt); err != nil {
		return domain.PushSenderKey{}, fmt.Errorf("get push sender key: %w", err)
	}
	k.Seed = domain.Secret(seed)
	return k, nil
}

// RotatePushSenderKey implements domain.PushStore.RotatePushSenderKey.
func (s *Store) RotatePushSenderKey() (domain.PushSenderKey, int64, error) {
	fail := func(err error) (domain.PushSenderKey, int64, error) {
		return domain.PushSenderKey{}, 0, fmt.Errorf("rotate push sender key: %w", err)
	}
	k, err := domain.NewPushSenderKey()
	if err != nil {
		return fail(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO push_sender_key (singleton, key_id, seed, created_at) VALUES (1, $1, $2, $3)
		ON CONFLICT (singleton) DO UPDATE SET key_id = excluded.key_id, seed = excluded.seed, created_at = excluded.created_at`,
		k.ID, k.Seed.Reveal(), k.CreatedAt); err != nil {
		return fail(err)
	}
	res, err := tx.Exec("DELETE FROM push_registrations WHERE transport = 'relay'")
	if err != nil {
		return fail(err)
	}
	removed, err := res.RowsAffected()
	if err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return k, removed, nil
}

const pushColumns = `r.identity_id, r.registration_id, r.generation, r.transport, COALESCE(r.wake_token, r.endpoint_url),
	r.device_label, r.created_at, r.expires_at, r.session_hash, r.groups_json`

func scanPushRegistration(row interface{ Scan(...any) error }) (*domain.PushRegistration, error) {
	var r domain.PushRegistration
	var target, groups string
	var expires sql.NullTime
	if err := row.Scan(&r.IdentityID, &r.ID, &r.Generation, &r.Transport, &target,
		&r.DeviceLabel, &r.CreatedAt, &expires, &r.SessionHash, &groups); err != nil {
		return nil, err
	}
	r.Target = domain.Secret(target)
	r.CreatedAt = r.CreatedAt.UTC()
	if expires.Valid {
		t := expires.Time.UTC()
		r.ExpiresAt = &t
	}
	if err := json.Unmarshal([]byte(groups), &r.Groups); err != nil {
		return nil, fmt.Errorf("push registration groups: %w", err)
	}
	return &r, nil
}

func collectPushRegistrations(rows *sql.Rows, err error) ([]domain.PushRegistration, error) {
	if err != nil {
		return nil, fmt.Errorf("list push registrations: %w", err)
	}
	defer rows.Close()
	var out []domain.PushRegistration
	for rows.Next() {
		r, err := scanPushRegistration(rows)
		if err != nil {
			return nil, fmt.Errorf("scan push registration: %w", err)
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// SavePushRegistration implements domain.PushStore.SavePushRegistration.
func (s *Store) SavePushRegistration(r domain.PushRegistration, now time.Time) (*domain.PushRegistration, error) {
	fail := func(err error) (*domain.PushRegistration, error) {
		return nil, fmt.Errorf("save push registration: %w", err)
	}
	if r.Groups == nil {
		r.Groups = []string{}
	}
	groups, err := json.Marshal(r.Groups)
	if err != nil {
		return fail(err)
	}
	var wakeToken, endpoint, expires any
	if r.Transport == domain.PushTransportUnifiedPush {
		endpoint = r.Target.Reveal()
	} else {
		wakeToken = r.Target.Reveal()
	}
	if r.ExpiresAt != nil {
		expires = r.ExpiresAt.UTC()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback()
	// One at a time per identity, so that the limit holds.
	if _, err := tx.Exec("SELECT 1 FROM identities WHERE id = $1 FOR UPDATE", r.IdentityID); err != nil {
		return fail(err)
	}
	if _, err := tx.Exec("DELETE FROM push_registrations WHERE identity_id = $1 AND expires_at <= $2", r.IdentityID, now.UTC()); err != nil {
		return fail(err)
	}
	var others int
	if err := tx.QueryRow("SELECT COUNT(*) FROM push_registrations WHERE identity_id = $1 AND registration_id != $2", r.IdentityID, r.ID).Scan(&others); err != nil {
		return fail(err)
	}
	if others >= domain.MaxPushRegistrations {
		return nil, domain.ErrTooManyPushRegistrations
	}
	stored, err := scanPushRegistration(tx.QueryRow(`INSERT INTO push_registrations AS r
		(identity_id, registration_id, generation, transport, wake_token, endpoint_url, device_label, created_at, expires_at, session_hash, groups_json)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (identity_id, registration_id) DO UPDATE SET
			generation = excluded.generation,
			transport = excluded.transport,
			wake_token = excluded.wake_token,
			endpoint_url = excluded.endpoint_url,
			device_label = excluded.device_label,
			expires_at = excluded.expires_at,
			suspended_at = CASE WHEN COALESCE(r.wake_token, r.endpoint_url) = COALESCE(excluded.wake_token, excluded.endpoint_url) THEN r.suspended_at END,
			session_hash = excluded.session_hash,
			groups_json = excluded.groups_json
		WHERE r.generation <= excluded.generation
		RETURNING identity_id, registration_id, generation, transport, COALESCE(wake_token, endpoint_url),
			device_label, created_at, expires_at, session_hash, groups_json`,
		r.IdentityID, r.ID, r.Generation, string(r.Transport), wakeToken, endpoint, r.DeviceLabel, now.UTC().Truncate(time.Second), expires, r.SessionHash, string(groups)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrPushStaleGeneration
	}
	if err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return stored, nil
}

// ListPushRegistrations implements domain.PushStore.ListPushRegistrations.
func (s *Store) ListPushRegistrations(identityID string, now time.Time) ([]domain.PushRegistration, error) {
	return collectPushRegistrations(s.db.Query(`SELECT `+pushColumns+` FROM push_registrations r
		WHERE r.identity_id = $1 AND (r.expires_at IS NULL OR r.expires_at > $2)
		ORDER BY r.created_at, r.registration_id`, identityID, now.UTC()))
}

// DeletePushRegistration implements domain.PushStore.DeletePushRegistration.
func (s *Store) DeletePushRegistration(identityID, id string) error {
	if _, err := s.db.Exec("DELETE FROM push_registrations WHERE identity_id = $1 AND registration_id = $2", identityID, id); err != nil {
		return fmt.Errorf("delete push registration: %w", err)
	}
	return nil
}

// pushTargets selects the registrations that may be woken at a time.
const pushTargets = `SELECT ` + pushColumns + ` FROM push_registrations r
	JOIN identities i ON i.id = r.identity_id
	LEFT JOIN sessions s ON s.token_hash = r.session_hash
	WHERE i.deactivated_at IS NULL AND s.revoked_at IS NULL AND r.suspended_at IS NULL
	  AND (r.expires_at IS NULL OR r.expires_at > $1)`

// ListPushTargets implements domain.PushStore.ListPushTargets.
func (s *Store) ListPushTargets(channelID, messageID int64, now time.Time) ([]domain.PushRegistration, error) {
	return collectPushRegistrations(s.db.Query(pushTargets+` AND (
		EXISTS (SELECT 1 FROM channel_members cm WHERE cm.channel_id = $2 AND cm.identity_id = r.identity_id)
		OR EXISTS (SELECT 1 FROM message_mentions mm WHERE mm.message_id = $3 AND mm.identity_id = r.identity_id))
		ORDER BY r.identity_id, r.registration_id`, now.UTC(), channelID, messageID))
}

// GetPushTarget implements domain.PushStore.GetPushTarget.
func (s *Store) GetPushTarget(identityID, id string, now time.Time) (*domain.PushRegistration, error) {
	r, err := scanPushRegistration(s.db.QueryRow(pushTargets+" AND r.identity_id = $2 AND r.registration_id = $3", now.UTC(), identityID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrPushRegistrationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get push target: %w", err)
	}
	return r, nil
}

// DeletePushGrant implements domain.PushStore.DeletePushGrant.
func (s *Store) DeletePushGrant(r domain.PushRegistration) (bool, error) {
	res, err := s.db.Exec("DELETE FROM push_registrations WHERE identity_id = $1 AND registration_id = $2 AND generation = $3", r.IdentityID, r.ID, r.Generation)
	if err != nil {
		return false, fmt.Errorf("delete push grant: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SuspendPushGrant implements domain.PushStore.SuspendPushGrant.
func (s *Store) SuspendPushGrant(r domain.PushRegistration, now time.Time) error {
	if _, err := s.db.Exec(`UPDATE push_registrations SET suspended_at = $1
		WHERE identity_id = $2 AND registration_id = $3 AND generation = $4 AND COALESCE(wake_token, endpoint_url) = $5`,
		now.UTC(), r.IdentityID, r.ID, r.Generation, r.Target.Reveal()); err != nil {
		return fmt.Errorf("suspend push grant: %w", err)
	}
	return nil
}

// PruneExpiredPushRegistrations implements domain.PushStore.PruneExpiredPushRegistrations.
func (s *Store) PruneExpiredPushRegistrations(now time.Time) error {
	if _, err := s.db.Exec("DELETE FROM push_registrations WHERE expires_at <= $1", now.UTC()); err != nil {
		return fmt.Errorf("prune push registrations: %w", err)
	}
	return nil
}
