package sessions

import (
	"context"
	"testing"
)

func TestCodexDescendants(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "R", "/p", 1)
	addChildSession(t, d, "C", "/p", 1, "R", "")
	addChildSession(t, d, "G", "/p", 1, "C", "")
	if _, err := d.Exec("UPDATE sessions SET source='codex', ended_at=100"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, f := range []ListFilter{{ParentSession: "R"}, {Source: "codex"}} {
		rows, err := ListSessions(ctx, d, f)
		if err != nil || (f.ParentSession != "" && len(rows) != 2) || (f.ParentSession == "" && (len(rows) != 1 || rows[0].SubagentCount != 2)) {
			t.Errorf("%+v: %+v %v", f, rows, err)
		}
	}
	b, err := ActivitySummary(ctx, d, 0, "project", "", "codex")
	if err != nil || len(b) != 1 || b[0].Sessions != 1 {
		t.Errorf("activity %+v %v", b, err)
	}
}

func TestCycleVisible(t *testing.T) {
	d := testDB(t)
	for id, p := range map[string]string{"a": "b", "b": "a", "c": "b", "z": "z"} {
		addChildSession(t, d, id, "/p", 1, p, "")
	}
	ctx := context.Background()
	rows, err := ListSessions(ctx, d, ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, s := range rows {
		seen[s.UUID] = true
		kids, err := ListSessions(ctx, d, ListFilter{ParentSession: s.UUID})
		if err != nil || len(kids) != s.SubagentCount {
			t.Fatal(kids, err)
		}
		for _, k := range kids {
			if k.UUID == s.UUID {
				t.Fatal("self")
			}
			seen[k.UUID] = true
		}
	}
	if len(seen) != 4 {
		t.Fatalf("reachable %v", seen)
	}
}
