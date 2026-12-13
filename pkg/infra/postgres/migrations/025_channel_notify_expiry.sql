-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
-- notify_expires_at is a Unix timestamp; NULL means a standing (permanent) watch.
ALTER TABLE channel_members ADD COLUMN notify_expires_at BIGINT;
ALTER TABLE channel_members ADD COLUMN notify_revert_level TEXT;

-- +goose Down
ALTER TABLE channel_members DROP COLUMN notify_revert_level;
ALTER TABLE channel_members DROP COLUMN notify_expires_at;
