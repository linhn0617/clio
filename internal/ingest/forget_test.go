package ingest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/linhn0617/clio/internal/db"
)

const (
	fgA     = "aaaaaaaa-1111-4111-8111-111111111111"
	fgB     = "bbbbbbbb-2222-4222-8222-222222222222"
	fgCodex = "cccccccc-3333-4333-8333-333333333333"
	fgAgy   = "dddddddd-4444-4444-8444-444444444444"
)

func fgLine(session, text string, n int) string {
	return fmt.Sprintf(`{"type":"assistant","uuid":"%s-%d","sessionId":"%s","cwd":"/p/x","timestamp":"2026-12-01T10:00:%02dZ","message":{"id":"m%s%d","role":"assistant","model":"m","usage":{"input_tokens":5,"output_tokens":5},"content":[{"type":"text","text":%q},{"type":"tool_use","id":"t%s%d","name":"Read","input":{"file_path":"/p/x/%s.go"}}]}}`+"\n",
		session, n, session, n, session, n, text, session, n, session)
}

func fgWrite(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	return path
}

func fgIndex(t *testing.T, ing *Ingester, root string, force bool) {
	t.Helper()
	if _, err := ing.IngestAll(context.Background(), root, force); err != nil {
		t.Fatal(err)
	}
}

// fgRows counts, over every table that can hold something of a session, the rows
// that belong to uuid.
func fgRows(t *testing.T, d *db.DB, uuid string) int {
	t.Helper()
	var n int
	if err := d.QueryRow(`SELECT
		(SELECT count(*) FROM sessions WHERE uuid = ?1) +
		(SELECT count(*) FROM messages WHERE session_uuid = ?1) +
		(SELECT count(*) FROM tool_targets WHERE session_uuid = ?1) +
		(SELECT count(*) FROM session_usage WHERE session_uuid = ?1) +
		(SELECT count(*) FROM source_conflicts WHERE uuid = ?1) +
		(SELECT count(*) FROM ingest_state WHERE source_file LIKE '%' || ?1 || '%')`, uuid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func fgCount(t *testing.T, d *db.DB, q string, args ...any) (n int) {
	t.Helper()
	if err := d.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestForgetDeletesAndKeepsOut(t *testing.T) {
	ctx, root, d := context.Background(), t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	a := fgWrite(t, filepath.Join(root, "-p-x", fgA+".jsonl"), fgLine(fgA, "flamingo parent", 1))
	fgWrite(t, filepath.Join(root, "-p-x", fgA, "subagents", "agent-1.jsonl"), fgLine(fgA, "flamingo child", 1))
	fgWrite(t, filepath.Join(root, "-p-x", fgB+".jsonl"), fgLine(fgB, "flamingo other", 1))
	// A copy of the transcript in another folder is tracked under its own path.
	fgWrite(t, filepath.Join(root, "-p-copy", fgA+".jsonl"), fgLine(fgA, "flamingo parent", 1))
	fgIndex(t, ing, root, false)
	before := fgRows(t, d, fgB)
	if fgRows(t, d, fgA) == 0 || fgRows(t, d, "agent-1") == 0 || before == 0 {
		t.Fatal("seed was not indexed")
	}

	if err := ing.Forget(ctx, fgA); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		for _, id := range []string{fgA, "agent-1", "agent-2"} {
			if n := fgRows(t, d, id); n != 0 {
				t.Errorf("%s: %d rows of %s", when, n, id)
			}
		}
		if n := fgRows(t, d, fgB); n != before {
			t.Errorf("%s: the other session has %d rows, want %d", when, n, before)
		}
		if n := fgCount(t, d, `SELECT count(*) FROM messages_fts WHERE messages_fts MATCH 'flamingo'`); n != 1 {
			t.Errorf("%s: %d full-text hits, want 1", when, n)
		}
		if n := fgCount(t, d, `SELECT count(*) FROM tool_calls WHERE message_id NOT IN (SELECT id FROM messages)`); n != 0 {
			t.Errorf("%s: %d orphaned tool calls", when, n)
		}
	}
	check("after forget")
	fgIndex(t, ing, root, false)
	check("incremental")
	fgIndex(t, ing, root, true)
	check("full")
	fgWrite(t, a, fgLine(fgA, "flamingo again", 2))
	fgWrite(t, filepath.Join(root, "-p-x", fgA, "subagents", "agent-2.jsonl"), fgLine(fgA, "flamingo late child", 1))
	fgIndex(t, ing, root, false)
	check("grown, with a new subagent")
	if _, _, err := ing.IngestFile(ctx, a, false); err != nil { // the watcher's path
		t.Fatal(err)
	}
	check("single file")

	if ok, err := ing.Unforget(ctx, fgA); err != nil || !ok {
		t.Fatalf("undo: %v, %v", ok, err)
	}
	fgIndex(t, ing, root, false)
	for _, id := range []string{fgA, "agent-1", "agent-2"} {
		if fgRows(t, d, id) == 0 {
			t.Errorf("undo did not bring %s back", id)
		}
	}
	if ok, err := ing.Unforget(ctx, fgA); err != nil || ok {
		t.Errorf("a second undo: %v, %v", ok, err)
	}
}

// Only the content names the parent here, so the check on the path cannot see it.
func TestForgottenParentNamedInContentOnly(t *testing.T) {
	ctx, root, d := context.Background(), t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	fgWrite(t, filepath.Join(root, "-p-x", fgA+".jsonl"), fgLine(fgA, "parent", 1))
	fgIndex(t, ing, root, false)
	if err := ing.Forget(ctx, fgA); err != nil {
		t.Fatal(err)
	}
	fgWrite(t, filepath.Join(root, "-p-x", "elsewhere", "subagents", "agent-9.jsonl"), fgLine(fgA, "child", 1))
	fgIndex(t, ing, root, false)
	if n := fgRows(t, d, "agent-9"); n != 0 {
		t.Fatalf("%d rows of a forgotten session's subagent", n)
	}
}

func TestForgetSubagentAloneKeepsParent(t *testing.T) {
	ctx, root, d := context.Background(), t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	fgWrite(t, filepath.Join(root, "-p-x", fgA+".jsonl"), fgLine(fgA, "parent", 1))
	fgWrite(t, filepath.Join(root, "-p-x", fgA, "subagents", "agent-1.jsonl"), fgLine(fgA, "child", 1))
	fgWrite(t, filepath.Join(root, "-p-x", fgA, "subagents", "agent-10.jsonl"), fgLine(fgA, "child", 1))
	fgIndex(t, ing, root, false)
	if err := ing.Forget(ctx, "agent-1"); err != nil {
		t.Fatal(err)
	}
	fgIndex(t, ing, root, true)
	if n := fgCount(t, d, `SELECT count(*) FROM sessions WHERE uuid = 'agent-1'`); n != 0 {
		t.Error("the subagent came back")
	}
	if n := fgCount(t, d, `SELECT count(*) FROM ingest_state`); n != 2 {
		t.Errorf("%d tracked files, want the parent and agent-10", n)
	}
	if n := fgCount(t, d, `SELECT count(*) FROM sessions WHERE uuid IN (?, 'agent-10')`, fgA); n != 2 {
		t.Error("the parent or a sibling with a similar id was deleted")
	}
}

func TestForgetOtherSources(t *testing.T) {
	ctx, d := context.Background(), openTestDB(t)
	codexRoot, agyRoot := t.TempDir(), t.TempDir()
	ing := New(d, nil)
	ing.AddSource(codexSource{root: codexRoot})
	ing.AddSource(antigravitySource{root: agyRoot})
	fgWrite(t, filepath.Join(codexRoot, "2026", "12", "01", "rollout-2026-12-01T10-00-00-"+fgCodex+".jsonl"),
		`{"timestamp":"2026-12-01T10:00:00Z","type":"session_meta","payload":{"id":"`+fgCodex+`","cwd":"/p/x"}}`+"\n"+
			`{"timestamp":"2026-12-01T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello codex"}]}}`+"\n")
	fgWrite(t, filepath.Join(agyRoot, fgAgy, ".system_generated", "logs", "transcript_full.jsonl"),
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-01T10:00:00Z","content":"<USER_REQUEST>hello agy</USER_REQUEST>"}`+"\n")
	fgIndex(t, ing, t.TempDir(), false)
	for _, id := range []string{fgCodex, fgAgy} {
		if fgCount(t, d, `SELECT count(*) FROM sessions WHERE uuid = ?`, id) != 1 {
			t.Fatalf("%s was not indexed", id)
		}
		if err := ing.Forget(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	fgIndex(t, ing, t.TempDir(), true)
	for _, id := range []string{fgCodex, fgAgy} {
		if n := fgRows(t, d, id); n != 0 {
			t.Errorf("%d rows of %s", n, id)
		}
	}
}

func TestForgetUnknownSessionRecordsNothing(t *testing.T) {
	d := openTestDB(t)
	if err := New(d, nil).Forget(context.Background(), fgA); !errors.Is(err, ErrNotIndexed) {
		t.Fatalf("err = %v", err)
	}
	if n := fgCount(t, d, `SELECT count(*) FROM forgotten_sessions`); n != 0 {
		t.Errorf("%d ids recorded", n)
	}
}

// A failure at the last step must leave the session whole.
func TestForgetIsAtomic(t *testing.T) {
	root, d := t.TempDir(), openTestDB(t)
	ing := New(d, nil)
	fgWrite(t, filepath.Join(root, "-p-x", fgA+".jsonl"), fgLine(fgA, "parent", 1))
	fgIndex(t, ing, root, false)
	before := fgRows(t, d, fgA)
	if _, err := d.Exec(`CREATE TRIGGER fail BEFORE INSERT ON forgotten_sessions BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	if err := ing.Forget(context.Background(), fgA); err == nil {
		t.Fatal("want an error")
	}
	if n := fgRows(t, d, fgA); n != before {
		t.Errorf("%d rows left of %d", n, before)
	}
}
