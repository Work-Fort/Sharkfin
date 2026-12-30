-- SPDX-License-Identifier: Apache-2.0
-- Which agents a person's post in a channel wakes while they are offline, and
-- which posts did, so that the agent gets them when it connects.

-- +goose Up
-- generation is never used twice: opting out and in again makes a new one.
CREATE TABLE channel_wake_opt_ins (
    generation  BIGSERIAL PRIMARY KEY,
    channel_id  BIGINT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL,
    UNIQUE (channel_id, identity_id)
);
CREATE INDEX idx_channel_wake_opt_ins_identity ON channel_wake_opt_ins(identity_id);

-- Opting out removes what the opt-in recorded.
CREATE TABLE channel_wake_deliveries (
    message_id        BIGINT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    identity_id       TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    opt_in_generation BIGINT NOT NULL REFERENCES channel_wake_opt_ins(generation) ON DELETE CASCADE,
    created_at        TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (identity_id, message_id)
);
CREATE INDEX idx_channel_wake_deliveries_message ON channel_wake_deliveries(message_id);
CREATE INDEX idx_channel_wake_deliveries_generation ON channel_wake_deliveries(opt_in_generation);
CREATE INDEX idx_channel_wake_deliveries_created ON channel_wake_deliveries(created_at);

-- +goose Down
DROP TABLE channel_wake_deliveries;
DROP TABLE channel_wake_opt_ins;
