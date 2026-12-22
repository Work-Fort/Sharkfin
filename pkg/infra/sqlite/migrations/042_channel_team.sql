-- SPDX-License-Identifier: Apache-2.0
-- Channels get an optional Hive team ID, used only to group them, and the
-- set_channel_team RBAC permission to change it.

-- +goose Up
ALTER TABLE channels ADD COLUMN team_id TEXT;
INSERT OR IGNORE INTO permissions (name) VALUES ('set_channel_team');
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('admin', 'set_channel_team');
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('super_admin', 'set_channel_team');

-- +goose Down
DELETE FROM role_permissions WHERE permission = 'set_channel_team';
DELETE FROM permissions WHERE name = 'set_channel_team';
ALTER TABLE channels DROP COLUMN team_id;
