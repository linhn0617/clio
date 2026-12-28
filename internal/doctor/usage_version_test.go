package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/ingest"
)

// Old totals, transcript deleted, then only an index pass (no PurgeMissing):
// doctor must still say the total may be overstated, without warning.
func TestDoctorOutdatedUsageAfterDeleteAndIndex(t *testing.T) {
	ctx := context.Background()
	projects := t.TempDir()
	dir := filepath.Join(projects, "-Users-x-proj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sess-g.jsonl")
	line := `{"type":"assistant","uuid":"g-1","timestamp":"2026-07-01T10:00:00Z","sessionId":"sess-g","message":{"id":"m","role":"assistant","model":"x","content":[{"type":"text","text":"x"}],"usage":{"input_tokens":10,"output_tokens":5}}}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(t.TempDir(), "d.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ing := ingest.New(d, nil)
	if _, err := ing.IngestAll(ctx, projects, false); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE session_usage SET usage_version = 1`); err != nil {
		t.Fatal(err)
	}

	// Transcript still there: the next index fixes it, so doctor warns.
	diag := findResult(t, Run(d, projects, d.Path()), "usage diagnostics")
	if diag.OK || !strings.Contains(diag.Detail, "1 session(s) still have usage from an older algorithm; run `clio index`") {
		t.Fatalf("pending diagnostics=%+v", diag)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := ing.IngestAll(ctx, projects, false); err != nil {
		t.Fatal(err)
	}
	diag = findResult(t, Run(d, projects, d.Path()), "usage diagnostics")
	if !diag.OK || !strings.Contains(diag.Detail, "1 session(s) with a deleted transcript keep usage that may be overstated") {
		t.Fatalf("deleted diagnostics=%+v", diag)
	}
}
