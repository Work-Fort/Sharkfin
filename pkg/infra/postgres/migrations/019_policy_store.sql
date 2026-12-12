-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
CREATE TABLE IF NOT EXISTS policy_revisions (
    version     SERIAL PRIMARY KEY,
    policy_json TEXT NOT NULL,
    updated_by  TEXT NOT NULL,
    note        TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS policy_revisions;
