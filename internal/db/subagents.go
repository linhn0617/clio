package db

import "path/filepath"

// SubagentParents returns the names of the session folders that hold a transcript as a
// subagent's: Claude Code writes <session>/subagents/agent-<id>.jsonl, also with
// folders between the two. Nil for a transcript that is in none.
func SubagentParents(path string) (ids []string) {
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Base(dir) == "subagents" {
			ids = append(ids, filepath.Base(filepath.Dir(dir)))
		}
	}
	return ids
}

// SubagentOfSQL is a condition on sessions, under the given alias, for the subagents
// of a session: those that name it as their parent, or whose transcript lies in its
// folder. Its two args come from SubagentOfArgs.
func SubagentOfSQL(alias string) string {
	return `(` + alias + `.parent_session = ? OR ` + alias + `.source_file LIKE ? ESCAPE '\')`
}

// SubagentOfArgs returns the args of SubagentOfSQL for a session.
func SubagentOfArgs(uuid string) []any {
	return []any{uuid, "%/" + EscapeLike(uuid) + "/subagents/%"}
}
