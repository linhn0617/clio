package ingest

import (
	"context"
	"path/filepath"
	"testing"
)

func fgCodexFile(t *testing.T, root, name, id string) string {
	t.Helper()
	meta := `{"timestamp":"2026-12-01T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/p/cx"}}` + "\n"
	return fgWrite(t, filepath.Join(root, "2026", "12", "01", name), meta+
		`{"timestamp":"2026-12-01T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello codex"}]}}`+"\n")
}

// A session can be indexed under an empty id, and every top-level session has an
// empty parent: forgetting the one must not shut out the others.
func TestForgetEmptyIDDoesNotStopIndexing(t *testing.T) {
	ctx, root, codexRoot, d := context.Background(), t.TempDir(), t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	ing.AddSource(codexSource{root: codexRoot})
	fgCodexFile(t, codexRoot, "rollout-backup.jsonl", "")
	fgIndex(t, ing, root, false)
	if n := fgCount(t, d, `SELECT count(*) FROM sessions WHERE uuid = ''`); n != 1 {
		t.Fatalf("%d sessions without an id, want 1", n)
	}
	if err := ing.Forget(ctx, ""); err == nil {
		t.Error("an empty id was accepted")
	}
	// Even with such a row, as from another version.
	if _, err := d.Exec(`INSERT OR IGNORE INTO forgotten_sessions(session_uuid, forgotten_at) VALUES ('', 1)`); err != nil {
		t.Fatal(err)
	}
	path := fgWrite(t, filepath.Join(root, "-p-x", fgA+".jsonl"), fgLine(fgA, "new", 1))
	fgIndex(t, ing, root, false)
	if fgRows(t, d, fgA) == 0 {
		t.Error("a new session was not indexed")
	}
	if forgotten, err := ing.ForgottenFiles(); err != nil || forgotten(path) {
		t.Errorf("an indexed file counts as forgotten (%v)", err)
	}
}

// The folder says the subagent is A's, its lines say B's.
func TestForgetSubagentByFolderOrContent(t *testing.T) {
	ctx := context.Background()
	for _, forget := range []string{fgA, fgB} {
		root, d := t.TempDir(), openTestDB(t)
		ing := New(d, nil)
		fgWrite(t, filepath.Join(root, "-p-x", fgA+".jsonl"), fgLine(fgA, "parent", 1))
		fgWrite(t, filepath.Join(root, "-p-x", fgB+".jsonl"), fgLine(fgB, "parent", 1))
		child := fgWrite(t, filepath.Join(root, "-p-x", fgA, "subagents", "agent-7.jsonl"), fgLine(fgB, "child", 1))
		fgIndex(t, ing, root, false)
		if err := ing.Forget(ctx, forget); err != nil {
			t.Fatal(err)
		}
		for _, full := range []bool{false, true} {
			if n := fgRows(t, d, "agent-7"); n != 0 {
				t.Errorf("forgot %s: %d rows of its subagent", forget[:4], n)
			}
			fgIndex(t, ing, root, full)
		}
		if forgotten, err := ing.ForgottenFiles(); err != nil || !forgotten(child) {
			t.Errorf("forgot %s: its subagent's file does not count as forgotten (%v)", forget[:4], err)
		}
	}
}

func TestForgetNestedSubagent(t *testing.T) {
	ctx, root, d := context.Background(), t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	fgWrite(t, filepath.Join(root, "-p-x", fgA+".jsonl"), fgLine(fgA, "parent", 1))
	fgWrite(t, filepath.Join(root, "-p-x", fgA, "subagents", "workflows", "wf_1", "agent-w.jsonl"), fgLine(fgA, "child", 1))
	fgIndex(t, ing, root, false)
	if fgRows(t, d, "agent-w") == 0 {
		t.Fatal("seed was not indexed")
	}
	if err := ing.Forget(ctx, fgA); err != nil {
		t.Fatal(err)
	}
	fgWrite(t, filepath.Join(root, "-p-x", fgA, "subagents", "workflows", "wf_2", "agent-late.jsonl"), fgLine(fgA, "child", 1))
	for _, full := range []bool{false, true} {
		if n := fgRows(t, d, "agent-w") + fgRows(t, d, "agent-late"); n != 0 {
			t.Errorf("%d rows of nested subagents", n)
		}
		fgIndex(t, ing, root, full)
	}
	if ok, err := ing.Unforget(ctx, fgA); err != nil || !ok {
		t.Fatal(ok, err)
	}
	fgIndex(t, ing, root, false)
	if fgRows(t, d, "agent-w") == 0 || fgRows(t, d, "agent-late") == 0 {
		t.Error("undo did not bring the nested subagents back")
	}
}

// The file name carries no id, so only the content tells that it was forgotten.
func TestForgottenFilesReadsContent(t *testing.T) {
	ctx, codexRoot, d := context.Background(), t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	ing.AddSource(codexSource{root: codexRoot})
	x := fgCodexFile(t, codexRoot, "rollout-x.jsonl", "x")
	y := fgCodexFile(t, codexRoot, "rollout-y.jsonl", "y")
	fgIndex(t, ing, t.TempDir(), false)
	if err := ing.Forget(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	forgotten, err := ing.ForgottenFiles()
	if err != nil {
		t.Fatal(err)
	}
	if !forgotten(x) || forgotten(y) {
		t.Errorf("x %v, y %v; want true, false", forgotten(x), forgotten(y))
	}
}
