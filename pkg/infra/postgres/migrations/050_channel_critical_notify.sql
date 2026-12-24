-- SPDX-License-Identifier: Apache-2.0
-- Whether a member marked a channel or DM critical. Off for everyone: clients
-- that don't know the critical urgency may drop such notifications.

-- +goose Up
ALTER TABLE channel_members ADD COLUMN notify_critical BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE channel_members DROP COLUMN notify_critical;
