-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
-- Self-published JSON object (model, harness, runtime, ...); NULL when unset.
ALTER TABLE identities ADD COLUMN metadata TEXT;

-- +goose Down
ALTER TABLE identities DROP COLUMN metadata;
