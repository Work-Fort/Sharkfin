-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- Answers to questions asked in chat (sharkfin ask). kind 'question' allows a
-- single answer per message; 'poll' (later) allows one per responder.
CREATE TABLE IF NOT EXISTS message_prompt_responses (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id            INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    kind                  TEXT    NOT NULL DEFAULT 'question',
    responder_identity_id TEXT    NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    choices               TEXT    NOT NULL DEFAULT '[]',
    other_text            TEXT,
    reply_message_id      INTEGER REFERENCES messages(id) ON DELETE SET NULL,
    responded_at          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (message_id, responder_identity_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_message_prompt_responses_question
    ON message_prompt_responses(message_id) WHERE kind = 'question';

-- +goose Down
DROP INDEX IF EXISTS idx_message_prompt_responses_question;
DROP TABLE IF EXISTS message_prompt_responses;
