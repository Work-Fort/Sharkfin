-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
INSERT INTO roles (name, built_in) VALUES ('super_admin', TRUE) ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
SELECT 'super_admin', name FROM permissions ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE role = 'super_admin';
DELETE FROM roles WHERE name = 'super_admin';
