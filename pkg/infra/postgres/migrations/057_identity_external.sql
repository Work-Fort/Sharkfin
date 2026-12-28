-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- Accounts of additional OIDC issuers. Their usernames need no prefix, so this
-- says who they are. Every sign-in sets it. The daemon marks the existing ones
-- when it starts, since only its configuration knows their principal prefixes.
ALTER TABLE identities ADD COLUMN external BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE identities DROP COLUMN external;
