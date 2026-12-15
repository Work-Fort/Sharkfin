-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
-- Retry-safe sends: a key is unique per sender identity across all channels.
ALTER TABLE messages ADD COLUMN idempotency_key TEXT;
CREATE UNIQUE INDEX idx_messages_identity_idempotency_key
    ON messages (identity_id, idempotency_key) WHERE idempotency_key IS NOT NULL;

-- Set when the sender supplied the mention list, so readers must not derive
-- mentions from the body.
ALTER TABLE messages ADD COLUMN mentions_explicit BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE messages DROP COLUMN mentions_explicit;
DROP INDEX IF EXISTS idx_messages_identity_idempotency_key;
ALTER TABLE messages DROP COLUMN idempotency_key;
