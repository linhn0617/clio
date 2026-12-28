package sessions

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/linhn0617/clio/internal/db"
)

// ForgetTarget is a session `clio forget` would delete, with what the user should know
// before agreeing to it.
type ForgetTarget struct {
	Session
	Subagents int // deleted along with it
	// Gone counts, of the session and its subagents, those without a transcript on
	// disk: clio has the only copy.
	Gone int
}

// ProjectForgetTargets returns the indexed sessions, of every source, whose project is
// path or lies beneath it, newest first. A subagent is listed by itself only when its
// parent is not among them.
//
// unsure are sessions that seem to belong there but must not be deleted on that
// ground: no transcript confirms the project (project_recorded), or they have no id.
func ProjectForgetTargets(ctx context.Context, q Querier, path string) (targets, unsure []ForgetTarget, err error) {
	in, args := pathUnderClause("project_path", path)
	const order = ` ORDER BY COALESCE(ended_at, started_at, 0) DESC, uuid`
	const known = `(uuid <> '' AND COALESCE(project_recorded,0) = 1)`
	sure, err := querySessions(ctx, q, `SELECT `+sessionCols+` FROM sessions WHERE `+known+in+order, args...)
	if err != nil {
		return nil, nil, err
	}
	doubt, err := querySessions(ctx, q, `SELECT `+sessionCols+` FROM sessions WHERE NOT `+known+in+order, args...)
	if err != nil {
		return nil, nil, err
	}
	fam, err := db.LoadFamilies(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	below := map[string]bool{} // deleted with another one
	for _, s := range sure {
		if below[s.UUID] {
			continue
		}
		for _, m := range fam.Of(s.UUID)[1:] {
			below[m.UUID] = true
		}
	}
	pick := func(ss []Session) (out []ForgetTarget) {
		for _, s := range ss {
			if !below[s.UUID] {
				out = append(out, forgetTarget(fam, s))
			}
		}
		return out
	}
	return pick(sure), pick(doubt), nil
}

// NewForgetTarget fills in the details of one session.
func NewForgetTarget(ctx context.Context, q Querier, s Session) (ForgetTarget, error) {
	fam, err := db.LoadFamilies(ctx, q)
	if err != nil {
		return ForgetTarget{}, err
	}
	return forgetTarget(fam, s), nil
}

func forgetTarget(fam *db.Families, s Session) ForgetTarget {
	members := fam.Of(s.UUID)
	t := ForgetTarget{Session: s, Subagents: len(members) - 1}
	for _, m := range members {
		if _, err := os.Stat(m.SourceFile); errors.Is(err, fs.ErrNotExist) {
			t.Gone++
		}
	}
	return t
}
