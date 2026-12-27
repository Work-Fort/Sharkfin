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
ALTER TABLE channels ADD COLUMN revision BIGINT NOT NULL DEFAULT 1;
ALTER TABLE channels ADD COLUMN ever_used BOOLEAN NOT NULL DEFAULT FALSE;
-- Set by a conditional archive: anything new in the channel is refused.
ALTER TABLE channels ADD COLUMN use_fenced BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE channels SET ever_used = TRUE;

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
    create_revision BIGINT NOT NULL,
    response_json   TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (caller_id, actor_issuer, actor_subject, team_id, operation, idempotency_key)
);

-- The saved directory has no projects yet, so Hive must send it again.
UPDATE hive_team_snapshot SET etag = '';

-- +goose StatementBegin
CREATE FUNCTION channels_bump_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (OLD.name, OLD.display_name, OLD.parent_id, OLD.public, OLD.team_id, OLD.default_level, OLD.archived_at, OLD.project_id, OLD.audience_mode, OLD.audience_team_id)
        IS DISTINCT FROM (NEW.name, NEW.display_name, NEW.parent_id, NEW.public, NEW.team_id, NEW.default_level, NEW.archived_at, NEW.project_id, NEW.audience_mode, NEW.audience_team_id) THEN
        NEW.revision := OLD.revision + 1;
    END IF;
    IF NEW.archived_at IS NULL THEN
        NEW.use_fenced := FALSE;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER channels_revision BEFORE UPDATE ON channels FOR EACH ROW EXECUTE FUNCTION channels_bump_revision();

-- +goose StatementBegin
CREATE FUNCTION channel_alias_bump_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        UPDATE channels SET revision = revision + 1 WHERE id = OLD.channel_id;
    ELSE
        UPDATE channels SET revision = revision + 1 WHERE id = NEW.channel_id;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER channel_aliases_revision AFTER INSERT OR DELETE ON channel_aliases FOR EACH ROW EXECUTE FUNCTION channel_alias_bump_revision();

-- The update waits for a conditional archive in progress, and the check after
-- it sees what that committed.
-- +goose StatementBegin
CREATE FUNCTION channel_mark_used(channel BIGINT) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    UPDATE channels SET ever_used = TRUE WHERE id = channel AND NOT ever_used;
    IF EXISTS (SELECT 1 FROM channels WHERE id = channel AND use_fenced) THEN
        RAISE EXCEPTION 'channel is fenced';
    END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION channel_content_used() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM channel_mark_used(NEW.channel_id);
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION channel_parent_used() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM channel_mark_used(NEW.parent_id);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER messages_channel_used AFTER INSERT ON messages FOR EACH ROW EXECUTE FUNCTION channel_content_used();
CREATE TRIGGER attachments_channel_used AFTER INSERT ON attachments FOR EACH ROW EXECUTE FUNCTION channel_content_used();
CREATE TRIGGER channel_members_channel_used AFTER INSERT ON channel_members FOR EACH ROW EXECUTE FUNCTION channel_content_used();
CREATE TRIGGER channels_parent_used_insert AFTER INSERT ON channels FOR EACH ROW WHEN (NEW.parent_id IS NOT NULL) EXECUTE FUNCTION channel_parent_used();
CREATE TRIGGER channels_parent_used_update AFTER UPDATE OF parent_id ON channels FOR EACH ROW WHEN (NEW.parent_id IS NOT NULL) EXECUTE FUNCTION channel_parent_used();

-- +goose Down
DROP TRIGGER channels_parent_used_update ON channels;
DROP TRIGGER channels_parent_used_insert ON channels;
DROP TRIGGER channel_members_channel_used ON channel_members;
DROP TRIGGER attachments_channel_used ON attachments;
DROP TRIGGER messages_channel_used ON messages;
DROP TRIGGER channel_aliases_revision ON channel_aliases;
DROP TRIGGER channels_revision ON channels;
DROP FUNCTION channel_parent_used();
DROP FUNCTION channel_content_used();
DROP FUNCTION channel_mark_used(BIGINT);
DROP FUNCTION channel_alias_bump_revision();
DROP FUNCTION channels_bump_revision();
DROP TABLE channel_provisionings;
ALTER TABLE channels DROP COLUMN use_fenced;
ALTER TABLE channels DROP COLUMN ever_used;
ALTER TABLE channels DROP COLUMN revision;
ALTER TABLE channels DROP COLUMN created_by;
ALTER TABLE channels DROP COLUMN audience_team_id;
ALTER TABLE channels DROP COLUMN audience_mode;
ALTER TABLE channels DROP COLUMN project_id;
