-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- note came with the choice (never the free text answer, which is other_text).
-- outcome is JSON that says what the answer led to; the asker may change it
-- later, unlike the answer itself. NULL until someone sets it.
ALTER TABLE message_prompt_responses ADD COLUMN note TEXT NOT NULL DEFAULT '';
ALTER TABLE message_prompt_responses ADD COLUMN outcome TEXT;

-- +goose Down
ALTER TABLE message_prompt_responses DROP COLUMN outcome;
ALTER TABLE message_prompt_responses DROP COLUMN note;
