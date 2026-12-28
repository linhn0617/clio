package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/model"
)

// ForgetTarget is a session `clio forget` would delete, with what the user should know
// before agreeing to it.
type ForgetTarget struct {
	Session
	SourceFile string
	Subagents  int // deleted along with it
	// Gone counts, of the session and its subagents, those without a transcript on
	// disk: clio has the only copy.
	Gone int
}

// ProjectForgetTargets returns the indexed sessions, of every source, whose project is
// path or lies beneath it, newest first. A subagent is listed by itself only when its
// parent is not among them.
//
// unsure are sessions that seem to belong there but must not be deleted on that
// ground: nothing recorded confirms the project, or they have no id.
func ProjectForgetTargets(ctx context.Context, q Querier, path string) (targets, unsure []ForgetTarget, err error) {
	in, args := pathUnderClause("project_path", path)
	ss, err := querySessions(ctx, q, `SELECT `+sessionCols+` FROM sessions WHERE 1=1`+in+`
		ORDER BY COALESCE(ended_at, started_at, 0) DESC, uuid`, args...)
	if err != nil {
		return nil, nil, err
	}
	var sure []ForgetTarget
	picked := map[string]bool{}
	for _, s := range ss {
		t, err := NewForgetTarget(ctx, q, s)
		if err != nil {
			return nil, nil, err
		}
		ok, err := projectRecorded(ctx, q, t)
		if err != nil {
			return nil, nil, err
		}
		if !ok || s.UUID == "" {
			unsure = append(unsure, t)
			continue
		}
		sure = append(sure, t)
		picked[s.UUID] = true
	}
	withParent := func(t ForgetTarget) bool {
		for _, id := range append(db.SubagentParents(t.SourceFile), t.ParentSession) {
			if id != t.UUID && picked[id] {
				return true
			}
		}
		return false
	}
	for _, t := range sure {
		if !withParent(t) {
			targets = append(targets, t)
		}
	}
	left := unsure[:0]
	for _, t := range unsure {
		if !withParent(t) {
			left = append(left, t)
		}
	}
	return targets, left, nil
}

// NewForgetTarget fills in the details of one session.
func NewForgetTarget(ctx context.Context, q Querier, s Session) (ForgetTarget, error) {
	t := ForgetTarget{Session: s}
	if err := q.QueryRowContext(ctx, `SELECT source_file FROM sessions WHERE uuid = ?`, s.UUID).Scan(&t.SourceFile); err != nil {
		return t, err
	}
	files := []string{t.SourceFile}
	if s.UUID != "" { // every top-level session has an empty parent
		rows, err := q.QueryContext(ctx, `SELECT source_file FROM sessions s WHERE uuid <> ? AND `+db.SubagentOfSQL("s"),
			append([]any{s.UUID}, db.SubagentOfArgs(s.UUID)...)...)
		if err != nil {
			return t, err
		}
		defer rows.Close()
		for rows.Next() {
			var file string
			if err := rows.Scan(&file); err != nil {
				return t, err
			}
			files = append(files, file)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return t, err
		}
	}
	t.Subagents = len(files) - 1
	for _, f := range files {
		if _, err := os.Stat(f); errors.Is(err, fs.ErrNotExist) {
			t.Gone++
		}
	}
	return t, nil
}

// projectRecorded reports whether the session's own events name its project. When a
// Claude Code transcript names no folder, ingest guesses one from the directory name,
// where "-" stands for "/" but also for itself: a session of /p/foo-bar is then stored
// under /p/foo/bar. Other sources store only what they recorded.
func projectRecorded(ctx context.Context, q Querier, t ForgetTarget) (bool, error) {
	if t.Source != "" && t.Source != model.SourceClaudeCode {
		return true, nil
	}
	if recordedCWD(t.SourceFile) == t.ProjectPath {
		return true, nil
	}
	if _, err := os.Stat(t.SourceFile); !errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	// The transcript is gone; the stored events are what is left of it.
	rows, err := q.QueryContext(ctx, `SELECT raw_json FROM messages WHERE session_uuid = ? AND raw_json LIKE '%"cwd"%' ORDER BY seq LIMIT 20`, t.UUID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		var ev struct {
			CWD string `json:"cwd"`
		}
		if json.Unmarshal([]byte(raw), &ev) == nil && ev.CWD == t.ProjectPath {
			return true, nil
		}
	}
	return false, rows.Err()
}
