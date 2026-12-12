-- SPDX-License-Identifier: Apache-2.0
-- Add 2-tier sub-channel parent relationship and short display label.

-- +goose Up
ALTER TABLE channels ADD COLUMN IF NOT EXISTS parent_id BIGINT REFERENCES channels(id) ON DELETE SET NULL;
ALTER TABLE channels ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_channels_parent_id ON channels(parent_id);

-- +goose Down
DROP INDEX IF EXISTS idx_channels_parent_id;
ALTER TABLE channels DROP COLUMN IF EXISTS display_name;
ALTER TABLE channels DROP COLUMN IF EXISTS parent_id;
