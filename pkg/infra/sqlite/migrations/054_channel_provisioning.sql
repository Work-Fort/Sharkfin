-- SPDX-License-Identifier: Apache-2.0
-- Channels that a service provisions for a person: their audience and project,
-- a revision, a lasting mark of the first use, and the answers to replay.
--
-- Triggers keep the revision and the mark, so that no write path can miss them.

-- +goose Up
ALTER TABLE channels ADD COLUMN project_id TEXT;
-- Who may use the channel: 'members', 'team' or 'fort'; NULL leaves it to public.
ALTER TABLE channels ADD COLUMN audience_mode TEXT;
-- The Hive team of a 'team' audience. team_id only groups the channel.
ALTER TABLE channels ADD COLUMN audience_team_id TEXT;
-- Identity ID of the person a channel was provisioned for.
ALTER TABLE channels ADD COLUMN created_by TEXT;
ALTER TABLE channels ADD COLUMN revision INTEGER NOT NULL DEFAULT 1;
ALTER TABLE channels ADD COLUMN ever_used BOOLEAN NOT NULL DEFAULT 0;
-- Set by a conditional archive: anything new in the channel is refused.
ALTER TABLE channels ADD COLUMN use_fenced BOOLEAN NOT NULL DEFAULT 0;
UPDATE channels SET ever_used = 1;

CREATE TABLE channel_provisionings (
    caller_id       TEXT NOT NULL,
    actor_issuer    TEXT NOT NULL,
    actor_subject   TEXT NOT NULL,
    team_id         TEXT NOT NULL,
    operation       TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    request_hash    TEXT NOT NULL,
    status          INTEGER NOT NULL,
    resource_uuid   TEXT NOT NULL,
    create_revision INTEGER NOT NULL,
    response_json   TEXT NOT NULL,
    created_at      TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (caller_id, actor_issuer, actor_subject, team_id, operation, idempotency_key)
);

-- The saved directory has no projects yet, so Hive must send it again.
UPDATE hive_team_snapshot SET etag = '';

-- +goose StatementBegin
CREATE TRIGGER channels_revision AFTER UPDATE OF
    name, display_name, parent_id, public, team_id, default_level, archived_at, project_id, audience_mode, audience_team_id ON channels
WHEN (OLD.name, OLD.display_name, OLD.parent_id, OLD.public, OLD.team_id, OLD.default_level, OLD.archived_at, OLD.project_id, OLD.audience_mode, OLD.audience_team_id)
    IS NOT (NEW.name, NEW.display_name, NEW.parent_id, NEW.public, NEW.team_id, NEW.default_level, NEW.archived_at, NEW.project_id, NEW.audience_mode, NEW.audience_team_id)
BEGIN
    UPDATE channels SET revision = revision + 1 WHERE id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER channel_aliases_revision_insert AFTER INSERT ON channel_aliases
BEGIN
    UPDATE channels SET revision = revision + 1 WHERE id = NEW.channel_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER channel_aliases_revision_delete AFTER DELETE ON channel_aliases
BEGIN
    UPDATE channels SET revision = revision + 1 WHERE id = OLD.channel_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER channels_unfence AFTER UPDATE OF archived_at ON channels
WHEN NEW.archived_at IS NULL AND NEW.use_fenced
BEGIN
    UPDATE channels SET use_fenced = 0 WHERE id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER messages_channel_used AFTER INSERT ON messages
BEGIN
    SELECT RAISE(ABORT, 'channel is fenced') FROM channels WHERE id = NEW.channel_id AND use_fenced;
    UPDATE channels SET ever_used = 1 WHERE id = NEW.channel_id AND NOT ever_used;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER attachments_channel_used AFTER INSERT ON attachments
BEGIN
    SELECT RAISE(ABORT, 'channel is fenced') FROM channels WHERE id = NEW.channel_id AND use_fenced;
    UPDATE channels SET ever_used = 1 WHERE id = NEW.channel_id AND NOT ever_used;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER channel_members_channel_used AFTER INSERT ON channel_members
BEGIN
    SELECT RAISE(ABORT, 'channel is fenced') FROM channels WHERE id = NEW.channel_id AND use_fenced;
    UPDATE channels SET ever_used = 1 WHERE id = NEW.channel_id AND NOT ever_used;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER channels_parent_used_insert AFTER INSERT ON channels WHEN NEW.parent_id IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'channel is fenced') FROM channels WHERE id = NEW.parent_id AND use_fenced;
    UPDATE channels SET ever_used = 1 WHERE id = NEW.parent_id AND NOT ever_used;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER channels_parent_used_update AFTER UPDATE OF parent_id ON channels WHEN NEW.parent_id IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'channel is fenced') FROM channels WHERE id = NEW.parent_id AND use_fenced;
    UPDATE channels SET ever_used = 1 WHERE id = NEW.parent_id AND NOT ever_used;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER channels_parent_used_update;
DROP TRIGGER channels_parent_used_insert;
DROP TRIGGER channel_members_channel_used;
DROP TRIGGER attachments_channel_used;
DROP TRIGGER messages_channel_used;
DROP TRIGGER channels_unfence;
DROP TRIGGER channel_aliases_revision_delete;
DROP TRIGGER channel_aliases_revision_insert;
DROP TRIGGER channels_revision;
DROP TABLE channel_provisionings;
ALTER TABLE channels DROP COLUMN use_fenced;
ALTER TABLE channels DROP COLUMN ever_used;
ALTER TABLE channels DROP COLUMN revision;
ALTER TABLE channels DROP COLUMN created_by;
ALTER TABLE channels DROP COLUMN audience_team_id;
ALTER TABLE channels DROP COLUMN audience_mode;
ALTER TABLE channels DROP COLUMN project_id;
