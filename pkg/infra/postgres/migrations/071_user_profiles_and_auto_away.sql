-- SPDX-License-Identifier: Apache-2.0
-- Avatars, custom status, appearing offline and going away automatically
-- (workfort/sharkfin/v1/profile_status.proto).

-- +goose Up
-- Nobody has a row until they change something.
CREATE TABLE user_profiles (
    identity_id            TEXT PRIMARY KEY REFERENCES identities(id) ON DELETE CASCADE,
    -- Names one version of the avatar; never a URL. '' without one.
    avatar_ref             TEXT NOT NULL DEFAULT '',
    avatar_content_type    TEXT NOT NULL DEFAULT '',
    avatar_bytes           BIGINT NOT NULL DEFAULT 0,
    status_text            TEXT NOT NULL DEFAULT '',
    status_emoji           TEXT NOT NULL DEFAULT '',
    status_custom_emoji_id TEXT NOT NULL DEFAULT '',
    status_expires_at      TIMESTAMPTZ,
    appear_offline         BOOLEAN NOT NULL DEFAULT FALSE,
    -- NULL: the policy's default. 0: never.
    auto_away_timeout_seconds BIGINT CHECK (auto_away_timeout_seconds >= 0),
    CHECK (status_emoji = '' OR status_custom_emoji_id = '')
);
CREATE UNIQUE INDEX idx_user_profiles_avatar_ref ON user_profiles(avatar_ref) WHERE avatar_ref <> '';
CREATE INDEX idx_user_profiles_status_expiry ON user_profiles(status_expires_at) WHERE status_expires_at IS NOT NULL;

-- At most one row, and none until an admin changes the policy.
CREATE TABLE auto_away_policy (
    id                      INTEGER PRIMARY KEY CHECK (id = 1),
    default_timeout_seconds BIGINT NOT NULL DEFAULT 300 CHECK (default_timeout_seconds >= 0),
    locked                  BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at              TIMESTAMPTZ NOT NULL,
    -- An identity ID; not a reference, so that it outlives the identity.
    updated_by              TEXT NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE auto_away_policy;
DROP TABLE user_profiles;
