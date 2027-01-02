-- SPDX-License-Identifier: Apache-2.0
-- What users choose for themselves, the same on all their devices
-- (workfort/sharkfin/v1/user_preferences.proto).

-- +goose Up
-- Nobody has a row until they change something.
CREATE TABLE user_preferences (
    identity_id            TEXT PRIMARY KEY REFERENCES identities(id) ON DELETE CASCADE,
    decisions_newest_first BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at             TIMESTAMPTZ NOT NULL
);

-- +goose Down
DROP TABLE user_preferences;
