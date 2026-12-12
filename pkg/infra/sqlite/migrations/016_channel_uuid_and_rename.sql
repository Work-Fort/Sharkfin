-- SPDX-License-Identifier: Apache-2.0
-- Add immutable v4 UUIDs to channels and the rename_channel RBAC permission.

-- +goose Up
ALTER TABLE channels ADD COLUMN uuid TEXT NOT NULL DEFAULT '';

UPDATE channels
SET uuid = lower(
    hex(randomblob(4)) || '-' ||
    hex(randomblob(2)) || '-4' ||
    substr(hex(randomblob(2)), 2) || '-' ||
    substr('89ab', abs(random()) % 4 + 1, 1) ||
    substr(hex(randomblob(2)), 2) || '-' ||
    hex(randomblob(6))
)
WHERE uuid = '';

CREATE UNIQUE INDEX idx_channels_uuid ON channels(uuid);

INSERT OR IGNORE INTO permissions (name) VALUES ('rename_channel');
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('admin', 'rename_channel');

-- +goose Down
DROP INDEX IF EXISTS idx_channels_uuid;
ALTER TABLE channels DROP COLUMN uuid;
DELETE FROM role_permissions WHERE permission = 'rename_channel';
DELETE FROM permissions WHERE name = 'rename_channel';
