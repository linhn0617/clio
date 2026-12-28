-- Sessions removed with `clio forget`. Ingest skips them, and subagents of them. Only
-- the id and the time: a title or path here would keep part of what was to be removed.
CREATE TABLE forgotten_sessions (
    session_uuid TEXT PRIMARY KEY,
    forgotten_at INTEGER NOT NULL
);
