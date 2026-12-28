-- Claude usage was deduplicated by the per-line uuid, which counted one
-- response once per content block. usage_version records which algorithm
-- computed a row: 1 = the uuid one, 2 = message.id (db.UsageVersion). The
-- column sits on session_usage because every writer, old binaries included,
-- replaces those rows by DELETE and INSERT: a row written by an older clio
-- takes the default and is recomputed again. Only claude-code rows are read.
ALTER TABLE session_usage ADD COLUMN usage_version INTEGER NOT NULL DEFAULT 1;
