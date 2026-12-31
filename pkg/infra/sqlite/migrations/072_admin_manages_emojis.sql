-- SPDX-License-Identifier: Apache-2.0
-- Admins have every permission that super admins have.

-- +goose Up
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('admin', 'emoji:manage');

-- +goose Down
DELETE FROM role_permissions WHERE role = 'admin' AND permission = 'emoji:manage';
