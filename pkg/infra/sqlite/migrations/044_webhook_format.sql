-- SPDX-License-Identifier: Apache-2.0
-- The body format each webhook gets: 'legacy' (flat JSON) or 'proto' (Standard
-- Webhooks with workfort.sharkfin.v1 data). Existing webhooks stay on legacy.

-- +goose Up
ALTER TABLE identity_webhooks ADD COLUMN format TEXT NOT NULL DEFAULT 'legacy' CHECK (format IN ('legacy', 'proto'));

-- +goose Down
ALTER TABLE identity_webhooks DROP COLUMN format;
