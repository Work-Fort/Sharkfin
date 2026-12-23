-- SPDX-License-Identifier: Apache-2.0
-- Add the move_channel RBAC permission (put a channel under a parent, or back at the top level).

-- +goose Up
INSERT OR IGNORE INTO permissions (name) VALUES ('move_channel');
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('admin', 'move_channel');
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('super_admin', 'move_channel');

-- +goose Down
DELETE FROM role_permissions WHERE permission = 'move_channel';
DELETE FROM permissions WHERE name = 'move_channel';
