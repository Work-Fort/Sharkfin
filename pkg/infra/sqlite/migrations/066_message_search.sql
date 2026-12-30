-- SPDX-License-Identifier: Apache-2.0
-- The index of message search. It only preselects, and is derived from messages:
-- backups leave it out, and it is made again on restore.

-- +goose Up
-- The words of each body by message ID, as domain.SearchTokens cuts them. The
-- ascii tokenizer keeps such words whole, whatever their script.
CREATE VIRTUAL TABLE message_search USING fts5(words, content='', contentless_delete=1, detail=none, tokenize='ascii');

-- Messages whose words aren't in the index yet. A search reads them all, so that
-- it is complete at any time. Triggers fill it, also for an older server.
CREATE TABLE message_search_pending (
    message_id INTEGER PRIMARY KEY
);
INSERT INTO message_search_pending (message_id) SELECT id FROM messages;

-- +goose StatementBegin
CREATE TRIGGER messages_search_insert AFTER INSERT ON messages
BEGIN
    INSERT OR IGNORE INTO message_search_pending (message_id) VALUES (NEW.id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER messages_search_update AFTER UPDATE OF body ON messages
BEGIN
    INSERT OR IGNORE INTO message_search_pending (message_id) VALUES (NEW.id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER messages_search_delete AFTER DELETE ON messages
BEGIN
    DELETE FROM message_search_pending WHERE message_id = OLD.id;
    DELETE FROM message_search WHERE rowid = OLD.id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER messages_search_delete;
DROP TRIGGER messages_search_update;
DROP TRIGGER messages_search_insert;
DROP TABLE message_search_pending;
DROP TABLE message_search;
