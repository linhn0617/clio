-- Words of one or two characters, which most Chinese words are, are too short for the
-- trigram index to look up as such. But each place one occurs starts a trigram, unless it
-- is at the very end of the message. message_terms lists the index's trigrams with the
-- message each is in, and takes no space of its own; message_tails holds the ends.
CREATE VIRTUAL TABLE message_terms USING fts5vocab('messages_fts', 'instance');

CREATE TABLE message_tails (
    id   INTEGER PRIMARY KEY, -- messages.id
    tail TEXT NOT NULL        -- the message's last two characters
);
CREATE TRIGGER message_tails_ai AFTER INSERT ON messages BEGIN
    INSERT OR REPLACE INTO message_tails(id, tail) VALUES (new.id, substr(new.content, -2));
END;
CREATE TRIGGER message_tails_ad AFTER DELETE ON messages BEGIN
    DELETE FROM message_tails WHERE id = old.id;
END;
CREATE TRIGGER message_tails_au AFTER UPDATE OF content ON messages BEGIN
    INSERT OR REPLACE INTO message_tails(id, tail) VALUES (new.id, substr(new.content, -2));
END;

-- Reading every message takes the better part of a minute on a large index, too long to
-- hold up opening it. DB.FillTails does it in small steps, newest first, and lowers
-- missing_through to 0; until then search reads every message, as it did before.
CREATE TABLE message_tails_state (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    missing_through INTEGER NOT NULL
);
INSERT INTO message_tails_state(id, missing_through) SELECT 1, COALESCE(MAX(id), 0) FROM messages;
