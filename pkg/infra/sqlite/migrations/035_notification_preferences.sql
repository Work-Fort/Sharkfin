-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
-- Per-identity notification modes for /notifications/subscribe surfaces.
CREATE TABLE identity_notification_preferences (
    identity_id  TEXT PRIMARY KEY REFERENCES identities(id) ON DELETE CASCADE,
    desktop_mode TEXT NOT NULL DEFAULT 'all',
    mobile_mode  TEXT NOT NULL DEFAULT 'starred_mentions',
    updated_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- +goose Down
DROP TABLE IF EXISTS identity_notification_preferences;
