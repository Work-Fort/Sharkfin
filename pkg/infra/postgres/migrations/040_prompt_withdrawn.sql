-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- A question its asker withdrew: the row locks the card like an answer, but
-- withdrawn is set, choices is empty and withdraw_reason says why (optional).
ALTER TABLE message_prompt_responses ADD COLUMN withdrawn BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE message_prompt_responses ADD COLUMN withdraw_reason TEXT;

-- +goose Down
ALTER TABLE message_prompt_responses DROP COLUMN withdraw_reason;
ALTER TABLE message_prompt_responses DROP COLUMN withdrawn;
