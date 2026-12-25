-- SPDX-License-Identifier: Apache-2.0
-- The revision whose content a policy rollback brought back.

-- +goose Up
ALTER TABLE policy_revisions ADD COLUMN rolled_back_from INTEGER;

-- +goose Down
ALTER TABLE policy_revisions DROP COLUMN rolled_back_from;
