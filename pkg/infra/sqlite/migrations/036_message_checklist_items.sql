-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- Per-item state of checklist cards (sharkfin ask --checklist).
CREATE TABLE IF NOT EXISTS message_checklist_items (
    message_id          INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    item_id             TEXT    NOT NULL,
    checked             INTEGER NOT NULL DEFAULT 0,
    checked_by_id       TEXT    REFERENCES identities(id) ON DELETE SET NULL,
    checked_by_username TEXT    NOT NULL DEFAULT '',
    checked_at          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (message_id, item_id)
);

-- A checklist locks once: on completion or resolution.
CREATE UNIQUE INDEX IF NOT EXISTS idx_message_prompt_responses_checklist
    ON message_prompt_responses(message_id) WHERE kind = 'checklist';

-- +goose Down
DROP INDEX IF EXISTS idx_message_prompt_responses_checklist;
DROP TABLE IF EXISTS message_checklist_items;
