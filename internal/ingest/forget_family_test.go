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

func TestClaudeContentGrandchild(t *testing.T) {
	root, d := t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	fgWrite(t, filepath.Join(root, "-p", fgA+".jsonl"), fgLine(fgA, "root", 1))
	fgWrite(t, filepath.Join(root, "-p", fgA, "subagents", "agent-c.jsonl"), fgLine(fgA, "child", 2))
	fgWrite(t, filepath.Join(root, "-p", fgB, "subagents", "agent-g.jsonl"), fgLine("agent-c", "grand", 3))
	fgIndex(t, ing, root, false)
	if err := ing.Forget(context.Background(), fgA); err != nil {
		t.Fatal(err)
	}
	fgIndex(t, ing, root, true)
	if fgRows(t, d, "agent-g") != 0 {
		t.Fatal("grandchild returned")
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
