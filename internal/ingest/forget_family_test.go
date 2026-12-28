package ingest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/model"
)

func TestFirstAppendedCWD(t *testing.T) {
	root, d := t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	path := fgWrite(t, filepath.Join(root, "-wrong", fgA+".jsonl"), strings.Replace(fgLine(fgA, strings.Repeat("x", fingerprintWindow), 1), `"cwd":"/p/x",`, "", 1))
	fgIndex(t, ing, root, false)
	fgWrite(t, path, fgLine(fgA, "first", 2))
	fgIndex(t, ing, root, false)
	fgWrite(t, path, strings.Replace(fgLine(fgA, "later", 3), "/p/x", "/later", 1))
	fgIndex(t, ing, root, false)
	if fgCount(t, d, "SELECT count(*) FROM sessions WHERE project_recorded=1 AND project_path='/p/x'") != 1 {
		t.Fatal("first cwd not retained")
	}
}

func TestLateMiddle(t *testing.T) {
	ctx, root, d := context.Background(), t.TempDir(), openTestDB(t)
	ing := cxIngester(d, root)
	cxWrite(t, root, cxRoot, "")
	cxWrite(t, root, cxOther, cxRoot)
	fgIndex(t, ing, t.TempDir(), false)
	for _, id := range []string{cxOther, cxRoot} {
		if err := ing.Forget(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	cxWrite(t, root, cxChild, cxGrand)
	cxWrite(t, root, cxGrand, cxRoot)
	for _, full := range []bool{false, true} {
		fgIndex(t, ing, t.TempDir(), full)
		if fgRows(t, d, cxChild) != 0 {
			t.Errorf("grandchild survived full=%v", full)
		}
	}
	if _, err := ing.Unforget(ctx, cxRoot); err != nil {
		t.Fatal(err)
	}
	fgIndex(t, ing, t.TempDir(), false)
	if fgRows(t, d, cxChild) == 0 || fgRows(t, d, cxGrand) == 0 || fgRows(t, d, cxOther) != 0 {
		t.Fatal("wrong undo")
	}
}

func TestMissingRootsRetry(t *testing.T) {
	ctx, root, cx, d := context.Background(), t.TempDir(), t.TempDir(), openTestDB(t)
	ing := cxIngester(d, cx)
	cxWrite(t, cx, cxRoot, "")
	cxWrite(t, cx, cxChild, cxRoot)
	cxWrite(t, cx, cxGrand, cxChild)
	fgWrite(t, filepath.Join(root, "-p", fgA+".jsonl"), fgLine(fgA, "root", 1))
	fgIndex(t, ing, root, false)
	if _, err := d.Exec("UPDATE sessions SET project_recorded=NULL,parent_session=NULL WHERE uuid IN (?,?)", cxChild, fgA); err != nil {
		t.Fatal(err)
	}
	move := func(a, b string) {
		for _, dir := range []string{root, cx} {
			if err := os.Rename(dir+a, dir+b); err != nil {
				t.Fatal(err)
			}
		}
	}
	move("", ".offline")
	fgIndex(t, ing, root, false)
	move(".offline", "")
	if n := fgCount(t, d, "SELECT count(*) FROM sessions WHERE project_recorded IS NULL"); n != 2 {
		t.Errorf("pending %d", n)
	}
	if err := ing.Forget(ctx, cxRoot); err != nil {
		t.Fatal(err)
	}
	fgIndex(t, ing, root, false)
	if fgRows(t, d, cxChild)+fgRows(t, d, cxGrand) != 0 {
		t.Error("backfilled family survived")
	}
	if fgRows(t, d, fgA) == 0 {
		t.Error("unrelated session lost")
	}
}

func TestLegacyParentReset(t *testing.T) {
	root, d := t.TempDir(), openTestDB(t)
	ing := cxIngester(d, root)
	cxWrite(t, root, cxChild, cxRoot)
	fgIndex(t, ing, t.TempDir(), false)
	if _, err := d.Exec("UPDATE sessions SET parent_session=NULL"); err != nil {
		t.Fatal(err)
	}
	fgIndex(t, ing, t.TempDir(), false)
	if parentOf(t, d, cxChild) != cxRoot {
		t.Fatal("parent not repaired")
	}
}

func TestCodexForkKept(t *testing.T) {
	root, d := t.TempDir(), openTestDB(t)
	ing := cxIngester(d, root)
	cxWrite(t, root, cxRoot, "")
	for id, source := range map[string]string{cxChild: `"cli"`, cxGrand: `{"subagent":"review"}`, cxOther: `{}`} {
		path := cxWrite(t, root, id, cxRoot)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		line := strings.SplitN(string(data), "\n", 2)
		line[0] = strings.Split(line[0], `"source":`)[0] + `"source":` + source + "}}"
		if err := os.WriteFile(path, []byte(strings.Join(line, "\n")), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if i == 1 {
			if _, err := d.Exec("UPDATE sessions SET parent_session=NULL,project_recorded=NULL"); err != nil {
				t.Fatal(err)
			}
		}
		fgIndex(t, ing, t.TempDir(), false)
		if parentOf(t, d, cxChild) != "" || parentOf(t, d, cxOther) != "" || parentOf(t, d, cxGrand) != cxRoot {
			t.Errorf("wrong parents pass %d", i)
		}
	}
	if err := ing.Forget(context.Background(), cxRoot); err != nil {
		t.Fatal(err)
	}
	if fgRows(t, d, cxChild) == 0 || fgRows(t, d, cxOther) == 0 || fgRows(t, d, cxGrand) != 0 {
		t.Fatal("wrong family forgotten")
	}
}

// A subagent forgotten by itself can reach the write lock again when only its content
// names it; its own request must outlive an undo of the conversation.
func TestOwnRequestSurvivesParentUndo(t *testing.T) {
	d := openTestDB(t)
	ing := New(d, nil)
	if _, err := d.Exec(`INSERT INTO forgotten_sessions(session_uuid, forgotten_at) VALUES ('root', 1), ('child', 1)`); err != nil {
		t.Fatal(err)
	}
	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	sess := model.Session{UUID: "child", ParentSession: "root", Source: model.SourceCodex}
	if skip, err := ing.skipForgotten(context.Background(), tx, sess); err != nil || !skip {
		t.Fatalf("skip %v, %v", skip, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if ok, err := ing.Unforget(context.Background(), "root"); err != nil || !ok {
		t.Fatalf("undo %v, %v", ok, err)
	}
	if ok, err := isForgotten(d, "child"); err != nil || !ok {
		t.Errorf("child forgotten %v, %v", ok, err)
	}
}

// Two conversations can hold a subagent file of the same name. Forgetting one leaves
// the other's alone, whichever is indexed and whichever shows up later.
func TestForgetKeepsNamesakeOfAnother(t *testing.T) {
	for _, tc := range []struct{ first, second, forget, keep string }{
		{fgA, fgB, fgA, fgB}, {fgB, fgA, fgA, fgB}, {fgA, fgB, fgB, fgA}, {fgB, fgA, fgB, fgA},
	} {
		t.Run(tc.first[:1]+" first, forget "+tc.forget[:1], func(t *testing.T) {
			root, d := t.TempDir(), openTestDB(t)
			ing := New(d, nil)
			write := func(id string) string {
				return fgWrite(t, filepath.Join(root, "-p", id, "subagents", "agent-dup.jsonl"), fgLine(id, "dup of "+id, 2))
			}
			for _, id := range []string{fgA, fgB} {
				fgWrite(t, filepath.Join(root, "-p", id+".jsonl"), fgLine(id, "root", 1))
			}
			write(tc.first)
			fgIndex(t, ing, root, false)
			if err := ing.Forget(context.Background(), tc.forget); err != nil {
				t.Fatal(err)
			}
			write(tc.second)
			for _, full := range []bool{false, true, false} {
				fgIndex(t, ing, root, full)
				if n := fgCount(t, d, `SELECT count(*) FROM messages WHERE session_uuid='agent-dup' AND content = ?`, "dup of "+tc.keep); n != 1 {
					t.Errorf("full=%v: %d messages of the other conversation's subagent, want 1", full, n)
				}
				if n := fgCount(t, d, `SELECT count(*) FROM messages WHERE content = ?`, "dup of "+tc.forget); n != 0 {
					t.Errorf("full=%v: %d messages of the forgotten one", full, n)
				}
			}
			forgotten, err := ing.ForgottenFiles()
			if err != nil {
				t.Fatal(err)
			}
			if !forgotten(write(tc.forget)) || forgotten(write(tc.keep)) {
				t.Error("doctor would count the wrong file")
			}
		})
	}
}

// A session indexed by an older version has NULL until the backfill; a folder it moved
// to since must not replace the one it started in.
func TestUpgradeKeepsFirstCWD(t *testing.T) {
	root, d := t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	long := strings.Repeat("x", fingerprintWindow)
	kept := fgWrite(t, filepath.Join(root, "-p-x", fgA+".jsonl"), fgLine(fgA, long, 1))
	guessed := fgWrite(t, filepath.Join(root, "-p-x", fgB+".jsonl"), strings.Replace(fgLine(fgB, long, 1), `"cwd":"/p/x",`, "", 1))
	fgIndex(t, ing, root, false)
	if _, err := d.Exec(`UPDATE sessions SET project_recorded = NULL, project_path = CASE uuid WHEN ? THEN '/guess' ELSE project_path END`, fgB); err != nil {
		t.Fatal(err)
	}
	fgWrite(t, kept, strings.Replace(fgLine(fgA, "later", 2), "/p/x", "/later", 1))
	fgWrite(t, guessed, fgLine(fgB, "later", 2))
	fgIndex(t, ing, root, false)
	for _, id := range []string{fgA, fgB} {
		if fgCount(t, d, `SELECT count(*) FROM sessions WHERE uuid=? AND project_path='/p/x' AND project_recorded=1`, id) != 1 {
			t.Errorf("%s does not have the first folder its transcript names", id)
		}
	}
}

// Asking for a session by id counts as a request of its own, whatever put the id in the
// table before.
func TestForgetByIDAfterFamily(t *testing.T) {
	ctx := context.Background()
	t.Run("claude namesake", func(t *testing.T) {
		root, d := t.TempDir(), openTestDB(t)
		ing := New(d, nil)
		for _, id := range []string{fgA, fgB} {
			fgWrite(t, filepath.Join(root, "-p", id+".jsonl"), fgLine(id, "root", 1))
			fgWrite(t, filepath.Join(root, "-p", id, "subagents", "agent-dup.jsonl"), fgLine(id, "dup of "+id, 2))
		}
		fgIndex(t, ing, root, false)
		if err := ing.Forget(ctx, fgB); err != nil {
			t.Fatal(err)
		}
		fgIndex(t, ing, root, false)
		if err := ing.Forget(ctx, "agent-dup"); err != nil {
			t.Fatal(err)
		}
		fgIndex(t, ing, root, true)
		if n := fgRows(t, d, "agent-dup"); n != 0 {
			t.Errorf("%d rows came back", n)
		}
		if ok, err := ing.Unforget(ctx, "agent-dup"); err != nil || !ok {
			t.Errorf("undo: %v, %v", ok, err)
		}
	})
	t.Run("codex child brought back by an older version", func(t *testing.T) {
		root, d := t.TempDir(), openTestDB(t)
		ing := cxIngester(d, root)
		cxWrite(t, root, cxRoot, "")
		cxWrite(t, root, cxChild, cxRoot)
		fgIndex(t, ing, t.TempDir(), false)
		if err := ing.Forget(ctx, cxRoot); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`INSERT INTO sessions(uuid, source, source_file, project_recorded) VALUES (?, 'codex', '/old', 1)`, cxChild); err != nil {
			t.Fatal(err)
		}
		if err := ing.Forget(ctx, cxChild); err != nil {
			t.Fatal(err)
		}
		if _, err := ing.Unforget(ctx, cxRoot); err != nil {
			t.Fatal(err)
		}
		if ok, err := isForgotten(d, cxChild); err != nil || !ok {
			t.Errorf("forgotten by itself: %v, %v", ok, err)
		}
	})
}

// Older layouts keep a subagent's transcript next to its conversation's.
func TestForgetKeepsFlatNamesake(t *testing.T) {
	root, d := t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	fgWrite(t, filepath.Join(root, "-p", fgA+".jsonl"), fgLine(fgA, "root", 1))
	fgWrite(t, filepath.Join(root, "-p", fgB+".jsonl"), fgLine(fgB, "root", 1))
	fgWrite(t, filepath.Join(root, "-p", "agent-dup.jsonl"), fgLine(fgB, "flat", 2))
	fgIndex(t, ing, root, false)
	if err := ing.Forget(context.Background(), fgA); err != nil {
		t.Fatal(err)
	}
	fgWrite(t, filepath.Join(root, "-p", fgA, "subagents", "agent-dup.jsonl"), fgLine(fgA, "late", 2))
	for _, full := range []bool{false, true} {
		fgIndex(t, ing, root, full)
		if n := fgCount(t, d, `SELECT count(*) FROM messages WHERE session_uuid='agent-dup' AND content='flat'`); n != 1 {
			t.Errorf("full=%v: %d, want 1", full, n)
		}
	}
}

func TestReadOriginPastLargeFirstLine(t *testing.T) {
	line := strings.Replace(fgLine(fgA, strings.Repeat("x", 5<<20), 1), `"cwd":"/p/x",`, "", 1)
	path := fgWrite(t, filepath.Join(t.TempDir(), "a.jsonl"), line+fgLine(fgA, "next", 2))
	if cwd, _, err := readOrigin(path, false); err != nil || cwd != "/p/x" {
		t.Errorf("%q, %v", cwd, err)
	}
}
