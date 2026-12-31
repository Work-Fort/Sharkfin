-- SPDX-License-Identifier: Apache-2.0
-- Live designs: what someone shows in a channel while they work on it
-- (workfort/sharkfin/v1/live_design.proto).

-- +goose Up
CREATE TABLE live_designs (
    id                TEXT PRIMARY KEY,
    channel_id        BIGINT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    owner_identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    title             TEXT NOT NULL,
    kind              TEXT NOT NULL CHECK (kind IN ('artifact', 'web_preview', 'cad_live')),
    status            TEXT NOT NULL CHECK (status IN ('live', 'ended')),
    revision          BIGINT NOT NULL CHECK (revision >= 1),
    -- The message that announces it.
    message_id        BIGINT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    attachment_id     TEXT NOT NULL DEFAULT '',
    -- An opaque reference; never an address or a credential.
    preview_ref       TEXT NOT NULL DEFAULT '',
    ended_snapshot_attachment_id TEXT NOT NULL DEFAULT '',
    started_at        TIMESTAMPTZ NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL,
    ended_at          TIMESTAMPTZ,
    CHECK ((status = 'ended') = (ended_at IS NOT NULL)),
    CHECK ((kind = 'artifact' AND attachment_id <> '' AND preview_ref = '')
        OR (kind <> 'artifact' AND attachment_id = '' AND preview_ref <> ''))
);
CREATE INDEX idx_live_designs_channel ON live_designs(channel_id, status, updated_at);
CREATE UNIQUE INDEX idx_live_designs_preview_ref ON live_designs(preview_ref) WHERE preview_ref <> '';

-- +goose Down
DROP TABLE live_designs;
