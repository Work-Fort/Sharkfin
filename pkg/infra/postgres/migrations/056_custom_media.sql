-- SPDX-License-Identifier: Apache-2.0
-- The catalog of custom emojis and stickers, their use in messages and
-- reactions, and the permissions for them. Assets are never deleted: retired
-- ones stay for the messages that use them.

-- +goose Up
CREATE TABLE custom_media (
    num        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id         TEXT NOT NULL UNIQUE,
    kind       TEXT NOT NULL CHECK (kind IN ('emoji', 'sticker')),
    scope      TEXT NOT NULL CHECK (scope IN ('fort', 'team')),
    team_id    TEXT NOT NULL DEFAULT '',
    name       TEXT NOT NULL,
    alt_text   TEXT NOT NULL,
    animated   BOOLEAN NOT NULL DEFAULT FALSE,
    width      INTEGER NOT NULL,
    height     INTEGER NOT NULL,
    bytes      BIGINT NOT NULL,
    sha256     TEXT NOT NULL,
    object_key TEXT NOT NULL,
    still_key  TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL REFERENCES identities(id),
    created_at TIMESTAMPTZ NOT NULL,
    retired_by TEXT REFERENCES identities(id),
    retired_at TIMESTAMPTZ
);
-- Emojis and stickers share their names. Retiring frees one.
CREATE UNIQUE INDEX idx_custom_media_active_name ON custom_media(scope, team_id, name) WHERE retired_at IS NULL;

CREATE TABLE custom_media_limits (
    id                    INTEGER PRIMARY KEY CHECK (id = 1),
    emoji_max_bytes       BIGINT NOT NULL,
    emoji_max_dimension   INTEGER NOT NULL,
    sticker_max_bytes     BIGINT NOT NULL,
    sticker_max_dimension INTEGER NOT NULL,
    max_frames            INTEGER NOT NULL,
    max_total_pixels      BIGINT NOT NULL,
    max_assets            INTEGER NOT NULL
);
INSERT INTO custom_media_limits VALUES (1, 262144, 128, 2097152, 512, 100, 16000000, 1000);

-- Offsets are code points of messages.body.
CREATE TABLE message_custom_emojis (
    message_id    BIGINT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    start_offset  INTEGER NOT NULL,
    end_offset    INTEGER NOT NULL,
    media_id      TEXT NOT NULL REFERENCES custom_media(id),
    fallback_name TEXT NOT NULL,
    PRIMARY KEY (message_id, start_offset)
);
CREATE TABLE message_stickers (
    message_id BIGINT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    media_id   TEXT NOT NULL REFERENCES custom_media(id)
);

-- A custom reaction has the asset's ID here and in emoji, so that the unique
-- key covers it. No other emoji can look like an ID.
ALTER TABLE message_reactions ADD COLUMN custom_emoji_id TEXT;

INSERT INTO permissions (name) VALUES ('emoji:use'), ('emoji:manage') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) SELECT name, 'emoji:use' FROM roles ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('super_admin', 'emoji:manage') ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('emoji:use', 'emoji:manage');
DELETE FROM permissions WHERE name IN ('emoji:use', 'emoji:manage');
DELETE FROM message_reactions WHERE custom_emoji_id IS NOT NULL;
ALTER TABLE message_reactions DROP COLUMN custom_emoji_id;
DROP TABLE message_stickers;
DROP TABLE message_custom_emojis;
DROP TABLE custom_media_limits;
DROP TABLE custom_media;
