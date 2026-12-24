-- SPDX-License-Identifier: Apache-2.0
-- Public, expiring links to attachments (GET /s/{id}), and the permission to
-- make them. Rows stay after a link expired or was revoked, as the record of
-- who shared what.

-- +goose Up
CREATE TABLE media_share_links (
    id            TEXT PRIMARY KEY,
    attachment_id TEXT NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    channel_id    INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    created_by    TEXT NOT NULL REFERENCES identities(id),
    created_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at    TIMESTAMP NOT NULL,
    revoked_at    TIMESTAMP,
    revoked_by    TEXT REFERENCES identities(id)
);
CREATE INDEX idx_media_share_links_active ON media_share_links(attachment_id, revoked_at, expires_at);

INSERT OR IGNORE INTO permissions (name) VALUES ('share_media');
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('admin', 'share_media');
INSERT OR IGNORE INTO role_permissions (role, permission) VALUES ('super_admin', 'share_media');

-- +goose Down
DELETE FROM role_permissions WHERE permission = 'share_media';
DELETE FROM permissions WHERE name = 'share_media';
DROP TABLE media_share_links;
