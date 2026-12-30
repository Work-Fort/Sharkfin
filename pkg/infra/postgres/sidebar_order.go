// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// ListSidebarOrders implements domain.SidebarOrderStore.
func (s *Store) ListSidebarOrders(identityID string) ([]domain.SidebarOrder, error) {
	rows, err := s.db.Query(`SELECT o.identity_id, o.parent_channel_id, o.revision, c.child_channel_id
		FROM sidebar_orders o
		LEFT JOIN sidebar_order_children c ON c.identity_id = o.identity_id AND c.parent_channel_id = o.parent_channel_id
		WHERE $1 = '' OR o.identity_id = $1
		ORDER BY o.identity_id, o.parent_channel_id, c.position`, identityID)
	if err != nil {
		return nil, fmt.Errorf("list sidebar orders: %w", err)
	}
	defer rows.Close()
	var out []domain.SidebarOrder
	for rows.Next() {
		var o domain.SidebarOrder
		var child sql.NullInt64
		if err := rows.Scan(&o.IdentityID, &o.ParentID, &o.Revision, &child); err != nil {
			return nil, fmt.Errorf("scan sidebar order: %w", err)
		}
		if n := len(out); n == 0 || out[n-1].IdentityID != o.IdentityID || out[n-1].ParentID != o.ParentID {
			out = append(out, o)
		}
		if child.Valid {
			last := &out[len(out)-1]
			last.ChildIDs = append(last.ChildIDs, child.Int64)
		}
	}
	return out, rows.Err()
}

// SetSidebarOrder implements domain.SidebarOrderStore.
func (s *Store) SetSidebarOrder(o domain.SidebarOrder) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	// The write itself checks the revision, so of two at once only one passes.
	query := `UPDATE sidebar_orders SET revision = revision + 1
		WHERE identity_id = $1 AND parent_channel_id = $2 AND revision = $3`
	args := []any{o.IdentityID, o.ParentID, o.Revision}
	if o.Revision == 0 {
		query = `INSERT INTO sidebar_orders (identity_id, parent_channel_id, revision) VALUES ($1, $2, 1)
			ON CONFLICT (identity_id, parent_channel_id) DO NOTHING`
		args = args[:2]
	}
	res, err := tx.Exec(query, args...)
	if err != nil {
		return 0, fmt.Errorf("set sidebar order: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, fmt.Errorf("set sidebar order: %w", err)
	} else if n == 0 {
		return 0, domain.ErrSidebarOrderStale
	}
	if _, err := tx.Exec("DELETE FROM sidebar_order_children WHERE identity_id = $1 AND parent_channel_id = $2", o.IdentityID, o.ParentID); err != nil {
		return 0, fmt.Errorf("clear sidebar order: %w", err)
	}
	if err := insertSidebarChildren(tx, o); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return o.Revision + 1, nil
}

// ImportSidebarOrder implements domain.BackupStore.
func (s *Store) ImportSidebarOrder(o domain.SidebarOrder) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO sidebar_orders (identity_id, parent_channel_id, revision) VALUES ($1, $2, $3)", o.IdentityID, o.ParentID, o.Revision); err != nil {
		return fmt.Errorf("import sidebar order: %w", err)
	}
	if err := insertSidebarChildren(tx, o); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func insertSidebarChildren(tx *sql.Tx, o domain.SidebarOrder) error {
	for i, child := range o.ChildIDs {
		if _, err := tx.Exec("INSERT INTO sidebar_order_children (identity_id, parent_channel_id, child_channel_id, position) VALUES ($1, $2, $3, $4)",
			o.IdentityID, o.ParentID, child, i); err != nil {
			return fmt.Errorf("save sidebar order: %w", err)
		}
	}
	return nil
}
