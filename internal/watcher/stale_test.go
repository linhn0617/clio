package watcher

import (
	"context"
	"testing"
	"time"
)

// staleIngester reads in two seconds of the test clock and reports what it is told.
type staleIngester struct {
	fakeIngester
	now           time.Time
	stale, replay bool
	reads, plain  int
}

func (s *staleIngester) read() { s.now = s.now.Add(2 * time.Second); s.reads++ }
func (s *staleIngester) IngestFile(context.Context, string, bool) (int, bool, error) {
	s.read()
	s.plain++
	return 0, false, nil
}
func (s *staleIngester) IngestFileStale(context.Context, string) (bool, error) {
	s.read()
	return s.stale, nil
}
func (s *staleIngester) WholeFileReplay(string) bool { return s.replay }

func TestWatcherRetriesStaleReplaysAFewTimes(t *testing.T) {
	s := &staleIngester{now: time.Unix(1000, 0), stale: true, replay: true}
	w := &Watcher{ing: s, log: quietLog(), Now: func() time.Time { return s.now }}
	dirty := map[string]struct{}{"a": {}}
	flush := func() time.Duration {
		t.Helper()
		wait := w.Flush(context.Background(), dirty)
		s.now = s.now.Add(wait)
		return wait
	}
	paced := replayFactor * 2 * time.Second
	for round := range 2 {
		for i := range replayStaleRetries {
			if wait := flush(); wait != debounceWindow {
				t.Fatalf("round %d, stale read %d: wait %v, want %v", round, i+1, wait, debounceWindow)
			}
		}
		if wait := flush(); wait != paced {
			t.Fatalf("round %d: wait after the retries %v, want the usual %v", round, wait, paced)
		}
		if len(dirty) != 1 {
			t.Fatal("the unread file was forgotten")
		}
		s.stale = false
		if wait := flush(); wait != 0 || len(dirty) != 0 {
			t.Fatalf("a good read left wait %v, dirty %v", wait, dirty)
		}
		// A good read starts the count again.
		s.stale, dirty["a"] = true, struct{}{}
		s.now = s.now.Add(time.Hour)
	}
}

// A source that appends is read through IngestFile as before.
func TestWatcherStaleRetryLeavesOtherSourcesAlone(t *testing.T) {
	s := &staleIngester{now: time.Unix(1000, 0), stale: true}
	w := &Watcher{ing: s, log: quietLog(), Now: func() time.Time { return s.now }}
	dirty := map[string]struct{}{"a": {}}
	if wait := w.Flush(context.Background(), dirty); wait != 0 || len(dirty) != 0 || s.plain != 1 || s.reads != 1 {
		t.Errorf("wait %v, dirty %v, plain reads %d of %d", wait, dirty, s.plain, s.reads)
	}
}
