-- SPDX-License-Identifier: Apache-2.0
-- Message statistics count by time. The other columns let those counts read
-- only the index, not the messages.

-- +goose Up
CREATE INDEX idx_messages_created_at ON messages (created_at, channel_id, identity_id);

-- +goose Down
DROP INDEX IF EXISTS idx_messages_created_at;
