-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
-- Stars are per identity and independent of membership, so starring a public
-- channel never joins it or changes its notify level.
CREATE TABLE channel_stars (
    identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    channel_id BIGINT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (identity_id, channel_id)
);
CREATE INDEX idx_channel_stars_identity_id ON channel_stars(identity_id);

-- +goose Down
DROP TABLE channel_stars;
