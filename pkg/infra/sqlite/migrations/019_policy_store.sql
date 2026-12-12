-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
CREATE TABLE IF NOT EXISTS policy_revisions (
    version     INTEGER PRIMARY KEY AUTOINCREMENT,
    policy_json TEXT NOT NULL,
    updated_by  TEXT NOT NULL,
    note        TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

-- +goose Down
DROP TABLE IF EXISTS policy_revisions;
