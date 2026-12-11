-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
ALTER TABLE messages ADD COLUMN metadata TEXT;

-- +goose Down
ALTER TABLE messages DROP COLUMN IF EXISTS metadata;
