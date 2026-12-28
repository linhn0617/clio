-- Sessions removed with `clio forget`. Ingest skips them, and subagents of them. Only
-- ids and the time: a title or path here would keep part of what was to be removed.
-- root_uuid is set on a subagent recorded along with the session that was asked for.
CREATE TABLE forgotten_sessions (
    session_uuid TEXT PRIMARY KEY,
    forgotten_at INTEGER NOT NULL,
    root_uuid    TEXT NOT NULL DEFAULT ''
);

-- 1: the transcript names project_path. 0: it is a guess from the folder name, or
-- nothing is left to tell. NULL: indexed by an earlier version; the next index pass
-- fills it in, and the parent of a Codex subagent with it.
ALTER TABLE sessions ADD COLUMN project_recorded INTEGER;
