-- SPDX-License-Identifier: Apache-2.0
-- The hold_target in a message's sender metadata, to find the channels where a
-- held agent posted without reading every message.

-- +goose Up
ALTER TABLE messages ADD COLUMN hold_target TEXT;
-- Metadata is free text, and a cast fails on text that is not JSON: skip those.
-- +goose StatementBegin
DO $$
DECLARE
    m RECORD;
BEGIN
    FOR m IN SELECT id, metadata FROM messages WHERE metadata LIKE '%"hold_target"%' LOOP
        BEGIN
            UPDATE messages SET hold_target = m.metadata::json #>> '{sender_metadata,hold_target}' WHERE id = m.id;
        EXCEPTION WHEN data_exception THEN
            NULL;
        END;
    END LOOP;
END $$;
-- +goose StatementEnd
CREATE INDEX idx_messages_hold_target ON messages (hold_target, channel_id) WHERE hold_target IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_messages_hold_target;
ALTER TABLE messages DROP COLUMN hold_target;
