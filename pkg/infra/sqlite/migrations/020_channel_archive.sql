-- SPDX-License-Identifier: Apache-2.0
-- Add channel archiving support (archived_at, archived_by, and archive_channel RBAC permission).

-- +goose Up
ALTER TABLE channels ADD COLUMN archived_at TIMESTAMP;
ALTER TABLE channels ADD COLUMN archived_by TEXT NOT NULL DEFAULT '';

INSERT OR IGNORE INTO permissions (name) VALUES ('archive_channel');
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('admin', 'archive_channel');
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('super_admin', 'archive_channel');

-- +goose Down
ALTER TABLE channels DROP COLUMN archived_by;
ALTER TABLE channels DROP COLUMN archived_at;
DELETE FROM role_permissions WHERE permission = 'archive_channel';
DELETE FROM permissions WHERE name = 'archive_channel';
