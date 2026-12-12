-- SPDX-License-Identifier: Apache-2.0
-- Track when each read cursor last advanced.

-- +goose Up
ALTER TABLE read_cursors ADD COLUMN updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP;

-- +goose Down
ALTER TABLE read_cursors DROP COLUMN IF EXISTS updated_at;
