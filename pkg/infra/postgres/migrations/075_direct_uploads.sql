-- SPDX-License-Identifier: Apache-2.0
-- Uploads that go straight to the object store, the objects to delete once their
-- rows are gone, and files kept in the database itself.

-- +goose Up
-- A row lives until expires_at, also after the commit, which is then repeatable.
-- Until late_at, an upload that began before its URL expired can still arrive.
CREATE TABLE pending_direct_uploads (
    id                   TEXT PRIMARY KEY,
    attachment_id        TEXT NOT NULL UNIQUE,
    uploader_identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    channel_id           BIGINT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    backend              TEXT NOT NULL,
    staging_key          TEXT NOT NULL,
    object_key           TEXT NOT NULL,
    filename             TEXT NOT NULL,
    declared_type        TEXT NOT NULL,
    size_bytes           BIGINT NOT NULL,
    width                INTEGER,
    height               INTEGER,
    duration_ms          BIGINT,
    created_at           TIMESTAMPTZ NOT NULL,
    expires_at           TIMESTAMPTZ NOT NULL,
    late_at              TIMESTAMPTZ NOT NULL,
    committed_at         TIMESTAMPTZ,
    quota_settled        BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX idx_pending_direct_uploads_expires ON pending_direct_uploads(expires_at);

-- Written by the triggers, so that a cascade can't lose an object. What something
-- still refers to isn't deleted.
CREATE TABLE object_deletions (
    id         BIGSERIAL PRIMARY KEY,
    backend    TEXT NOT NULL,
    object_key TEXT NOT NULL,
    bytes      BIGINT NOT NULL DEFAULT 0,
    poster     BOOLEAN NOT NULL DEFAULT FALSE,
    not_before TIMESTAMPTZ NOT NULL,
    UNIQUE (backend, object_key, not_before)
);

-- The file of a removed attachment is in unused_files, or deleted.
-- +goose StatementBegin
CREATE FUNCTION queue_attachment_object_deletion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO object_deletions (backend, object_key, bytes, poster, not_before)
    VALUES (OLD.backend, OLD.object_key, OLD.size_bytes + COALESCE(OLD.poster_bytes, 0),
        OLD.content_type LIKE 'model/%', '1970-01-01 00:00:00+00')
    ON CONFLICT DO NOTHING;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER attachments_object_deletion AFTER DELETE ON attachments
    FOR EACH ROW WHEN (OLD.removed_at IS NULL) EXECUTE FUNCTION queue_attachment_object_deletion();

-- The staging key twice, for an upload that arrives late. The other key only when
-- a copy may be there without an attachment.
-- +goose StatementBegin
CREATE FUNCTION queue_direct_upload_object_deletion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO object_deletions (backend, object_key, not_before)
    VALUES (OLD.backend, OLD.staging_key, OLD.expires_at), (OLD.backend, OLD.staging_key, OLD.late_at)
    ON CONFLICT DO NOTHING;
    INSERT INTO object_deletions (backend, object_key, not_before)
    SELECT OLD.backend, OLD.object_key, OLD.expires_at
    WHERE OLD.committed_at IS NULL OR NOT EXISTS (SELECT 1 FROM attachments WHERE id = OLD.attachment_id)
    ON CONFLICT DO NOTHING;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER pending_direct_uploads_object_deletion AFTER DELETE ON pending_direct_uploads
    FOR EACH ROW EXECUTE FUNCTION queue_direct_upload_object_deletion();

-- The "db" storage backend. A file written again gets a new blob_id.
CREATE TABLE media_blobs (
    object_key   TEXT PRIMARY KEY,
    blob_id      TEXT NOT NULL UNIQUE,
    content_type TEXT NOT NULL,
    size_bytes   BIGINT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL
);
CREATE TABLE media_blob_chunks (
    blob_id  TEXT NOT NULL REFERENCES media_blobs(blob_id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    data     BYTEA NOT NULL,
    PRIMARY KEY (blob_id, position)
);

-- +goose Down
DROP TABLE media_blob_chunks;
DROP TABLE media_blobs;
DROP TRIGGER pending_direct_uploads_object_deletion ON pending_direct_uploads;
DROP FUNCTION queue_direct_upload_object_deletion();
DROP TRIGGER attachments_object_deletion ON attachments;
DROP FUNCTION queue_attachment_object_deletion();
DROP TABLE object_deletions;
DROP TABLE pending_direct_uploads;
