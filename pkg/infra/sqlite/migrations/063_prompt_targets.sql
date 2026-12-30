-- SPDX-License-Identifier: Apache-2.0
-- Whom each question and checklist card is for, by identity: a rename keeps the
-- card with the person, and whoever takes the old name later doesn't get it.

-- +goose Up
CREATE TABLE prompt_targets (
    message_id  INTEGER  NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    -- The name as it was sent. It is only a record: identity_id decides.
    username    TEXT    NOT NULL,
    -- NULL: nobody has the name, so the card is nobody's.
    identity_id TEXT    REFERENCES identities(id) ON DELETE SET NULL,
    -- The one row of a card that names nobody, which any person may answer.
    untargeted  BOOLEAN NOT NULL DEFAULT FALSE,
    -- Number of checklist items; 0 for a question.
    items       INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (message_id, position)
);
CREATE INDEX idx_prompt_targets_identity ON prompt_targets(identity_id, message_id);
CREATE INDEX idx_prompt_targets_untargeted ON prompt_targets(message_id) WHERE untargeted;

-- Cards from before this table, by the names that people have now, but not for
-- someone who came after the card: they may have taken another's name.
INSERT INTO prompt_targets (message_id, position, username, identity_id, items)
SELECT m.id, f.key, f.value, i.id,
       CASE WHEN json_extract(m.metadata, '$.a2ui_prompt.kind') = 'checklist' THEN COALESCE(json_array_length(m.metadata, '$.a2ui_prompt.options'), 0) ELSE 0 END
FROM (SELECT id, created_at, CASE WHEN json_valid(metadata) THEN metadata ELSE '{}' END AS metadata
      FROM messages WHERE metadata LIKE '%"a2ui_prompt"%') m
JOIN json_each(m.metadata, '$.a2ui_prompt.for') f
LEFT JOIN identities i ON i.username = f.value AND i.created_at <= m.created_at
WHERE json_extract(m.metadata, '$.a2ui_prompt.kind') IN ('question', 'checklist');

INSERT INTO prompt_targets (message_id, position, username, untargeted, items)
SELECT m.id, 0, '', TRUE,
       CASE WHEN json_extract(m.metadata, '$.a2ui_prompt.kind') = 'checklist' THEN COALESCE(json_array_length(m.metadata, '$.a2ui_prompt.options'), 0) ELSE 0 END
FROM (SELECT id, CASE WHEN json_valid(metadata) THEN metadata ELSE '{}' END AS metadata
      FROM messages WHERE metadata LIKE '%"a2ui_prompt"%') m
WHERE json_extract(m.metadata, '$.a2ui_prompt.kind') IN ('question', 'checklist')
  AND COALESCE(json_array_length(m.metadata, '$.a2ui_prompt.for'), 0) = 0;

-- +goose Down
DROP TABLE prompt_targets;
