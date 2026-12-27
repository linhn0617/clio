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
// when the title is a command and no prompt exists; shown is then the first
// command given arguments, followed by them (a bare /clear says nothing about
// the work after it), or else the title.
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
	shown, argued := title, false
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			return title, false, err
		}
		if !argued {
			if name, args, found := commandCall(content); found && name != "" && args != "" {
				shown, argued = name+" "+args, true
			}
		}
		if isPrompt(content) {
			return strings.TrimSpace(content), true, nil
		}
	}
	return shown, false, rows.Err()
}

// commandCall reads the row Claude Code writes for a typed slash command. The
// closing tag may be missing: the caller reads only the start of the row.
func commandCall(content string) (name, args string, ok bool) {
	s := strings.TrimSpace(content)
	if !strings.HasPrefix(s, "<command-") {
		return "", "", false
	}
	_, rest, ok := strings.Cut(s, "<command-name>")
	if !ok {
		return "", "", false
	}
	name, _, _ = strings.Cut(rest, "</command-name>")
	_, args, _ = strings.Cut(s, "<command-args>")
	args, _, _ = strings.Cut(args, "</command-args>")
	return strings.TrimSpace(name), strings.TrimSpace(args), true
}

// hasReply reports whether the session holds any assistant text. Read from the
// end, where a session that has some stops at once.
func hasReply(ctx context.Context, q Querier, uuid string) (bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT 1 FROM messages
		WHERE session_uuid = ? AND +role = 'assistant' AND TRIM(content) <> ''
		ORDER BY seq DESC LIMIT 1`, uuid)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	return rows.Next(), rows.Err()
}

// IsPrompt reports whether a user-role row reads as something the user typed:
// not blank, a bare slash command or a row Claude Code wrote.
func IsPrompt(content string) bool { return isPrompt(content) }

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
