-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- Errors a viewer's app reported for a card as the agent sent it. A row holds
-- the code and, when they exist in that revision, the component ID and path:
-- no name, count, time or text. See docs/a2ui-card-actions.md.
CREATE TABLE IF NOT EXISTS message_card_errors (
    message_id   BIGINT  NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    revision     INTEGER NOT NULL,
    code         TEXT    NOT NULL,
    component_id TEXT    NOT NULL DEFAULT '',
    path         TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (message_id, revision, code, component_id, path)
);

-- +goose Down
DROP TABLE IF EXISTS message_card_errors;
