-- SPDX-License-Identifier: Apache-2.0
-- Admins have every permission that super admins have.

-- +goose Up
INSERT INTO role_permissions (role, permission) VALUES ('admin', 'emoji:manage') ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE role = 'admin' AND permission = 'emoji:manage';
