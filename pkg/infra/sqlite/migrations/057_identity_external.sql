-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- Accounts of additional OIDC issuers. Their usernames need no prefix, so this
-- says who they are. Every sign-in sets it; until then the default principal
-- prefix tells the existing ones.
ALTER TABLE identities ADD COLUMN external INTEGER NOT NULL DEFAULT 0;
UPDATE identities SET external = 1 WHERE auth_id LIKE 'tester:%';

-- +goose Down
ALTER TABLE identities DROP COLUMN external;
