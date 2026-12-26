package ingest_test

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/ingest"
	"github.com/linhn0617/clio/internal/watcher"
)

// A replay given up because the transcript grew while it was read has indexed
// nothing: the watcher keeps the file and comes back soon.
func TestAntigravityStaleReplayIsRetriedSoon(t *testing.T) {
	database, _, _, root, projects := agyExternalSetup(t)
	path := filepath.Join(root, "conv", ".system_generated", "logs", "transcript_full.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	step := func(n string) string { return strings.Replace(agyExternalStep, "%STEP%", n, 1) }
	if err := os.WriteFile(path, []byte(step("0")), 0o600); err != nil {
		t.Fatal(err)
	}
	summaries, err := sql.Open("sqlite", filepath.Join(filepath.Dir(root), "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := summaries.Exec(`CREATE TABLE conversation_summaries (conversation_id text PRIMARY KEY, title text, workspace_uris text)`); err != nil {
		t.Fatal(err)
	}
	summaries.Close()

	ing := ingest.New(database, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ing.AddSource(ingest.AntigravitySourceHookForTest(root, func() {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(step("1")); err != nil {
			t.Fatal(err)
		}
	}))
	w := watcher.New(ing, projects, slog.New(slog.DiscardHandler))
	dirty := map[string]struct{}{path: {}}
	wait := w.Flush(context.Background(), dirty)
	if _, ok := dirty[path]; !ok || wait <= 0 || wait > time.Second {
		t.Errorf("after a stale replay: still dirty %v, wait %v; want a short retry", ok, wait)
	}
}
