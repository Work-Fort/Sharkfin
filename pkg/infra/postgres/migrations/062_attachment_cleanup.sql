-- SPDX-License-Identifier: Apache-2.0
-- Removing attachments from messages. A removed attachment keeps its row as a
-- tombstone (removed_at); its file is deleted later, through unused_files, once
-- nothing refers to it. pinned and held protect an attachment from removal.

-- +goose Up
ALTER TABLE attachments ADD COLUMN removed_at TIMESTAMPTZ;
ALTER TABLE attachments ADD COLUMN removal_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE attachments ADD COLUMN pinned BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE attachments ADD COLUMN held BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX idx_attachments_object ON attachments(backend, object_key);

-- What a preview token stands for, by the hash of the token.
CREATE TABLE attachment_prune_previews (
    token_hash  TEXT PRIMARY KEY,
    identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    preview     TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL
);

-- The answers of prunes, for repeats with the same idempotency key.
CREATE TABLE attachment_prune_runs (
    identity_id     TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    idempotency_key TEXT NOT NULL,
    token_hash      TEXT NOT NULL,
    result          TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (identity_id, idempotency_key)
);

-- channel_uuid '' is the Fort's policy. No row: disabled for the Fort, inherit
-- for a channel.
CREATE TABLE attachment_retention_policies (
    channel_uuid TEXT PRIMARY KEY,
    mode         TEXT NOT NULL CHECK (mode IN ('inherit', 'disabled', 'ttl')),
    ttl_seconds  BIGINT NOT NULL DEFAULT 0,
    revision     BIGINT NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL
);

-- Files that nothing refers to, waiting to be deleted.
CREATE TABLE unused_files (
    backend    TEXT NOT NULL,
    object_key TEXT NOT NULL,
    bytes      BIGINT NOT NULL,
    poster     BOOLEAN NOT NULL,
    queued_at  TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (backend, object_key)
);

-- +goose Down
DROP TABLE unused_files;
DROP TABLE attachment_retention_policies;
DROP TABLE attachment_prune_runs;
DROP TABLE attachment_prune_previews;
DROP INDEX idx_attachments_object;
ALTER TABLE attachments DROP COLUMN held;
ALTER TABLE attachments DROP COLUMN pinned;
ALTER TABLE attachments DROP COLUMN removal_reason;
ALTER TABLE attachments DROP COLUMN removed_at;
