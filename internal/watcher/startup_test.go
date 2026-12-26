package watcher

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/ingest"
)

// recording is a real Ingester that notes what the watcher hands it.
type recording struct {
	*ingest.Ingester
	mu  sync.Mutex
	got []string
}

func (r *recording) IngestFile(ctx context.Context, path string, force bool) (int, bool, error) {
	n, ok, err := r.Ingester.IngestFile(ctx, path, force)
	r.mu.Lock()
	r.got = append(r.got, path)
	r.mu.Unlock()
	return n, ok, err
}

func (r *recording) handed() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	got := slices.Clone(r.got)
	slices.Sort(got)
	return got
}

// What appears between the startup catch-up and the watches is queued when the
// watcher starts, not left to the backstop. Indexed, unchanged files are not.
func TestWatcherQueuesWhatArrivedBeforeItsWatches(t *testing.T) {
	orig := backstopPeriod
	backstopPeriod = 200 * time.Millisecond
	t.Cleanup(func() { backstopPeriod = orig })

	projects := t.TempDir()
	dir := mkdir(t, filepath.Join(projects, "-Users-x-p"))
	put := func(name, content string) string {
		path := filepath.Join(dir, name+".jsonl")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(line(name, content) + "\n"); err != nil {
			t.Fatal(err)
		}
		return path
	}
	put("same", "one")
	grown := put("grown", "one")

	d, err := db.Open(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r := &recording{Ingester: ingest.New(d, quietLog())}
	if _, err := r.IngestAll(context.Background(), projects, false); err != nil {
		t.Fatal(err)
	}
	put("grown", "two")
	added := put("added", "one")

	w := &Watcher{ing: r, projectsDir: projects, log: quietLog()}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	want := []string{added, grown}
	for end := time.Now().Add(5 * time.Second); len(r.handed()) < len(want) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(3 * backstopPeriod) // later walks queue nothing
	if got := r.handed(); !slices.Equal(got, want) {
		t.Errorf("handed to ingest: %v, want %v", got, want)
	}
}

// pendingFake calls every file pending, to show which files the first walk offers.
type pendingFake struct{ fakeIngester }

func (*pendingFake) Pending(string) bool { return true }

func TestWatcherStartupWalkSkipsDirsThatCannotHoldATranscript(t *testing.T) {
	root := t.TempDir()
	sg := filepath.Join(root, "conv", ".system_generated")
	var files []string
	for _, rel := range []string{"logs/transcript_full.jsonl", "steps/2/x.jsonl", "logs/chunks/transcript_full/y.jsonl"} {
		p := filepath.Join(sg, filepath.FromSlash(rel))
		mkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, p)
	}
	ing := &pendingFake{fakeIngester{root: root}}
	w := &Watcher{ing: ing, projectsDir: t.TempDir(), log: quietLog()}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for end := time.Now().Add(5 * time.Second); len(ing.queued()) == 0 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if got := ing.queued(); !slices.Equal(got, files[:1]) {
		t.Errorf("queued %v, want only %v", got, files[:1])
	}
}
