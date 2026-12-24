-- SPDX-License-Identifier: Apache-2.0
-- Public, expiring links to attachments (GET /s/{id}), and the permission to
-- make them. Rows stay after a link expired or was revoked, as the record of
-- who shared what.

-- +goose Up
CREATE TABLE media_share_links (
    id            TEXT PRIMARY KEY,
    attachment_id TEXT NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    channel_id    BIGINT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    created_by    TEXT NOT NULL REFERENCES identities(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at    TIMESTAMPTZ NOT NULL,
    revoked_at    TIMESTAMPTZ,
    revoked_by    TEXT REFERENCES identities(id)
);
CREATE INDEX idx_media_share_links_active ON media_share_links(attachment_id, revoked_at, expires_at);

INSERT INTO permissions (name) VALUES ('share_media') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('admin', 'share_media') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('super_admin', 'share_media') ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission = 'share_media';
DELETE FROM permissions WHERE name = 'share_media';
DROP TABLE media_share_links;
