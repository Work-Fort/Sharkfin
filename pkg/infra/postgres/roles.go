// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// CreateRole inserts a new custom role.
func (s *Store) CreateRole(name string) error {
	_, err := s.db.Exec("INSERT INTO roles (name) VALUES ($1)", name)
	if err != nil {
		return fmt.Errorf("create role: %w", err)
	}
	return nil
}

// DeleteRole removes a custom role. Built-in roles cannot be deleted.
func (s *Store) DeleteRole(name string) error {
	res, err := s.db.Exec("DELETE FROM roles WHERE name = $1 AND built_in = FALSE", name)
	if err != nil {
		return fmt.Errorf("delete role: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete role rows affected: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("role not found or is built-in: %s", name)
	}
	return nil
}

// ListRoles returns all roles ordered by name.
func (s *Store) ListRoles() ([]domain.Role, error) {
	rows, err := s.db.Query("SELECT name, built_in FROM roles ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}
	defer rows.Close()

	var roles []domain.Role
	for rows.Next() {
		var r domain.Role
		if err := rows.Scan(&r.Name, &r.BuiltIn); err != nil {
			return nil, fmt.Errorf("scan role: %w", err)
		}
		roles = append(roles, r)
	}
	return roles, rows.Err()
}

// GrantPermission grants a permission to a role. If already granted, this is a no-op.
func (s *Store) GrantPermission(role, permission string) error {
	_, err := s.db.Exec(
		"INSERT INTO role_permissions (role, permission) VALUES ($1, $2) ON CONFLICT DO NOTHING",
		role, permission,
	)
	if err != nil {
		return fmt.Errorf("grant permission: %w", err)
	}
	return nil
}

// RevokePermission removes a permission from a role.
func (s *Store) RevokePermission(role, permission string) error {
	if role == domain.RoleSuperAdmin {
		return fmt.Errorf("cannot revoke permissions from %s role", domain.RoleSuperAdmin)
	}
	_, err := s.db.Exec(
		"DELETE FROM role_permissions WHERE role = $1 AND permission = $2",
		role, permission,
	)
	if err != nil {
		return fmt.Errorf("revoke permission: %w", err)
	}
	return nil
}

// GetRolePermissions returns all permissions granted to a role.
func (s *Store) GetRolePermissions(role string) ([]string, error) {
	rows, err := s.db.Query(
		"SELECT permission FROM role_permissions WHERE role = $1 ORDER BY permission",
		role,
	)
	if err != nil {
		return nil, fmt.Errorf("get role permissions: %w", err)
	}
	defer rows.Close()

	var perms []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scan permission: %w", err)
		}
		perms = append(perms, p)
	}
	return perms, rows.Err()
}

// GetUserPermissions returns all permissions for an identity based on their role.
// A super_admin has every one there is, and so has an admin unless it is an
// external account, also those that no role_permissions row gives the role.
func (s *Store) GetUserPermissions(username string) ([]string, error) {
	var all bool
	if err := s.db.QueryRow("SELECT role = 'super_admin' OR (role = 'admin' AND NOT external) FROM identities WHERE username = $1", username).Scan(&all); err == nil && all {
		rows, err := s.db.Query("SELECT name FROM permissions ORDER BY name")
		if err != nil {
			return nil, fmt.Errorf("get all permissions: %w", err)
		}
		defer rows.Close()
		var perms []string
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				return nil, fmt.Errorf("scan permission: %w", err)
			}
			perms = append(perms, p)
		}
		return perms, rows.Err()
	}

	rows, err := s.db.Query(`
		SELECT rp.permission
		FROM identities i
		JOIN role_permissions rp ON i.role = rp.role
		WHERE i.username = $1
		ORDER BY rp.permission
	`, username)
	if err != nil {
		return nil, fmt.Errorf("get user permissions: %w", err)
	}
	defer rows.Close()

	var perms []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scan permission: %w", err)
		}
		perms = append(perms, p)
	}
	return perms, rows.Err()
}

// HasPermission reports whether an identity has the given permission via their
// role. For who has every permission see GetUserPermissions.
func (s *Store) HasPermission(username, permission string) (bool, error) {
	var count int
	err := s.db.QueryRow(`
		SELECT COUNT(*)
		FROM identities i
		LEFT JOIN role_permissions rp ON i.role = rp.role AND rp.permission = $1
		WHERE i.username = $2 AND (i.role = 'super_admin' OR (i.role = 'admin' AND NOT i.external) OR rp.permission IS NOT NULL)
	`, permission, username).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("has permission: %w", err)
	}
	return count > 0, nil
}

// SetUserRole updates an identity's role. Returns an error if the identity does not exist.
func (s *Store) SetUserRole(username, role string) error {
	res, err := s.db.Exec("UPDATE identities SET role = $1 WHERE username = $2", role, username)
	if err != nil {
		return fmt.Errorf("set user role: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set user role rows affected: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("user not found: %s", username)
	}
	return nil
}

// SetUserType updates an identity's type. Returns an error if the identity does not exist.
func (s *Store) SetUserType(username, userType string) error {
	res, err := s.db.Exec("UPDATE identities SET type = $1 WHERE username = $2", userType, username)
	if err != nil {
		return fmt.Errorf("set user type: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set user type rows affected: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("user not found: %s", username)
	}
	return nil
}

// CountIdentitiesByRole returns the number of active identities holding the given role.
func (s *Store) CountIdentitiesByRole(role string) (int, error) {
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM identities WHERE role = $1 AND deactivated_at IS NULL", role).Scan(&count); err != nil {
		return 0, fmt.Errorf("count identities by role: %w", err)
	}
	return count, nil
}
