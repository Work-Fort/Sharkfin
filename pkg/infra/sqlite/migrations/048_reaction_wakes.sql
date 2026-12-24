-- SPDX-License-Identifier: Apache-2.0
-- Reactions get an ID that only grows, so that watchers can resume after the
-- last one they saw. SQLite can't add such a column, so the table is rebuilt.

-- +goose Up
CREATE TABLE message_reactions_new (
    reaction_id INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id  INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    identity_id TEXT    NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    emoji       TEXT    NOT NULL,
    created_at  TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (message_id, identity_id, emoji)
);
INSERT INTO message_reactions_new (message_id, identity_id, emoji, created_at)
    SELECT message_id, identity_id, emoji, created_at FROM message_reactions ORDER BY created_at, rowid;
DROP TABLE message_reactions;
ALTER TABLE message_reactions_new RENAME TO message_reactions;
CREATE INDEX idx_message_reactions_message_id ON message_reactions(message_id);

-- Which reactions wake an agent: opted_in, all or none.
ALTER TABLE identity_notification_preferences ADD COLUMN reaction_wakes TEXT NOT NULL DEFAULT 'opted_in';
CREATE TABLE channel_reaction_wakes (
    identity_id TEXT    NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    channel_id  INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    mode        TEXT    NOT NULL,
    PRIMARY KEY (identity_id, channel_id)
);

-- +goose Down
DROP TABLE channel_reaction_wakes;
ALTER TABLE identity_notification_preferences DROP COLUMN reaction_wakes;
CREATE TABLE message_reactions_old (
    message_id  INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    identity_id TEXT    NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    emoji       TEXT    NOT NULL,
    created_at  TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (message_id, identity_id, emoji)
);
INSERT INTO message_reactions_old (message_id, identity_id, emoji, created_at)
    SELECT message_id, identity_id, emoji, created_at FROM message_reactions ORDER BY reaction_id;
DROP TABLE message_reactions;
ALTER TABLE message_reactions_old RENAME TO message_reactions;
CREATE INDEX idx_message_reactions_message_id ON message_reactions(message_id);
