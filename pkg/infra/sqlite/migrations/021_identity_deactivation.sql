-- SPDX-License-Identifier: Apache-2.0
-- Add identity deactivation timestamp so retired accounts stay hidden from active rosters while preserving message FKs.

-- +goose Up
ALTER TABLE identities ADD COLUMN deactivated_at TIMESTAMP;

-- +goose Down
ALTER TABLE identities DROP COLUMN deactivated_at;
