package ingest

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
)

const (
	cxRoot  = "019a0000-0000-7000-8000-000000000001"
	cxChild = "019a0000-0000-7000-8000-000000000002"
	cxGrand = "019a0000-0000-7000-8000-000000000003"
	cxOther = "019a0000-0000-7000-8000-000000000004"
	cxLate  = "019a0000-0000-7000-8000-000000000005"
	cxLate2 = "019a0000-0000-7000-8000-000000000006"
)

func cxWrite(t *testing.T, root, id, parent string) string {
	t.Helper()
	meta := `{"timestamp":"2026-12-01T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/p/cx","source":"cli"}}` + "\n"
	if parent != "" {
		meta = `{"timestamp":"2026-12-01T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/p/cx","parent_thread_id":"` + parent + `","source":{"subagent":{"thread_spawn":{"parent_thread_id":"` + parent + `"}}}}}` + "\n" +
			// A forked rollout repeats the meta line of the session it came from.
			`{"timestamp":"2026-12-01T10:00:00Z","type":"session_meta","payload":{"id":"` + parent + `","cwd":"/p/cx","source":"cli"}}` + "\n"
	}
	return fgWrite(t, filepath.Join(root, "2026", "12", "01", "rollout-2026-12-01T10-00-00-"+id+".jsonl"), meta+
		`{"timestamp":"2026-12-01T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello codex"}]}}`+"\n")
}

func cxIngester(d *db.DB, root string) *Ingester {
	ing := New(d, nil)
	ing.AddSource(codexSource{root: root})
	return ing
}

func parentOf(t *testing.T, d *db.DB, id string) (p string) {
	t.Helper()
	if err := d.QueryRow(`SELECT COALESCE(parent_session,'') FROM sessions WHERE uuid = ?`, id).Scan(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestForgetCodexTakesSubagents(t *testing.T) {
	ctx, root, d := context.Background(), t.TempDir(), openTestDB(t)
	ing := cxIngester(d, root)
	cxWrite(t, root, cxRoot, "")
	cxWrite(t, root, cxChild, cxRoot)
	cxWrite(t, root, cxGrand, cxChild)
	cxWrite(t, root, cxOther, "")
	fgIndex(t, ing, t.TempDir(), false)
	if err := ing.Forget(ctx, cxRoot); err != nil {
		t.Fatal(err)
	}
	// Later ones name a parent that is no longer, or never was, in the index.
	cxWrite(t, root, cxLate, cxChild)
	cxWrite(t, root, cxLate2, cxLate)
	family := []string{cxRoot, cxChild, cxGrand, cxLate, cxLate2}
	for _, full := range []bool{false, true} {
		for _, id := range family {
			if n := fgRows(t, d, id); n != 0 {
				t.Errorf("%d rows of %s", n, id[len(id)-1:])
			}
		}
		fgIndex(t, ing, t.TempDir(), full)
	}
	if fgRows(t, d, cxOther) == 0 {
		t.Error("another session was deleted")
	}
	if list, err := ing.Forgotten(ctx); err != nil || len(list) != 1 || list[0].UUID != cxRoot {
		t.Errorf("listed: %v, %v; want only the one that was asked for", list, err)
	}
	if ok, err := ing.Unforget(ctx, cxRoot); err != nil || !ok {
		t.Fatal(ok, err)
	}
	fgIndex(t, ing, t.TempDir(), false)
	for _, id := range family {
		if fgRows(t, d, id) == 0 {
			t.Errorf("undo did not bring %s back", id[len(id)-1:])
		}
	}
}

// The file of the subagent between the two is gone, so only its recorded id tells.
func TestForgetCodexAfterMiddleFileIsGone(t *testing.T) {
	root, d := t.TempDir(), openTestDB(t)
	ing := cxIngester(d, root)
	cxWrite(t, root, cxRoot, "")
	child := cxWrite(t, root, cxChild, cxRoot)
	fgIndex(t, ing, t.TempDir(), false)
	if err := ing.Forget(context.Background(), cxRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(child); err != nil {
		t.Fatal(err)
	}
	cxWrite(t, root, cxGrand, cxChild)
	fgIndex(t, ing, t.TempDir(), false)
	if n := fgRows(t, d, cxGrand); n != 0 {
		t.Errorf("%d rows of a subagent's subagent", n)
	}
}

// An index made before this version lacks the parent and how the project is known;
// one pass fills both in without reading the unchanged files again.
func TestBackfillOrigins(t *testing.T) {
	root, cxDir, d := t.TempDir(), t.TempDir(), openTestDB(t)
	ing := cxIngester(d, cxDir)
	cxWrite(t, cxDir, cxRoot, "")
	cxWrite(t, cxDir, cxChild, cxRoot)
	fgWrite(t, filepath.Join(root, "-p-x", fgA+".jsonl"), fgLine(fgA, "recorded", 1))
	gone := fgWrite(t, filepath.Join(root, "-p-x", fgB+".jsonl"), fgLine(fgB, "recorded, then deleted", 1))
	fgWrite(t, filepath.Join(root, "-p-x-y", "guess.jsonl"), `{"type":"user","uuid":"u","sessionId":"guess","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"no folder"}}`+"\n")
	pruned := fgWrite(t, filepath.Join(root, "-p-x", "pruned.jsonl"), fgLine("pruned", "nothing left to tell", 1))
	fgIndex(t, ing, root, false)
	want := func(when string) {
		t.Helper()
		for id, w := range map[string]int{fgA: 1, fgB: 1, "guess": 0, cxChild: 1} {
			if n := fgCount(t, d, `SELECT COALESCE(project_recorded,-1) FROM sessions WHERE uuid = ?`, id); n != w {
				t.Errorf("%s: %s project_recorded = %d, want %d", when, id, n, w)
			}
		}
		if p := parentOf(t, d, cxChild); p != cxRoot {
			t.Errorf("%s: parent %q", when, p)
		}
	}
	want("at ingest")
	if n := fgCount(t, d, `SELECT COALESCE(project_recorded,-1) FROM sessions WHERE uuid = 'pruned'`); n != 1 {
		t.Errorf("pruned at ingest: %d", n)
	}
	for _, q := range []string{`UPDATE sessions SET project_recorded = NULL`, `UPDATE sessions SET parent_session = NULL`,
		`UPDATE messages SET raw_json = '' WHERE session_uuid = 'pruned'`} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{gone, pruned} {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	st, err := ing.IngestAll(context.Background(), root, false)
	if err != nil || st.FilesIngested != 0 {
		t.Fatalf("%+v, %v", st, err)
	}
	want("after the backfill")
	if n := fgCount(t, d, `SELECT COALESCE(project_recorded,-1) FROM sessions WHERE uuid = 'pruned'`); n != 0 {
		t.Errorf("nothing confirms it: %d, want 0", n)
	}
	fgIndex(t, ing, root, true)
	want("after a full index")
}

// While another process writes, a pass leaves the backfill alone and the explicit call
// waits for its turn.
func TestBackfillOriginsWaitsOnlyWhenAsked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "i.sqlite")
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO sessions(uuid, source_file, source) VALUES ('s', '/gone', 'codex')`); err != nil {
		t.Fatal(err)
	}
	other, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	tx, err := other.Begin()
	if err != nil {
		t.Fatal(err)
	}
	ing := New(d, nil)
	pending := func() int {
		return fgCount(t, d, `SELECT count(*) FROM sessions WHERE project_recorded IS NULL`)
	}
	if err := ing.backfillOrigins(context.Background(), false); err != nil || pending() != 1 {
		t.Errorf("busy: %v, %d pending", err, pending())
	}
	if _, err := d.Exec(`PRAGMA busy_timeout=50`); err != nil {
		t.Fatal(err)
	}
	if err := ing.BackfillOrigins(context.Background()); err == nil {
		t.Error("never got its turn, but reported success")
	}
	if _, err := d.Exec(`PRAGMA busy_timeout=3000`); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(200*time.Millisecond, func() { tx.Rollback() })
	if err := ing.BackfillOrigins(context.Background()); err != nil || pending() != 0 {
		t.Errorf("waiting: %v, %d pending", err, pending())
	}
}
