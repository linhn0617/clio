package watcher

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/linhn0617/clio/internal/ingest"
	"github.com/linhn0617/clio/internal/registry"
)

// fakeIngester stands in for an Ingester holding the Antigravity source. It records
// the files the watcher hands over.
type fakeIngester struct {
	root string
	mu   sync.Mutex
	got  []string
}

func (f *fakeIngester) IngestFile(_ context.Context, path string, _ bool) (int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, path)
	return 0, false, nil
}
func (f *fakeIngester) IngestAll(context.Context, string, bool) (ingest.Stats, error) {
	return ingest.Stats{}, nil
}
func (f *fakeIngester) PurgeMissing(context.Context, string) error { return nil }
func (f *fakeIngester) ExtraRoots() []string                       { return []string{f.root} }
func (f *fakeIngester) WatchDir(dir string) bool {
	if rel, err := filepath.Rel(f.root, dir); err != nil || !filepath.IsLocal(rel) {
		return true
	}
	return registry.AntigravityWatchDir(f.root, dir)
}
func (f *fakeIngester) queued() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

func mkdir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// watchSignal returns a wait for w to have watched a directory. Call it before Run.
func watchSignal(t *testing.T, w *Watcher) func(dir string) {
	t.Helper()
	dirs := make(chan string, 1024)
	w.onWatch = func(dir string) {
		select {
		case dirs <- dir:
		default: // the backstop repeats them; nothing waits on a repeat
		}
	}
	seen := map[string]bool{}
	return func(dir string) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for !seen[dir] {
			select {
			case d := <-dirs:
				seen[d] = true
			case <-timeout:
				t.Fatalf("never watched %s", dir)
			}
		}
	}
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// steps and chunks are never added: not at startup, and not from a Create event.
func TestWatcherSkipsDirsThatCannotHoldATranscript(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "old", ".system_generated")
	mkdir(t, filepath.Join(old, "steps", "2"))
	mkdir(t, filepath.Join(old, "logs", "chunks", "transcript_full"))

	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer fsw.Close()
	w := &Watcher{ing: &fakeIngester{root: root}, projectsDir: t.TempDir(), log: quietLog()}
	w.watchAllRoots(fsw)

	// Created after startup.
	later := filepath.Join(root, "new", ".system_generated")
	dirty := map[string]struct{}{}
	for _, dir := range []string{
		filepath.Join(root, "new"), later,
		filepath.Join(old, "steps", "3"), filepath.Join(later, "steps"),
		filepath.Join(later, "logs"), filepath.Join(later, "logs", "chunks"),
	} {
		mkdir(t, dir)
		if filepath.Base(dir) == "3" || filepath.Base(dir) == "steps" {
			if err := os.WriteFile(filepath.Join(dir, "x.jsonl"), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		w.handleEvent(fsw, fsnotify.Event{Name: dir, Op: fsnotify.Create}, dirty)
	}
	if len(dirty) != 0 {
		t.Errorf("files below skipped directories were queued: %v", dirty)
	}

	var got []string
	for _, p := range fsw.WatchList() {
		if rel, err := filepath.Rel(root, p); err == nil && filepath.IsLocal(rel) {
			got = append(got, filepath.ToSlash(rel))
		}
	}
	slices.Sort(got)
	want := []string{".",
		"new", "new/.system_generated", "new/.system_generated/logs",
		"old", "old/.system_generated", "old/.system_generated/logs"}
	if !slices.Equal(got, want) {
		t.Errorf("watched = %q, want %q", got, want)
	}
}

// A conversation that appears while the watcher runs, its logs directory created
// after its parents, is handed to ingest well before the 60s backstop.
func TestWatcherQueuesNewConversationWithLateLogsDir(t *testing.T) {
	root := t.TempDir()
	ing := &fakeIngester{root: root}
	w := &Watcher{ing: ing, projectsDir: t.TempDir(), log: quietLog()}
	watched := watchSignal(t, w)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	watched(root)

	sg := filepath.Join(root, "conv", ".system_generated")
	mkdir(t, filepath.Dir(sg))
	watched(filepath.Dir(sg))
	mkdir(t, sg)
	watched(sg)
	logs := mkdir(t, filepath.Join(sg, "logs"))
	watched(logs)
	step := mkdir(t, filepath.Join(sg, "steps", "2")) // never watched
	ignored := filepath.Join(step, "x.jsonl")
	full := filepath.Join(logs, "transcript_full.jsonl")
	for _, p := range []string{ignored, full} {
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(ing.queued(), full) {
		if time.Now().After(deadline) {
			t.Fatalf("transcript never queued; got %v", ing.queued())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if slices.Contains(ing.queued(), ignored) {
		t.Errorf("a file below steps/ was queued: %v", ing.queued())
	}
}

// A new conversation can already hold step files by the time its Create event is
// handled. Listing it must skip the same directories watching it does.
func TestWatcherCreateEventSkipsFilesBelowSkippedDirs(t *testing.T) {
	root := t.TempDir()
	conv := filepath.Join(root, "conv")
	sg := filepath.Join(conv, ".system_generated")
	full := filepath.Join(mkdir(t, filepath.Join(sg, "logs")), "transcript_full.jsonl")
	for _, p := range []string{
		full,
		filepath.Join(mkdir(t, filepath.Join(sg, "steps", "2")), "x.jsonl"),
		filepath.Join(mkdir(t, filepath.Join(sg, "logs", "chunks")), "x.jsonl"),
	} {
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer fsw.Close()
	w := &Watcher{ing: &fakeIngester{root: root}, projectsDir: t.TempDir(), log: quietLog()}
	dirty := map[string]struct{}{}
	w.handleEvent(fsw, fsnotify.Event{Name: conv, Op: fsnotify.Create}, dirty)

	want := map[string]struct{}{full: {}}
	if !maps.Equal(dirty, want) {
		t.Errorf("queued = %v, want only %s", dirty, full)
	}
}

// A source that declares nothing keeps the recursive watch.
func TestWatcherWatchesEveryDirByDefault(t *testing.T) {
	projects := t.TempDir()
	mkdir(t, filepath.Join(projects, "p", "steps", "chunks"))
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer fsw.Close()
	w := New(ingest.New(nil, nil), projects, quietLog())
	w.watchAllRoots(fsw)
	if n := len(fsw.WatchList()); n != 4 {
		t.Errorf("watched %d dirs, want 4: %q", n, fsw.WatchList())
	}
}
