-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- The exact "iss" and "sub" of the verified OIDC token that made the session,
-- so that Sharkfin can act for the person in another service. Both are empty
-- for other sign-ins and for sessions made before these columns existed. They
-- are never filled in later: the issuer column is a configured value and
-- identities.auth_id may carry a prefix, so neither proves the original pair.
ALTER TABLE sessions ADD COLUMN oidc_issuer TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN oidc_subject TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sessions DROP COLUMN oidc_subject;
ALTER TABLE sessions DROP COLUMN oidc_issuer;
