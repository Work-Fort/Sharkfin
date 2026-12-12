-- SPDX-License-Identifier: Apache-2.0
-- Add immutable v4 UUIDs to channels and the rename_channel RBAC permission.

-- +goose Up
ALTER TABLE channels ADD COLUMN uuid TEXT NOT NULL DEFAULT '';
UPDATE channels SET uuid = gen_random_uuid()::text WHERE uuid = '';
CREATE UNIQUE INDEX idx_channels_uuid ON channels(uuid);

INSERT INTO permissions (name) VALUES ('rename_channel') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('admin', 'rename_channel') ON CONFLICT DO NOTHING;

-- +goose Down
DROP INDEX IF EXISTS idx_channels_uuid;
ALTER TABLE channels DROP COLUMN IF EXISTS uuid;
DELETE FROM role_permissions WHERE permission = 'rename_channel';
DELETE FROM permissions WHERE name = 'rename_channel';
