-- SPDX-License-Identifier: Apache-2.0
-- Add the agent_control RBAC permissions (hold and release agents through Flow).
-- The daemon only honors them for people, whatever role an agent or service has,
-- so sessions remember whether a person signed in.

-- +goose Up
INSERT INTO permissions (name) VALUES ('agent_control:hold') ON CONFLICT DO NOTHING;
INSERT INTO permissions (name) VALUES ('agent_control:release') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('admin', 'agent_control:hold') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('admin', 'agent_control:release') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('super_admin', 'agent_control:hold') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission) VALUES ('super_admin', 'agent_control:release') ON CONFLICT DO NOTHING;

-- Whether a person made the session. Sessions from before this column don't
-- count: they may come from an API key or a token that didn't say.
ALTER TABLE sessions ADD COLUMN person BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE sessions DROP COLUMN person;
DELETE FROM role_permissions WHERE permission IN ('agent_control:hold', 'agent_control:release');
DELETE FROM permissions WHERE name IN ('agent_control:hold', 'agent_control:release');
