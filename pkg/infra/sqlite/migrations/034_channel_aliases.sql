-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
-- Former (or admin-seeded) channel names that still resolve to a live channel,
-- so historical #old-name, #old-name#seq and /c/<old-name>/<seq> links keep
-- working after a rename. Aliases are stored lowercase.
CREATE TABLE IF NOT EXISTS channel_aliases (
    alias      TEXT    PRIMARY KEY,
    channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_channel_aliases_channel_id ON channel_aliases(channel_id);

-- +goose Down
DROP INDEX IF EXISTS idx_channel_aliases_channel_id;
DROP TABLE IF EXISTS channel_aliases;
