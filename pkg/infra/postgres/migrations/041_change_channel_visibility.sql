-- SPDX-License-Identifier: Apache-2.0
-- Add the change_channel_visibility RBAC permission (make a channel public or private).

-- +goose Up
INSERT INTO permissions (name) VALUES ('change_channel_visibility') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('admin', 'change_channel_visibility') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('super_admin', 'change_channel_visibility') ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission = 'change_channel_visibility';
DELETE FROM permissions WHERE name = 'change_channel_visibility';
