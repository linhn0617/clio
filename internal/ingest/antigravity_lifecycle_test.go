package ingest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/search"
)

// agyRows dumps everything a transcript contributes to the index.
func agyRows(t *testing.T, e *agyEnv) string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT concat_ws('|', 's', uuid, project_path, started_at, ended_at, turn_count, title, source) FROM sessions ORDER BY uuid`,
		`SELECT concat_ws('|', 'm', seq, ts, role, content, raw_json) FROM messages ORDER BY seq`,
		`SELECT concat_ws('|', 'c', m.seq, c.tool_name, c.params_summary) FROM tool_calls c JOIN messages m ON m.id = c.message_id ORDER BY m.seq, c.rowid`,
		`SELECT concat_ws('|', 't', m.seq, x.kind, x.value) FROM tool_targets x JOIN messages m ON m.id = x.message_id ORDER BY m.seq, x.rowid`,
		`SELECT concat_ws('|', 'u', model, input_tokens, output_tokens, cache_read_tokens) FROM session_usage ORDER BY model`,
	} {
		out = append(out, e.queryStrings(t, q)...)
	}
	return strings.Join(out, "\n")
}

func agyFound(t *testing.T, database *db.DB, query string) int {
	t.Helper()
	res, err := search.Search(context.Background(), database, search.Options{Query: query, Source: "all", IncludeToolOutput: true})
	if err != nil {
		t.Fatal(err)
	}
	return len(res)
}

func TestAntigravityReplayEqualsFromScratch(t *testing.T) {
	const conv = agyContinuedConv
	before := string(readFixture(t, filepath.Join("testdata", "antigravity", "snapshots", conv, "transcript_full.before-continue.jsonl")))
	full := string(readFixture(t, filepath.Join(agyFixtureBrain, conv, ".system_generated", "logs", "transcript_full.jsonl")))
	lines := strings.SplitAfter(strings.TrimSuffix(full, "\n"), "\n")
	lines[len(lines)-1] += "\n"

	// The rewritten step carries a marker first, so that dropping it is visible.
	marked := agyContent(0, agyUserInput, "<USER_REQUEST>\nxylophonemarker\n</USER_REQUEST>") + strings.Join(lines[1:], "")
	rewritten := agyContent(0, agyUserInput, "<USER_REQUEST>\nreplacementmarker\n</USER_REQUEST>") + strings.Join(lines[1:], "")
	truncated := agyContent(0, agyUserInput, "<USER_REQUEST>\nreplacementmarker\n</USER_REQUEST>") +
		strings.Join(lines[1:len(strings.Split(strings.TrimSuffix(before, "\n"), "\n"))], "")
	tail := agyLine(len(lines), agyPlannerResponse, map[string]any{"content": "trailingmarker", "model": "m", "response_id": "tail", "input_tokens": 7})

	e := newAgyEnv(t)
	// A database that answers, without this conversation: titles come from the
	// transcript. (One that cannot be asked leaves the stored title alone.)
	agySummariesFor(t, e.root, "another", "t", "[]")
	for _, step := range []struct {
		name, transcript string
		gone, present    string
	}{
		{"snapshot", before, "", ""},
		{"continued", full + tail, "", "trailingmarker"},
		{"marked", marked + tail, "", "xylophonemarker"},
		{"rewritten", rewritten + tail, "xylophonemarker", "replacementmarker"},
		{"truncated", truncated, "trailingmarker", "replacementmarker"},
	} {
		if err := e.ingest(t, step.transcript, false); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		fresh := agyRun(t, step.transcript)
		if got, want := agyRows(t, e), agyRows(t, fresh); got != want {
			t.Errorf("%s: replayed rows differ from a from-scratch ingest:\n%s\nwant\n%s", step.name, got, want)
		}
		if step.gone != "" && agyFound(t, e.db, step.gone) != 0 {
			t.Errorf("%s: %q is still searchable", step.name, step.gone)
		}
		if step.present != "" && agyFound(t, e.db, step.present) == 0 {
			t.Errorf("%s: %q is not searchable", step.name, step.present)
		}
	}
}

func TestAntigravityDeletedAndUnavailableSources(t *testing.T) {
	e := agyRun(t, agyContent(0, agyUserInput, "keep me"))
	projects := t.TempDir()
	ctx := context.Background()
	state := func() (msgs, marked int) {
		t.Helper()
		if err := e.db.QueryRow(`SELECT (SELECT count(*) FROM messages),
			(SELECT count(*) FROM ingest_state WHERE source_missing_at IS NOT NULL)`).Scan(&msgs, &marked); err != nil {
			t.Fatal(err)
		}
		return msgs, marked
	}

	// The whole brain root is gone: nothing is marked or purged.
	away := e.root + ".away"
	if err := os.Rename(e.root, away); err != nil {
		t.Fatal(err)
	}
	if n, err := e.ing.DeleteMissing(ctx, projects); err != nil || n != 0 {
		t.Fatalf("DeleteMissing with no brain root: %d %v", n, err)
	}
	if msgs, marked := state(); msgs != 1 || marked != 0 {
		t.Fatalf("with no brain root: %d messages, %d marked", msgs, marked)
	}
	if err := os.Rename(away, e.root); err != nil {
		t.Fatal(err)
	}

	// One transcript is deleted: retained and marked, then purged on request.
	if err := os.Remove(e.path); err != nil {
		t.Fatal(err)
	}
	if err := e.ing.PurgeMissing(ctx, projects); err != nil {
		t.Fatal(err)
	}
	if msgs, marked := state(); msgs != 1 || marked != 1 {
		t.Fatalf("after deleting: %d messages, %d marked, want 1 and 1", msgs, marked)
	}
	if n, err := e.ing.DeleteMissing(ctx, projects); err != nil || n != 1 {
		t.Fatalf("DeleteMissing: %d %v", n, err)
	}
	if msgs, _ := state(); msgs != 0 {
		t.Fatalf("after purging: %d messages", msgs)
	}
}

func TestAntigravityRawRetention(t *testing.T) {
	e := newAgyEnv(t)
	ctx := context.Background()
	old := agyLine(0, agyUserInput, map[string]any{"content": "old words", "created_at": "2020-01-01T00:00:00Z"})
	raw := func() string {
		return strings.Join(e.queryStrings(t, `SELECT COALESCE(raw_json, '') FROM messages`), "")
	}
	if err := e.db.PutSetting(ctx, db.RawRetentionKey, "14d"); err != nil {
		t.Fatal(err)
	}
	if err := e.ingest(t, old, false); err != nil {
		t.Fatal(err)
	}
	if got := raw(); got != "" || agyFound(t, e.db, "old words") != 1 {
		t.Fatalf("with retention on: raw_json %q", got)
	}
	if err := e.db.DeleteSetting(ctx, db.RawRetentionKey); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ing.IngestAll(ctx, t.TempDir(), true); err != nil {
		t.Fatal(err)
	}
	if got := raw(); !strings.Contains(got, "old words") {
		t.Fatalf("after a full reindex with retention off: raw_json %q", got)
	}
}

func TestAntigravityUUIDOwnedByAnotherSourceIsRefused(t *testing.T) {
	agyDataDir(t)
	e := newAgyEnv(t)
	agySummariesFor(t, e.root, agyTestConv, "agy title", `["file:///Users/dev/agy"]`)
	if _, err := e.db.Exec(`INSERT INTO sessions(uuid, source_file, title, source) VALUES (?, '/elsewhere.jsonl', 'codex title', 'codex')`, agyTestConv); err != nil {
		t.Fatal(err)
	}
	if err := e.ingest(t, agyContent(0, agyUserInput, "intruder"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ing.IngestAll(context.Background(), t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
	if got := e.queryStrings(t, `SELECT concat_ws('|', source, title, COALESCE(project_path, 'none')) FROM sessions`); len(got) != 1 || got[0] != "codex|codex title|none" {
		t.Errorf("sessions = %q", got)
	}
	if n := len(e.messages(t)); n != 0 {
		t.Errorf("%d messages were indexed", n)
	}
	got := e.queryStrings(t, `SELECT concat_ws('|', source_file, seen_source, conflicting_source) FROM source_conflicts`)
	if len(got) != 1 || got[0] != e.path+"|codex|antigravity" {
		t.Errorf("source_conflicts = %q", got)
	}
}
