-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
-- Latest team directory received from Hive (at most one row).
CREATE TABLE hive_team_snapshot (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    etag       TEXT NOT NULL,
    teams_json TEXT NOT NULL,
    checked_at TIMESTAMPTZ NOT NULL
);
-- Changes on every claim, release and reassignment, so failover can detect a
-- concurrent claim.
ALTER TABLE mention_groups ADD COLUMN claim_seq BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE mention_groups DROP COLUMN claim_seq;
DROP TABLE hive_team_snapshot;
