-- SPDX-License-Identifier: Apache-2.0
-- Setup grants for newly created teams (workfort.common.v1.delegation_opt_in):
-- the opt-in rules, the grants they issued, and the answers to replay.

-- +goose Up
-- One row. Every change locks it, so changes exclude each other.
CREATE TABLE setup_grant_state (
    id       INTEGER PRIMARY KEY CHECK (id = 1),
    revision BIGINT NOT NULL
);
INSERT INTO setup_grant_state (id, revision) VALUES (1, 0);

CREATE TABLE setup_grant_rules (
    service_principal TEXT COLLATE "C" NOT NULL,
    operation         TEXT COLLATE "C" NOT NULL,
    state             TEXT NOT NULL CHECK (state IN ('enabled', 'disabled', 'suspended')),
    -- The point in Hive's team history after which teams count as new.
    directory_epoch   TEXT NOT NULL,
    opt_in_after_seq  BIGINT NOT NULL,
    cutoff_digest     TEXT NOT NULL,
    suspension_reason TEXT NOT NULL DEFAULT '',
    revision          BIGINT NOT NULL,
    -- Who it was then; not a reference, so that it outlives the identity.
    updated_by_id     TEXT NOT NULL DEFAULT '',
    updated_by_name   TEXT NOT NULL DEFAULT '',
    updated_by_kind   TEXT NOT NULL DEFAULT '',
    updated_at        TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (service_principal, operation)
);

-- A revoked grant keeps its row, so that nothing issues it again.
CREATE TABLE setup_grants (
    service_principal TEXT COLLATE "C" NOT NULL,
    operation         TEXT COLLATE "C" NOT NULL,
    team_id           TEXT COLLATE "C" NOT NULL,
    state             TEXT NOT NULL CHECK (state IN ('active', 'revoked')),
    rule_revision     BIGINT NOT NULL,
    issued_at         TIMESTAMPTZ NOT NULL,
    revoked_at        TIMESTAMPTZ,
    revoked_by_id     TEXT NOT NULL DEFAULT '',
    revoked_by_name   TEXT NOT NULL DEFAULT '',
    revoked_by_kind   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (service_principal, operation, team_id)
);

CREATE TABLE setup_grant_changes (
    admin_id        TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    request_hash    TEXT NOT NULL,
    response_json   TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (admin_id, idempotency_key)
);

-- +goose Down
DROP TABLE setup_grant_changes;
DROP TABLE setup_grants;
DROP TABLE setup_grant_rules;
DROP TABLE setup_grant_state;
