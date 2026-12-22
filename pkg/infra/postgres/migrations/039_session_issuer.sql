-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- The OIDC issuer that signed the session in, so logout goes to the right
-- identity provider. Empty for other sign-ins and for sessions made before
-- this column existed.
ALTER TABLE sessions ADD COLUMN issuer TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sessions DROP COLUMN issuer;
