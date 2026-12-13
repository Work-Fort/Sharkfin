-- SPDX-License-Identifier: Apache-2.0

-- Mention groups gain a mode: 'broadcast' (existing behavior, any number of
-- members) or 'exclusive' (a claimable role handle with at most one holder).

-- last_holder_id remembers who held an exclusive handle before it was
-- released, so a runner that releases on shutdown and re-claims on boot does
-- not trigger a holder-change notice.

-- +goose Up
ALTER TABLE mention_groups ADD COLUMN mode TEXT NOT NULL DEFAULT 'broadcast';
ALTER TABLE mention_groups ADD COLUMN last_holder_id TEXT;

-- +goose Down
ALTER TABLE mention_groups DROP COLUMN last_holder_id;
ALTER TABLE mention_groups DROP COLUMN mode;
