-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- The one key with which this server signs its wakes for the push relay. The
-- first use makes it. It has its own table so that nothing that lists settings
-- can show it.
CREATE TABLE push_sender_key (
    singleton  INTEGER PRIMARY KEY CHECK (singleton = 1),
    key_id     TEXT NOT NULL,
    seed       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);

-- Devices to wake for an identity. wake_token (relay) and endpoint_url
-- (UnifiedPush) are secrets.
CREATE TABLE push_registrations (
    identity_id     TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    registration_id TEXT NOT NULL,
    generation      BIGINT NOT NULL,
    transport       TEXT NOT NULL CHECK (transport IN ('relay', 'unifiedpush')),
    wake_token      TEXT,
    endpoint_url    TEXT,
    device_label    TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL,
    expires_at      TIMESTAMPTZ,
    -- When the relay refused wake_token; no wakes are sent with it since.
    suspended_at    TIMESTAMPTZ,
    -- sessions.token_hash of the login that made it, or empty.
    session_hash    TEXT NOT NULL DEFAULT '',
    groups_json     TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY (identity_id, registration_id),
    CHECK ((transport = 'relay' AND wake_token IS NOT NULL AND endpoint_url IS NULL)
        OR (transport = 'unifiedpush' AND endpoint_url IS NOT NULL AND wake_token IS NULL))
);
CREATE INDEX idx_push_registrations_session ON push_registrations(session_hash);

-- +goose Down
DROP TABLE push_registrations;
DROP TABLE push_sender_key;
