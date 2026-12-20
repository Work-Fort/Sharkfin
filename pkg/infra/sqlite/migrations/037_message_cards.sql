-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- Stored revisions of an agent's A2UI card. Revision 1 is the sent card; rows
-- are never changed. messages.metadata a2ui_card is always the latest one.
CREATE TABLE IF NOT EXISTS message_card_revisions (
    message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    revision   INTEGER NOT NULL,
    card       TEXT    NOT NULL,
    closed     INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (message_id, revision)
);

-- What a person did on a card. payload is private: see docs/a2ui-card-actions.
CREATE TABLE IF NOT EXISTS message_card_actions (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id          INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    revision            INTEGER NOT NULL,
    actor_id            TEXT    NOT NULL REFERENCES identities(id),
    click_id            TEXT    NOT NULL,
    name                TEXT    NOT NULL,
    source_component_id TEXT    NOT NULL,
    payload             TEXT    NOT NULL DEFAULT '',
    reply_message_id    INTEGER REFERENCES messages(id) ON DELETE SET NULL,
    created_at          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (message_id, actor_id, click_id)
);

-- Who may read the payloads of a card: saved when the card is sent.
CREATE TABLE IF NOT EXISTS message_card_readers (
    message_id  INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    identity_id TEXT    NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    PRIMARY KEY (message_id, identity_id)
);

-- +goose Down
DROP TABLE IF EXISTS message_card_readers;
DROP TABLE IF EXISTS message_card_actions;
DROP TABLE IF EXISTS message_card_revisions;
