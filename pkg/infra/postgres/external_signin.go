// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// RecordExternalSignIn stores a sign-in through an additional OIDC issuer.
func (s *Store) RecordExternalSignIn(in domain.ExternalSignIn) error {
	_, err := s.db.Exec(`
		INSERT INTO external_sign_ins (identity_id, auth_id, issuer, subject)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING
	`, in.IdentityID, in.AuthID, in.Issuer, in.Subject)
	if err != nil {
		return fmt.Errorf("record external sign-in: %w", err)
	}
	return nil
}

// ListExternalSignIns returns every recorded sign-in.
func (s *Store) ListExternalSignIns() ([]domain.ExternalSignIn, error) {
	return scanExternalSignIns(s.db.Query(
		"SELECT identity_id, auth_id, issuer, subject FROM external_sign_ins ORDER BY identity_id, auth_id, issuer, subject"))
}

func scanExternalSignIns(rows *sql.Rows, err error) ([]domain.ExternalSignIn, error) {
	if err != nil {
		return nil, fmt.Errorf("list external sign-ins: %w", err)
	}
	defer rows.Close()
	var out []domain.ExternalSignIn
	for rows.Next() {
		var in domain.ExternalSignIn
		if err := rows.Scan(&in.IdentityID, &in.AuthID, &in.Issuer, &in.Subject); err != nil {
			return nil, fmt.Errorf("list external sign-ins: %w", err)
		}
		out = append(out, in)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list external sign-ins: %w", err)
	}
	return out, nil
}

// DeactivateExternalIdentity deactivates the identity of an additional issuer's
// subject. After the lookup it only uses the identity's ID, which never changes.
func (s *Store) DeactivateExternalIdentity(who domain.ExternalSignIn, check func(domain.Identity) error) (*domain.Identity, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	// The lock makes a concurrent rename, rebind, role change or first sign-in
	// wait, and shows the row as it is after one that came first.
	ident, err := scanIdentity(tx.QueryRow(`
		SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata, external
		FROM identities WHERE auth_id = $1 FOR UPDATE`, who.AuthID).Scan)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("look up external identity: %w", err)
	}
	if found {
		if err := ident.CheckExternalUser(); err != nil {
			return nil, err
		}
		if check != nil {
			if err := check(ident); err != nil {
				return nil, err
			}
		}
	}

	who.IdentityID = ident.ID
	related, err := scanExternalSignIns(tx.Query(`
		SELECT identity_id, auth_id, issuer, subject FROM external_sign_ins
		WHERE identity_id = $1 OR auth_id = $2 OR (issuer = $3 AND subject = $4)
	`, who.IdentityID, who.AuthID, who.Issuer, who.Subject))
	if err != nil {
		return nil, err
	}
	if !found && len(related) == 0 {
		return nil, domain.ErrExternalIdentityNotFound
	}
	if err := domain.CheckExternalSignIns(who, related); err != nil {
		return nil, err
	}

	for _, stmt := range []string{
		"UPDATE identities SET deactivated_at = COALESCE(deactivated_at, CURRENT_TIMESTAMP) WHERE id = $1",
		"UPDATE sessions SET revoked_at = CURRENT_TIMESTAMP WHERE identity_id = $1 AND revoked_at IS NULL",
		"DELETE FROM push_registrations WHERE identity_id = $1",
	} {
		if _, err := tx.Exec(stmt, ident.ID); err != nil {
			return nil, fmt.Errorf("deactivate external identity: %w", err)
		}
	}
	ident, err = scanIdentity(tx.QueryRow(`
		SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata, external
		FROM identities WHERE id = $1`, ident.ID).Scan)
	if err != nil {
		return nil, fmt.Errorf("read deactivated identity: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit external identity deactivation: %w", err)
	}
	return &ident, nil
}
