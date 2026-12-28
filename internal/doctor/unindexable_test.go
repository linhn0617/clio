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

// A transcript no index pass can read again must not keep doctor warning: there
// is nothing the user could run to clear it. One that can be read again must.
func TestDoctorTranscriptIndexCannotReadAgain(t *testing.T) {
	const line = `{"type":"assistant","uuid":"g-1","timestamp":"2026-07-01T10:00:00Z","sessionId":"sess-g","message":{"id":"m","role":"assistant","model":"x","content":[{"type":"text","text":"x"}],"usage":{"input_tokens":10,"output_tokens":5}}}` + "\n"
	const kept = "1 session(s) keep usage that may be overstated"
	for _, c := range []struct {
		name    string
		content string // rewritten transcript; "same" leaves it alone
		moved   bool   // the projects dir is another one now
		index   bool   // index passes run before doctor
		recOK   bool
		rec     string
		usageOK bool
		usage   string
	}{
		{"emptied", "", false, true, true, "1 emptied", true, kept},
		{"half a line", `{"type":`, false, true, true, "1 emptied", true, kept},
		{"outside the projects dir", "same", true, true, true, "", true, kept},
		{"shorter, not indexed yet", strings.Replace(line, `"x"}]`, `""}]`, 1), false, false, false, "1 truncated", false, "run `clio index`"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			projects := t.TempDir()
			path := filepath.Join(projects, "-Users-x-proj", "sess-g.jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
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
			if c.content != "same" {
				if err := os.WriteFile(path, []byte(c.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if c.moved {
				projects = t.TempDir()
			}
			if c.index {
				if _, err := ing.IngestAll(ctx, projects, false); err != nil {
					t.Fatal(err)
				}
				if err := ing.PurgeMissing(ctx, projects); err != nil {
					t.Fatal(err)
				}
			}
			var messages int
			if err := d.QueryRow(`SELECT count(*) FROM messages`).Scan(&messages); err != nil || messages != 1 {
				t.Fatalf("messages=%d err=%v; want the indexed one kept", messages, err)
			}
			results := Run(d, projects, d.Path())
			if r := findResult(t, results, "source reconciliation"); r.OK != c.recOK || !strings.Contains(r.Detail, c.rec) {
				t.Errorf("reconciliation=%+v; want ok=%v with %q", r, c.recOK, c.rec)
			}
			if r := findResult(t, results, "usage diagnostics"); r.OK != c.usageOK || !strings.Contains(r.Detail, c.usage) {
				t.Errorf("usage=%+v; want ok=%v with %q", r, c.usageOK, c.usage)
			}
		})
	}
}
