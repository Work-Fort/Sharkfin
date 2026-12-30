// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const setupRuleCols = `r.service_principal, r.operation, r.state, r.directory_epoch, r.opt_in_after_seq, r.cutoff_digest,
	r.suspension_reason, r.revision, r.updated_by_id, r.updated_by_name, r.updated_by_kind, r.updated_at,
	(SELECT COUNT(*) FROM setup_grants g WHERE g.service_principal = r.service_principal AND g.operation = r.operation AND g.state = 'active')`

const setupGrantCols = `service_principal, operation, team_id, state, rule_revision, issued_at, revoked_at, revoked_by_id, revoked_by_name, revoked_by_kind`

func scanSetupRule(scan func(...any) error) (domain.SetupGrantRule, error) {
	var r domain.SetupGrantRule
	err := scan(&r.ServicePrincipal, &r.Operation, &r.State, &r.Cutoff.DirectoryEpoch, &r.Cutoff.OptInAfterSeq, &r.Cutoff.CutoffDigest,
		&r.SuspensionReason, &r.Revision, &r.UpdatedBy.ID, &r.UpdatedBy.Username, &r.UpdatedBy.Kind, &r.UpdatedAt, &r.ActiveGrants)
	return r, err
}

func scanSetupGrant(scan func(...any) error) (domain.SetupGrant, error) {
	var g domain.SetupGrant
	err := scan(&g.ServicePrincipal, &g.Operation, &g.TeamID, &g.State, &g.RuleRevision, &g.IssuedAt,
		&g.RevokedAt, &g.RevokedBy.ID, &g.RevokedBy.Username, &g.RevokedBy.Kind)
	return g, err
}

// getSetupRule returns nil when the operation was never enabled.
func getSetupRule(q rowQueryer, principal, operation string) (*domain.SetupGrantRule, error) {
	r, err := scanSetupRule(q.QueryRow("SELECT "+setupRuleCols+" FROM setup_grant_rules r WHERE r.service_principal = $1 AND r.operation = $2",
		principal, operation).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get setup grant rule: %w", err)
	}
	return &r, nil
}

// getSetupGrant returns nil when the grant was never issued.
func getSetupGrant(q rowQueryer, k domain.SetupGrantKey) (*domain.SetupGrant, error) {
	g, err := scanSetupGrant(q.QueryRow("SELECT "+setupGrantCols+" FROM setup_grants WHERE service_principal = $1 AND operation = $2 AND team_id = $3",
		k.ServicePrincipal, k.Operation, k.TeamID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get setup grant: %w", err)
	}
	return &g, nil
}

func getSetupReplay(q rowQueryer, adminID, key, requestHash string) (string, error) {
	var hash, response string
	err := q.QueryRow("SELECT request_hash, response_json FROM setup_grant_changes WHERE admin_id = $1 AND idempotency_key = $2", adminID, key).
		Scan(&hash, &response)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("get setup grant change: %w", err)
	case hash != requestHash:
		return "", domain.ErrSetupKeyConflict
	}
	return response, nil
}

// changeSetupGrants runs change in a transaction that excludes every other
// change of rules and grants. It gets the current revision.
func (s *Store) changeSetupGrants(change func(tx *sql.Tx, revision int64) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	var revision int64
	if err := tx.QueryRow("SELECT revision FROM setup_grant_state WHERE id = 1 FOR UPDATE").Scan(&revision); err != nil {
		return fmt.Errorf("lock setup grants: %w", err)
	}
	if err := change(tx, revision); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func setSetupRevision(tx *sql.Tx, revision int64) error {
	if _, err := tx.Exec("UPDATE setup_grant_state SET revision = $1 WHERE id = 1", revision); err != nil {
		return fmt.Errorf("set setup grant revision: %w", err)
	}
	return nil
}

func saveSetupRule(tx *sql.Tx, r domain.SetupGrantRule) error {
	if _, err := tx.Exec(`
		INSERT INTO setup_grant_rules (service_principal, operation, state, directory_epoch, opt_in_after_seq, cutoff_digest,
			suspension_reason, revision, updated_by_id, updated_by_name, updated_by_kind, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (service_principal, operation) DO UPDATE SET state = excluded.state, directory_epoch = excluded.directory_epoch,
			opt_in_after_seq = excluded.opt_in_after_seq, cutoff_digest = excluded.cutoff_digest, suspension_reason = excluded.suspension_reason,
			revision = excluded.revision, updated_by_id = excluded.updated_by_id, updated_by_name = excluded.updated_by_name,
			updated_by_kind = excluded.updated_by_kind, updated_at = excluded.updated_at
	`, r.ServicePrincipal, r.Operation, r.State, r.Cutoff.DirectoryEpoch, r.Cutoff.OptInAfterSeq, r.Cutoff.CutoffDigest,
		r.SuspensionReason, r.Revision, r.UpdatedBy.ID, r.UpdatedBy.Username, r.UpdatedBy.Kind, r.UpdatedAt.UTC().Round(0)); err != nil {
		return fmt.Errorf("save setup grant rule: %w", err)
	}
	return nil
}

func insertSetupGrant(tx *sql.Tx, g domain.SetupGrant) error {
	var revokedAt *time.Time
	if g.RevokedAt != nil {
		at := g.RevokedAt.UTC().Round(0)
		revokedAt = &at
	}
	if _, err := tx.Exec("INSERT INTO setup_grants ("+setupGrantCols+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)",
		g.ServicePrincipal, g.Operation, g.TeamID, g.State, g.RuleRevision, g.IssuedAt.UTC().Round(0),
		revokedAt, g.RevokedBy.ID, g.RevokedBy.Username, g.RevokedBy.Kind); err != nil {
		return fmt.Errorf("save setup grant: %w", err)
	}
	return nil
}

// ListSetupGrantRules implements domain.SetupGrantStore.
func (s *Store) ListSetupGrantRules() ([]domain.SetupGrantRule, int64, error) {
	var out []domain.SetupGrantRule
	var current int64
	// In the same transaction as the revision, so that the two belong together.
	err := s.changeSetupGrants(func(tx *sql.Tx, revision int64) error {
		current = revision
		rows, err := tx.Query("SELECT " + setupRuleCols + " FROM setup_grant_rules r ORDER BY r.service_principal, r.operation")
		if err != nil {
			return fmt.Errorf("list setup grant rules: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanSetupRule(rows.Scan)
			if err != nil {
				return fmt.Errorf("scan setup grant rule: %w", err)
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, current, err
}

// GetSetupGrantReplay implements domain.SetupGrantStore.
func (s *Store) GetSetupGrantReplay(adminID, key, requestHash string) (string, error) {
	return getSetupReplay(s.db, adminID, key, requestHash)
}

// ChangeSetupGrantRules implements domain.SetupGrantStore.
func (s *Store) ChangeSetupGrantRules(c domain.SetupGrantChange) (string, error) {
	var response string
	err := s.changeSetupGrants(func(tx *sql.Tx, revision int64) error {
		var err error
		if response, err = getSetupReplay(tx, c.Admin.ID, c.Key, c.RequestHash); err != nil || response != "" {
			return err
		}
		if c.BaseRevision != nil && *c.BaseRevision != revision {
			return domain.ErrSetupRevisionStale
		}
		next := revision // one more when anything changes
		for _, op := range c.Operations {
			r, err := getSetupRule(tx, c.ServicePrincipal, op)
			if err != nil {
				return err
			}
			switch {
			case c.Enable && (r == nil || r.State != domain.SetupRuleEnabled):
				if c.Cutoff == nil {
					return domain.ErrSetupRevisionStale // it was on when the caller looked
				}
				r = &domain.SetupGrantRule{ServicePrincipal: c.ServicePrincipal, Operation: op, State: domain.SetupRuleEnabled, Cutoff: *c.Cutoff}
			case !c.Enable && r != nil && r.State != domain.SetupRuleDisabled:
				r.State, r.SuspensionReason = domain.SetupRuleDisabled, ""
			default:
				continue
			}
			next = revision + 1
			r.Revision, r.UpdatedBy, r.UpdatedAt = next, c.Admin, c.At
			if err := saveSetupRule(tx, *r); err != nil {
				return err
			}
		}
		if err := setSetupRevision(tx, next); err != nil {
			return err
		}
		var rules []domain.SetupGrantRule
		for _, op := range c.Operations {
			r, err := getSetupRule(tx, c.ServicePrincipal, op)
			if err != nil {
				return err
			}
			if r != nil {
				rules = append(rules, *r)
			}
		}
		if response, err = c.Response(rules, next); err != nil {
			return fmt.Errorf("encode answer: %w", err)
		}
		if _, err := tx.Exec("INSERT INTO setup_grant_changes (admin_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5)",
			c.Admin.ID, c.Key, c.RequestHash, response, c.At.UTC().Round(0)); err != nil {
			return fmt.Errorf("save setup grant change: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return response, nil
}

// GetSetupGrantAccess implements domain.SetupGrantStore.
func (s *Store) GetSetupGrantAccess(k domain.SetupGrantKey) (*domain.SetupGrantAccess, error) {
	rule, err := getSetupRule(s.db, k.ServicePrincipal, k.Operation)
	if err != nil {
		return nil, err
	}
	out := &domain.SetupGrantAccess{Rule: rule, AnyActive: rule != nil && rule.ActiveGrants > 0}
	grant, err := getSetupGrant(s.db, k)
	if err != nil {
		return nil, err
	}
	if grant != nil {
		out.GrantState = grant.State
	}
	return out, nil
}

// IssueSetupGrant implements domain.SetupGrantStore.
func (s *Store) IssueSetupGrant(k domain.SetupGrantKey, checked domain.SetupGrantCutoff, at time.Time) (bool, error) {
	active := false
	err := s.changeSetupGrants(func(tx *sql.Tx, _ int64) error {
		rule, err := getSetupRule(tx, k.ServicePrincipal, k.Operation)
		if err != nil || rule == nil || rule.State != domain.SetupRuleEnabled || rule.Cutoff != checked {
			return err
		}
		grant, err := getSetupGrant(tx, k)
		if err != nil {
			return err
		}
		if grant != nil {
			active = grant.State == domain.SetupGrantActive
			return nil
		}
		active = true
		return insertSetupGrant(tx, domain.SetupGrant{SetupGrantKey: k, State: domain.SetupGrantActive, RuleRevision: rule.Revision, IssuedAt: at})
	})
	return active && err == nil, err
}

// SuspendSetupGrantRule implements domain.SetupGrantStore.
func (s *Store) SuspendSetupGrantRule(principal, operation string, checked domain.SetupGrantCutoff, reason string, at time.Time) (bool, error) {
	done := false
	err := s.changeSetupGrants(func(tx *sql.Tx, revision int64) error {
		rule, err := getSetupRule(tx, principal, operation)
		if err != nil || rule == nil || rule.State != domain.SetupRuleEnabled || rule.Cutoff != checked {
			return err
		}
		done = true
		rule.State, rule.SuspensionReason, rule.Revision = domain.SetupRuleSuspended, reason, revision+1
		rule.UpdatedBy, rule.UpdatedAt = domain.SetupGrantActor{}, at
		if err := saveSetupRule(tx, *rule); err != nil {
			return err
		}
		return setSetupRevision(tx, revision+1)
	})
	return done && err == nil, err
}

// ListSetupGrants implements domain.SetupGrantStore.
func (s *Store) ListSetupGrants(f domain.SetupGrantFilter) ([]domain.SetupGrant, error) {
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	for _, field := range [][2]string{{"service_principal", f.ServicePrincipal}, {"operation", f.Operation}, {"team_id", f.TeamID}} {
		if field[1] != "" {
			where = append(where, field[0]+" = "+arg(field[1]))
		}
	}
	if !f.IncludeRevoked {
		where = append(where, "state = "+arg(domain.SetupGrantActive))
	}
	if f.After != nil {
		where = append(where, fmt.Sprintf("(service_principal, operation, team_id) > (%s, %s, %s)", arg(f.After.ServicePrincipal), arg(f.After.Operation), arg(f.After.TeamID)))
	}
	query := "SELECT " + setupGrantCols + " FROM setup_grants"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY service_principal, operation, team_id"
	if f.Limit > 0 {
		query += " LIMIT " + arg(f.Limit)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list setup grants: %w", err)
	}
	defer rows.Close()
	var out []domain.SetupGrant
	for rows.Next() {
		g, err := scanSetupGrant(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan setup grant: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// revokeSetupGrant reports whether the grant was active until now.
func revokeSetupGrant(tx *sql.Tx, k domain.SetupGrantKey, by domain.SetupGrantActor, at time.Time) (bool, error) {
	res, err := tx.Exec(`UPDATE setup_grants SET state = 'revoked', revoked_at = $1, revoked_by_id = $2, revoked_by_name = $3, revoked_by_kind = $4
		WHERE service_principal = $5 AND operation = $6 AND team_id = $7 AND state = 'active'`,
		at.UTC().Round(0), by.ID, by.Username, by.Kind, k.ServicePrincipal, k.Operation, k.TeamID)
	if err != nil {
		return false, fmt.Errorf("revoke setup grant: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RevokeSetupGrant implements domain.SetupGrantStore.
func (s *Store) RevokeSetupGrant(k domain.SetupGrantKey, by domain.SetupGrantActor, at time.Time) (*domain.SetupGrant, error) {
	var out *domain.SetupGrant
	err := s.changeSetupGrants(func(tx *sql.Tx, _ int64) error {
		if _, err := revokeSetupGrant(tx, k, by, at); err != nil {
			return err
		}
		var err error
		if out, err = getSetupGrant(tx, k); err == nil && out == nil {
			err = domain.ErrSetupGrantNotFound
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RevokeSetupGrants implements domain.SetupGrantStore.
func (s *Store) RevokeSetupGrants(r domain.SetupGrantRevocation) (int, error) {
	revoked := 0
	err := s.changeSetupGrants(func(tx *sql.Tx, _ int64) error {
		for _, op := range r.Operations {
			if r.AllTeams {
				res, err := tx.Exec(`UPDATE setup_grants SET state = 'revoked', revoked_at = $1, revoked_by_id = $2, revoked_by_name = $3, revoked_by_kind = $4
					WHERE service_principal = $5 AND operation = $6 AND state = 'active'`,
					r.At.UTC().Round(0), r.By.ID, r.By.Username, r.By.Kind, r.ServicePrincipal, op)
				if err != nil {
					return fmt.Errorf("revoke setup grants: %w", err)
				}
				n, err := res.RowsAffected()
				if err != nil {
					return fmt.Errorf("revoke setup grants: %w", err)
				}
				revoked += int(n)
				continue
			}
			for _, team := range r.TeamIDs {
				ok, err := revokeSetupGrant(tx, domain.SetupGrantKey{ServicePrincipal: r.ServicePrincipal, Operation: op, TeamID: team}, r.By, r.At)
				if err != nil {
					return err
				}
				if ok {
					revoked++
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return revoked, nil
}

// ImportSetupGrants implements domain.BackupStore.
func (s *Store) ImportSetupGrants(rules []domain.SetupGrantRule, grants []domain.SetupGrant, revision int64) error {
	return s.changeSetupGrants(func(tx *sql.Tx, _ int64) error {
		for _, r := range rules {
			if err := saveSetupRule(tx, r); err != nil {
				return err
			}
		}
		for _, g := range grants {
			if err := insertSetupGrant(tx, g); err != nil {
				return err
			}
		}
		return setSetupRevision(tx, revision)
	})
}
