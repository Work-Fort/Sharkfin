-- SPDX-License-Identifier: Apache-2.0
-- Reactions get an ID that only grows, so that watchers can resume after the
-- last one they saw.

-- +goose Up
ALTER TABLE message_reactions ADD COLUMN reaction_id BIGSERIAL;
CREATE UNIQUE INDEX idx_message_reactions_reaction_id ON message_reactions(reaction_id);

-- Which reactions wake an agent: opted_in, all or none.
ALTER TABLE identity_notification_preferences ADD COLUMN reaction_wakes TEXT NOT NULL DEFAULT 'opted_in';
CREATE TABLE channel_reaction_wakes (
    identity_id TEXT   NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    channel_id  BIGINT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    mode        TEXT   NOT NULL,
    PRIMARY KEY (identity_id, channel_id)
);

-- +goose Down
DROP TABLE channel_reaction_wakes;
ALTER TABLE identity_notification_preferences DROP COLUMN reaction_wakes;
DROP INDEX idx_message_reactions_reaction_id;
ALTER TABLE message_reactions DROP COLUMN reaction_id;
