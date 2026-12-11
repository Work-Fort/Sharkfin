-- SPDX-License-Identifier: Apache-2.0
-- Remove unused secret column from identity_webhooks.

-- +goose Up
ALTER TABLE identity_webhooks DROP COLUMN secret;

-- +goose Down
ALTER TABLE identity_webhooks ADD COLUMN secret TEXT NOT NULL DEFAULT '';
