-- SPDX-License-Identifier: Apache-2.0
-- The links to other messages (#channel#N) in the body of each message, resolved
-- when the text was stored. They stay with the channel when it is renamed. The
-- next migration, in Go, fills in those of older messages.

-- +goose Up
CREATE TABLE message_references (
    source_message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    target_channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    target_seq        INTEGER NOT NULL,
    PRIMARY KEY (source_message_id, target_channel_id, target_seq)
);
CREATE INDEX idx_message_references_target ON message_references(target_channel_id, target_seq, source_message_id);

-- +goose Down
DROP TABLE message_references;
