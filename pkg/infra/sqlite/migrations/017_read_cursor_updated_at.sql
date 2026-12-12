-- SPDX-License-Identifier: Apache-2.0
-- Track when each read cursor last advanced.

-- +goose Up
ALTER TABLE read_cursors ADD COLUMN updated_at TIMESTAMP;
UPDATE read_cursors SET updated_at = CURRENT_TIMESTAMP WHERE updated_at IS NULL;

-- +goose Down
ALTER TABLE read_cursors DROP COLUMN updated_at;
