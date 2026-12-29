-- SPDX-License-Identifier: Apache-2.0
-- Sizes of the files stored beside an attachment (the poster of a 3D model) and
-- a custom emoji or sticker (its still picture), for storage accounting. NULL
-- until measured.

-- +goose Up
ALTER TABLE attachments ADD COLUMN poster_bytes INTEGER;
ALTER TABLE custom_media ADD COLUMN still_bytes INTEGER;

-- +goose Down
ALTER TABLE custom_media DROP COLUMN still_bytes;
ALTER TABLE attachments DROP COLUMN poster_bytes;
