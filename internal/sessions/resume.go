package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/linhn0617/clio/internal/model"
	"github.com/linhn0617/clio/internal/termsafe"
)

// resumableID is the only id shape put in a command meant for pasting. Session
// ids come from transcript filenames, which anything on disk can choose.
var resumableID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// resumeArgs is how each source's own CLI reopens a session. A source that is
// absent has no such command.
var resumeArgs = map[string]string{
	model.SourceClaudeCode: "claude --resume ",
	model.SourceCodex:      "codex resume ",
}

// ResumeCommand returns a shell command that reopens the session in the tool it
// came from, or "" when that is not possible: the source has no resume command,
// or the transcript is gone (clio keeps the text, but the tool reads the file). A
// subagent cannot be reopened by itself, so its parent's command is returned; a parent
// that is not indexed is an error.
//
// The id is always the full one: `claude --resume` does not take a prefix. The
// command starts in the session's project folder when that is known and still exists; without
// the cd it still works, in whatever folder it is run from.
func ResumeCommand(ctx context.Context, q Querier, uuid string) (string, error) {
	s, err := GetSession(ctx, q, uuid)
	if err != nil {
		return "", err
	}
	for depth := 0; s.ParentSession != "" && depth < 10; depth++ { // bounded: ids in files can form a loop
		s, err = GetSession(ctx, q, s.ParentSession)
		if err != nil {
			return "", fmt.Errorf("parent session: %w", err)
		}
	}
	args, ok := resumeArgs[s.Source]
	if !ok || !resumableID.MatchString(s.UUID) {
		return "", nil
	}
	var file string
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(source_file,'') FROM sessions WHERE uuid = ?`, s.UUID).Scan(&file); err != nil {
		return "", err
	}
	if fi, err := os.Stat(file); err != nil || !fi.Mode().IsRegular() {
		return "", nil
	}
	if s.Source == model.SourceCodex && !codexUserSession(file) {
		return "", nil
	}
	cmd := args + s.UUID
	// A path that Strip would alter cannot be shown as it is, so it is left out.
	if p := s.ProjectPath; p != "" && termsafe.Strip(p) == p && !strings.ContainsAny(p, "\r\n") &&
		(s.Source != model.SourceClaudeCode || recordedCWD(file) == p) {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			cmd = "cd '" + strings.ReplaceAll(p, "'", `'\''`) + "' && " + cmd
		}
	}
	return cmd, nil
}

// transcriptHeadBytes bounds how much of a transcript is read for one command.
const transcriptHeadBytes = 4 << 20

// eachHeadLine calls f with the transcript's first lines until f returns false.
func eachHeadLine(file string, f func(line []byte) bool) {
	fh, err := os.Open(file)
	if err != nil {
		return
	}
	defer fh.Close()
	r := bufio.NewReader(io.LimitReader(fh, transcriptHeadBytes))
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && !f(line) || err != nil {
			return
		}
	}
}

// recordedCWD is the first folder a Claude Code transcript names, or "". Ingest
// stores that one as the project path, and when there is none, a guess from the
// directory name that can be another project's folder.
func recordedCWD(file string) (cwd string) {
	eachHeadLine(file, func(line []byte) bool {
		var ev struct {
			CWD string `json:"cwd"`
		}
		if json.Unmarshal(line, &ev) == nil {
			cwd = ev.CWD
		}
		return cwd == ""
	})
	return cwd
}

// codexUserSession reports whether a Codex rollout is a conversation the user had,
// not one of a subagent. The first line says; one that cannot be read does not count.
func codexUserSession(file string) (ok bool) {
	eachHeadLine(file, func(line []byte) bool {
		var ev struct {
			Payload struct {
				Parent string          `json:"parent_thread_id"`
				Source json.RawMessage `json:"source"` // a string, or {"subagent": …}
			} `json:"payload"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return false
		}
		var src struct {
			Subagent json.RawMessage `json:"subagent"`
		}
		_ = json.Unmarshal(ev.Payload.Source, &src) // fails on the string form: no subagent
		ok = ev.Payload.Parent == "" && src.Subagent == nil
		return false
	})
	return ok
}
