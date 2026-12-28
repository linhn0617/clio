package db

import (
	"context"
	"database/sql"
	"strings"

	"github.com/linhn0617/clio/internal/model"
)

// SubagentParents returns the names of the session folders that hold a transcript as a
// subagent's, outermost first: Claude Code writes <session>/subagents/agent-<id>.jsonl,
// also with folders between the two. Nil for a transcript that is in none. Stored paths
// have either separator.
func SubagentParents(path string) (ids []string) {
	dirs := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	for i := 1; i < len(dirs)-1; i++ {
		if dirs[i] == "subagents" {
			ids = append(ids, dirs[i-1])
		}
	}
	return ids
}

// FamilyMember is an indexed session, as Families holds it.
type FamilyMember struct{ UUID, SourceFile, Source string }

// Families links indexed sessions to their subagents.
type Families struct {
	byID     map[string]FamilyMember
	children map[string][]string
}

// LoadFamilies reads the links: a subagent belongs to the session it names as its
// parent and to those whose folder holds its transcript.
func LoadFamilies(ctx context.Context, q interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}) (*Families, error) {
	rows, err := q.QueryContext(ctx, `SELECT uuid, source_file, COALESCE(source,''), COALESCE(parent_session,'') FROM sessions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	f := &Families{byID: map[string]FamilyMember{}, children: map[string][]string{}}
	for rows.Next() {
		var m FamilyMember
		var parent string
		if err := rows.Scan(&m.UUID, &m.SourceFile, &m.Source, &parent); err != nil {
			return nil, err
		}
		f.byID[m.UUID] = m
		parents := []string{parent}
		if m.Source == "" || m.Source == model.SourceClaudeCode {
			parents = append(parents, SubagentParents(m.SourceFile)...)
		}
		for _, p := range parents {
			if p != "" { // every top-level session has an empty parent
				f.children[p] = append(f.children[p], m.UUID)
			}
		}
	}
	return f, rows.Err()
}

// Of returns the session itself, then its subagents and theirs; nil if it is not indexed.
func (f *Families) Of(uuid string) []FamilyMember {
	if _, ok := f.byID[uuid]; !ok {
		return nil
	}
	return append([]FamilyMember{f.byID[uuid]}, f.Descendants(uuid)...)
}

// Descendants also finds children indexed before their parent arrives.
func (f *Families) Descendants(uuid string) (out []FamilyMember) {
	seen := map[string]bool{uuid: true}
	for queue := []string{uuid}; len(queue) > 0; queue = queue[1:] {
		for _, c := range f.children[queue[0]] {
			if c != "" && !seen[c] {
				out = append(out, f.byID[c])
				seen[c] = true
				queue = append(queue, c)
			}
		}
	}
	return out
}
