package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// slowIngester takes a fixed simulated time per ingest, on a clock the test drives.
type slowIngester struct {
	fakeIngester
	now    time.Time
	takes  map[string]time.Duration
	replay map[string]bool
}

func (s *slowIngester) IngestFile(ctx context.Context, path string, force bool) (int, bool, error) {
	_, _, err := s.fakeIngester.IngestFile(ctx, path, force)
	s.now = s.now.Add(s.takes[path])
	return 1, true, err
}

func (s *slowIngester) WholeFileReplay(path string) bool { return s.replay[path] }

func (s *slowIngester) count(path string) int {
	n := 0
	for _, p := range s.queued() {
		if p == path {
			n++
		}
	}
	return n
}

func TestSlowReplaysAreSpacedOut(t *testing.T) {
	s := &slowIngester{
		now:    time.Unix(1_000_000, 0),
		takes:  map[string]time.Duration{"slow": 2 * time.Second, "quick": 10 * time.Millisecond, "append": 2 * time.Second, "huge": 20 * time.Second},
		replay: map[string]bool{"slow": true, "quick": true, "huge": true},
	}
	w := &Watcher{ing: s, log: quietLog(), Now: func() time.Time { return s.now }}
	dirty := map[string]struct{}{}
	change := func(paths ...string) time.Duration {
		for _, p := range paths {
			dirty[p] = struct{}{}
		}
		return w.Flush(context.Background(), dirty)
	}
	count := func(path string, want int) {
		t.Helper()
		if got := s.count(path); got != want {
			t.Errorf("%s ingested %d times, want %d", path, got, want)
		}
	}
	change("slow")
	change("quick", "append")

	// Changes inside the limit: only the quick replay and the other source are read.
	s.now = s.now.Add(time.Second)
	wait := change("slow", "quick", "append")
	count("slow", 1)
	count("quick", 2)
	count("append", 2)
	if wait <= 0 || wait > replayFactor*2*time.Second {
		t.Fatalf("wait = %v, want until slow is due", wait)
	}

	// No further change: the pending read still happens once due.
	s.now = s.now.Add(wait)
	if wait = w.Flush(context.Background(), dirty); wait != 0 || len(dirty) != 0 {
		t.Errorf("wait = %v, pending %v", wait, dirty)
	}
	count("slow", 2)

	// The wait is capped.
	change("huge")
	if wait = change("huge"); wait != replayMaxWait {
		t.Errorf("wait after a 20s read = %v, want the cap %v", wait, replayMaxWait)
	}
	s.now = s.now.Add(wait)
	w.Flush(context.Background(), dirty)
	count("huge", 2)
}

// Run itself reads a deferred file once it is due, with no further event.
func TestWatcherReadsADeferredFileAfterItGoesQuiet(t *testing.T) {
	origSlow, origMax := replaySlow, replayMaxWait
	replaySlow, replayMaxWait = time.Millisecond, 1500*time.Millisecond
	t.Cleanup(func() { replaySlow, replayMaxWait = origSlow, origMax })

	root := t.TempDir()
	path := filepath.Join(root, "s.jsonl")
	s := &runIngester{fakeIngester: fakeIngester{root: t.TempDir()}}
	w := &Watcher{ing: s, projectsDir: root, log: quietLog()}
	watched := watchSignal(t, w)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	watched(root)

	write := func() {
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reads := func(want int, within time.Duration) {
		t.Helper()
		for end := time.Now().Add(within); len(s.queued()) < want && time.Now().Before(end); {
			time.Sleep(20 * time.Millisecond)
		}
		if got := len(s.queued()); got != want {
			t.Fatalf("reads = %d, want %d", got, want)
		}
	}
	write()
	reads(1, 3*time.Second)
	write()
	time.Sleep(debounceWindow + 700*time.Millisecond) // past the batch window and the first read
	if got := len(s.queued()); got != 1 {
		t.Fatalf("reads = %d inside the limit, want 1", got)
	}
	reads(2, 3*time.Second)
}

// runIngester is a replay source whose every read takes a real 300ms.
type runIngester struct{ fakeIngester }

func (r *runIngester) IngestFile(ctx context.Context, path string, force bool) (int, bool, error) {
	_, _, err := r.fakeIngester.IngestFile(ctx, path, force)
	time.Sleep(300 * time.Millisecond)
	return 1, true, err
}

func (r *runIngester) WatchDir(string) bool        { return true }
func (r *runIngester) WholeFileReplay(string) bool { return true }
