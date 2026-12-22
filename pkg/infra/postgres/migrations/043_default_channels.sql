-- SPDX-License-Identifier: Apache-2.0
-- Default channels: new users join every channel that has a default_level, with
-- that notification level. defaults_joined records that an identity already got
-- them, so a later change only affects new users. The daemon fills the flags
-- once from the old auto_join_channels setting and --seed-channels.

-- +goose Up
ALTER TABLE channels ADD COLUMN default_level TEXT CHECK (default_level IN ('all', 'mentions', 'none'));
ALTER TABLE identities ADD COLUMN defaults_joined BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE identities SET defaults_joined = TRUE WHERE id IN (SELECT identity_id FROM channel_members);
INSERT INTO permissions (name) VALUES ('set_default_channel') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('admin', 'set_default_channel') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('super_admin', 'set_default_channel') ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission = 'set_default_channel';
DELETE FROM permissions WHERE name = 'set_default_channel';
ALTER TABLE identities DROP COLUMN defaults_joined;
ALTER TABLE channels DROP COLUMN default_level;
