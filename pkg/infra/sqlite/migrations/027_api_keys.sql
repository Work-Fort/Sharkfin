-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- Addressable API keys: sessions that carry a key_id can be listed and revoked
-- individually through /api/v1/api-keys.
ALTER TABLE sessions ADD COLUMN key_id TEXT;
ALTER TABLE sessions ADD COLUMN name TEXT;
ALTER TABLE sessions ADD COLUMN key_prefix TEXT;
CREATE UNIQUE INDEX idx_sessions_key_id ON sessions(key_id);

-- +goose Down
DROP INDEX idx_sessions_key_id;
ALTER TABLE sessions DROP COLUMN key_prefix;
ALTER TABLE sessions DROP COLUMN name;
ALTER TABLE sessions DROP COLUMN key_id;
