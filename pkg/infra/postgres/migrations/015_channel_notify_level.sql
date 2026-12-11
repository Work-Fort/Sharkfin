-- SPDX-License-Identifier: Apache-2.0
-- Add per-channel notification watch level for identities.

-- +goose Up
ALTER TABLE channel_members ADD COLUMN notify_level TEXT NOT NULL DEFAULT 'all';

-- +goose Down
ALTER TABLE channel_members DROP COLUMN notify_level;
