-- SPDX-License-Identifier: Apache-2.0
-- Previews of links in messages (workfort/sharkfin/v1/message_api.proto).

-- +goose Up
-- What was read from each URL. The files are in the media store.
CREATE TABLE link_preview_cache (
    -- SHA-256 of the normalized URL.
    url_hash           TEXT PRIMARY KEY,
    url                TEXT NOT NULL,
    status             TEXT NOT NULL CHECK (status IN ('ready', 'empty', 'error')),
    site_name          TEXT NOT NULL DEFAULT '',
    title              TEXT NOT NULL DEFAULT '',
    description        TEXT NOT NULL DEFAULT '',
    theme_color        TEXT NOT NULL DEFAULT '',
    card_type          TEXT NOT NULL DEFAULT '',
    image_key          TEXT NOT NULL DEFAULT '',
    image_content_type TEXT NOT NULL DEFAULT '',
    image_width        INTEGER NOT NULL DEFAULT 0,
    image_height       INTEGER NOT NULL DEFAULT 0,
    image_alt          TEXT NOT NULL DEFAULT '',
    icon_key           TEXT NOT NULL DEFAULT '',
    icon_content_type  TEXT NOT NULL DEFAULT '',
    icon_width         INTEGER NOT NULL DEFAULT 0,
    icon_height        INTEGER NOT NULL DEFAULT 0,
    fetched_at         TIMESTAMPTZ NOT NULL,
    expires_at         TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_link_preview_cache_expiry ON link_preview_cache(expires_at);

-- The links of a message. One has no row in the cache until it was read.
CREATE TABLE message_link_previews (
    message_id BIGINT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    position   INTEGER NOT NULL,
    url_hash   TEXT NOT NULL,
    url        TEXT NOT NULL,
    PRIMARY KEY (message_id, position)
);
CREATE INDEX idx_message_link_previews_url ON message_link_previews(url_hash);

-- Removed is final: a page that is read later must not bring the previews back.
CREATE TABLE message_link_preview_state (
    message_id BIGINT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    pending    BOOLEAN NOT NULL DEFAULT FALSE,
    removed    BOOLEAN NOT NULL DEFAULT FALSE,
    removed_at TIMESTAMPTZ,
    -- An identity ID; not a reference, so that it outlives the identity.
    removed_by TEXT NOT NULL DEFAULT '',
    CHECK (NOT (pending AND removed))
);
CREATE INDEX idx_message_link_preview_state_pending ON message_link_preview_state(message_id) WHERE pending;

-- +goose Down
DROP TABLE message_link_preview_state;
DROP TABLE message_link_previews;
DROP TABLE link_preview_cache;
