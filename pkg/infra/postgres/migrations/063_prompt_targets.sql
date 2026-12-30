-- SPDX-License-Identifier: Apache-2.0
-- Whom each question and checklist card is for, by identity: a rename keeps the
-- card with the person, and whoever takes the old name later doesn't get it.

-- +goose Up
CREATE TABLE prompt_targets (
    message_id  BIGINT  NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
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
-- someone who came after the card: they may have taken another's name. Metadata is
-- free text, and a cast fails on text that is not JSON: skip those.
-- +goose StatementBegin
DO $$
DECLARE
    m RECORD;
    p JSON;
    n INTEGER;
BEGIN
    FOR m IN SELECT id, metadata, created_at FROM messages WHERE metadata LIKE '%"a2ui_prompt"%' LOOP
        BEGIN
            p := m.metadata::json -> 'a2ui_prompt';
            CONTINUE WHEN p IS NULL OR json_typeof(p) <> 'object' OR COALESCE(p ->> 'kind', '') NOT IN ('question', 'checklist');
            n := CASE WHEN p ->> 'kind' = 'checklist' THEN COALESCE(json_array_length(p -> 'options'), 0) ELSE 0 END;
            IF json_typeof(p -> 'for') = 'array' AND json_array_length(p -> 'for') > 0 THEN
                INSERT INTO prompt_targets (message_id, position, username, identity_id, items)
                SELECT m.id, f.position - 1, f.username, i.id, n
                FROM json_array_elements_text(p -> 'for') WITH ORDINALITY AS f(username, position)
                LEFT JOIN identities i ON i.username = f.username AND i.created_at <= m.created_at;
            ELSE
                INSERT INTO prompt_targets (message_id, position, username, untargeted, items) VALUES (m.id, 0, '', TRUE, n);
            END IF;
        EXCEPTION WHEN data_exception THEN
            NULL;
        END;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE prompt_targets;
