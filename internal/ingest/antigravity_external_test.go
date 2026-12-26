package ingest_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/doctor"
	"github.com/linhn0617/clio/internal/ingest"
	"github.com/linhn0617/clio/internal/watcher"
)

func agyExternalSetup(t *testing.T) (database *db.DB, dbPath string, ing *ingest.Ingester, root, projects string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	dir := t.TempDir()
	dbPath = filepath.Join(dir, "x.sqlite")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	root, projects = filepath.Join(dir, "brain"), filepath.Join(dir, "projects")
	for _, d := range []string{root, projects} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ing = ingest.New(database, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ing.AddSource(ingest.AntigravitySourceForTest(root))
	return database, dbPath, ing, root, projects
}

const agyExternalStep = `{"step_index":%STEP%,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"<USER_REQUEST>\nhello\n</USER_REQUEST>"}` + "\n"

// doctor keeps reporting a transcript that was refused for losing its beginning.
func TestAntigravityLostBeginningIsReportedByDoctor(t *testing.T) {
	database, dbPath, ing, root, projects := agyExternalSetup(t)
	path := filepath.Join(root, "conv", ".system_generated", "logs", "transcript_full.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	line := func(step string) []byte {
		return []byte(replaceStep(agyExternalStep, step))
	}
	ingestAndCheck := func(content []byte) doctor.Result {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ing.IngestAll(context.Background(), projects, false); err != nil {
			t.Fatal(err)
		}
		for _, r := range doctor.Run(database, projects, dbPath) {
			if r.Name == "source reconciliation" {
				return r
			}
		}
		t.Fatal("no source reconciliation result")
		return doctor.Result{}
	}
	if r := ingestAndCheck(append(line("0"), line("1")...)); !r.OK {
		t.Fatalf("after a good ingest: %+v", r)
	}
	if r := ingestAndCheck(line("40")); r.OK {
		t.Fatalf("a refused transcript must stay reported: %+v", r)
	}
}

// The watcher with a real Ingester ingests a conversation that appears while it
// runs, long before the 60s backstop.
func TestAntigravityNewConversationIsLiveIngested(t *testing.T) {
	database, _, ing, root, projects := agyExternalSetup(t)
	w := watcher.New(ing, projects, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	pause := func() { time.Sleep(150 * time.Millisecond) }
	pause()

	dir := filepath.Join(root, "conv")
	for _, part := range []string{"", ".system_generated", "logs"} {
		dir = filepath.Join(dir, part)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		pause()
	}
	if err := os.WriteFile(filepath.Join(dir, "transcript_full.jsonl"), []byte(replaceStep(agyExternalStep, "0")), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		if err := database.QueryRow(`SELECT count(*) FROM sessions WHERE uuid='conv' AND source='antigravity'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("new conversation was not ingested")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func replaceStep(s, step string) string { return strings.Replace(s, "%STEP%", step, 1) }
