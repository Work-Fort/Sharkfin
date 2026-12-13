-- SPDX-License-Identifier: Apache-2.0

-- Mention groups gain a mode: 'broadcast' (existing behavior, any number of
-- members) or 'exclusive' (a claimable role handle with at most one holder).

-- +goose Up
ALTER TABLE mention_groups ADD COLUMN mode TEXT NOT NULL DEFAULT 'broadcast';

-- +goose Down
ALTER TABLE mention_groups DROP COLUMN mode;
