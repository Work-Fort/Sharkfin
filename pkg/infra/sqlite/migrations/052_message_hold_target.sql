-- SPDX-License-Identifier: Apache-2.0
-- The hold_target in a message's sender metadata, to find the channels where a
-- held agent posted without reading every message.

-- +goose Up
ALTER TABLE messages ADD COLUMN hold_target TEXT;
UPDATE messages
    SET hold_target = CASE WHEN json_valid(metadata) THEN json_extract(metadata, '$.sender_metadata.hold_target') END
    WHERE metadata LIKE '%"hold_target"%';
CREATE INDEX idx_messages_hold_target ON messages (hold_target, channel_id) WHERE hold_target IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_messages_hold_target;
ALTER TABLE messages DROP COLUMN hold_target;
