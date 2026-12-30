-- Filtering by a file, tool or command needs only the sessions of the matching rows.
-- With session_uuid in the index they are read from it alone, not from the table one row
-- at a time. It answers everything the narrower index did.
DROP INDEX IF EXISTS idx_tool_targets_kind_value;
CREATE INDEX IF NOT EXISTS idx_tool_targets_kind_value_session ON tool_targets(kind, value, session_uuid);
