-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- The notify level an identity's new channel memberships start with. Existing
-- memberships keep theirs.
ALTER TABLE identity_notification_preferences ADD COLUMN default_channel_notify_level TEXT NOT NULL DEFAULT 'mentions'
    CHECK (default_channel_notify_level IN ('all', 'mentions', 'none'));

-- +goose Down
ALTER TABLE identity_notification_preferences DROP COLUMN default_channel_notify_level;
