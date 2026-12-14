-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
-- Per-channel sequential message numbers (Option A, #sharkfin#4649).
-- messages.id stays the global key for FKs, read cursors and watch resume
-- cursors; messages.seq is the human-facing 1..N number within a channel
-- (DMs included). channels.last_seq is the allocation counter.
ALTER TABLE channels ADD COLUMN last_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE messages ADD COLUMN seq INTEGER NOT NULL DEFAULT 0;

UPDATE messages SET seq = numbered.rn
FROM (
    SELECT id, ROW_NUMBER() OVER (PARTITION BY channel_id ORDER BY id ASC) AS rn
    FROM messages
) AS numbered
WHERE messages.id = numbered.id;

UPDATE channels SET last_seq = COALESCE(
    (SELECT MAX(seq) FROM messages WHERE messages.channel_id = channels.id), 0);

CREATE UNIQUE INDEX idx_messages_channel_seq ON messages (channel_id, seq);

-- +goose Down
DROP INDEX IF EXISTS idx_messages_channel_seq;
ALTER TABLE messages DROP COLUMN seq;
ALTER TABLE channels DROP COLUMN last_seq;
