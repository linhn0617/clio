package sessions

import (
	"context"
	"regexp"
	"strings"
)

// slashCommand matches a title that is one command name and nothing else; a
// name holds no second "/", so a path the user typed never matches.
var slashCommand = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9_.:-]*$`)

// nonPromptPrefixes open user-role rows that Claude Code wrote, not the user.
var nonPromptPrefixes = []string{"<command-", "<local-command-", "<bash-", "<task-notification", "[Request interrupted"}

// titleScanRows bounds the search for a first prompt: the hook pays for it.
const titleScanRows = 50

// displayTitle swaps a slash-command title for the start of the session's first
// prompt. Done at display time so already-indexed sessions benefit. ok is false
// when the title is a command and no prompt exists; title is returned as is.
func displayTitle(ctx context.Context, q Querier, uuid, title string) (shown string, ok bool, err error) {
	if !slashCommand.MatchString(strings.TrimSpace(title)) {
		return title, true, nil
	}
	// +role keeps the planner on (session_uuid, seq), which stops at the first
	// prompt instead of sorting the session. isMeta marks injected text such as
	// a skill's expansion; instr also tolerates a purged raw_json.
	rows, err := q.QueryContext(ctx, `SELECT substr(content, 1, 400) FROM messages
		WHERE session_uuid = ? AND +role = 'user' AND instr(COALESCE(raw_json,''), '"isMeta":true') = 0
		ORDER BY seq LIMIT ?`, uuid, titleScanRows)
	if err != nil {
		return title, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			return title, false, err
		}
		if isPrompt(content) {
			return strings.TrimSpace(content), true, nil
		}
	}
	return title, false, rows.Err()
}

func isPrompt(content string) bool {
	s := strings.TrimSpace(content)
	if s == "" || slashCommand.MatchString(s) {
		return false
	}
	for _, p := range nonPromptPrefixes {
		if strings.HasPrefix(s, p) {
			return false
		}
	}
	return true
}
