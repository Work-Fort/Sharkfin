-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
-- Media attachments. A row starts 'pending' (uploaded, not yet sent) bound to
-- its uploader and channel, and becomes 'attached' when a message claims it.
-- Pending rows older than the cleanup window are swept with their blobs.
CREATE TABLE attachments (
    id                   TEXT PRIMARY KEY,
    uploader_identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    channel_id           INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    message_id           INTEGER REFERENCES messages(id) ON DELETE CASCADE,
    position             INTEGER NOT NULL DEFAULT 0,
    backend              TEXT NOT NULL,
    object_key           TEXT NOT NULL,
    filename             TEXT NOT NULL,
    content_type         TEXT NOT NULL,
    size_bytes           INTEGER NOT NULL,
    sha256               TEXT NOT NULL,
    width                INTEGER,
    height               INTEGER,
    duration_ms          INTEGER,
    status               TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'attached')),
    created_at           TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    attached_at          TIMESTAMP
);
CREATE INDEX idx_attachments_message_id ON attachments(message_id);
CREATE INDEX idx_attachments_status_created ON attachments(status, created_at);

INSERT INTO permissions (name) VALUES ('upload_media');
INSERT INTO role_permissions (role, permission)
SELECT DISTINCT role, 'upload_media' FROM role_permissions WHERE permission = 'send_message';

-- +goose Down
DELETE FROM role_permissions WHERE permission = 'upload_media';
DELETE FROM permissions WHERE name = 'upload_media';
DROP TABLE attachments;
