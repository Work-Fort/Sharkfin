-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
INSERT OR IGNORE INTO roles (name, built_in) VALUES ('super_admin', 1);
INSERT OR IGNORE INTO role_permissions (role, permission)
SELECT 'super_admin', name FROM permissions;

-- +goose Down
DELETE FROM role_permissions WHERE role = 'super_admin';
DELETE FROM roles WHERE name = 'super_admin';
