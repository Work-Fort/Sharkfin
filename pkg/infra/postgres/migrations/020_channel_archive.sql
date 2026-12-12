-- SPDX-License-Identifier: Apache-2.0
-- Add channel archiving support (archived_at, archived_by, and archive_channel RBAC permission).

-- +goose Up
ALTER TABLE channels ADD COLUMN IF NOT EXISTS archived_at TIMESTAMP;
ALTER TABLE channels ADD COLUMN IF NOT EXISTS archived_by TEXT NOT NULL DEFAULT '';

INSERT INTO permissions (name) VALUES ('archive_channel') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('admin', 'archive_channel') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('super_admin', 'archive_channel') ON CONFLICT DO NOTHING;

-- +goose Down
ALTER TABLE channels DROP COLUMN IF EXISTS archived_by;
ALTER TABLE channels DROP COLUMN IF EXISTS archived_at;
DELETE FROM role_permissions WHERE permission = 'archive_channel';
DELETE FROM permissions WHERE name = 'archive_channel';
