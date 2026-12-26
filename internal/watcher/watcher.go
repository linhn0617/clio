// Package watcher live-ingests Claude Code session files while the MCP server
// runs. fsnotify is not recursive, so subdirectories are watched explicitly and
// new project directories are picked up via Create events; a periodic full walk
// backstops any dropped events.
package watcher

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/linhn0617/clio/internal/ingest"
)

// debounceWindow is really a batch window: ingest fires 500ms after the
// FIRST dirty event, not 500ms after the last one (no trailing-edge reset).
// A sustained burst is handled as successive 500ms batches, with the 60s
// backstop sweep as the safety net.
const debounceWindow = 500 * time.Millisecond

// A source that replays the whole file on every change costs more the longer the
// session is. Once one read takes replaySlow or more, the next of that file waits
// replayFactor times as long as that read took, at most replayMaxWait (design.md
// §4). Vars so tests can shorten them.
var (
	replaySlow         = 250 * time.Millisecond
	replayFactor       = time.Duration(5)
	replayMaxWait      = 30 * time.Second
	replayStaleRetries = 3
)

// backstopPeriod is a var so tests can shorten the reconcile/purge interval.
var backstopPeriod = 60 * time.Second

// ingester is the part of *ingest.Ingester the watcher uses; an interface so tests
// can observe what gets queued for a source that limits its watched directories.
type ingester interface {
	IngestFile(ctx context.Context, path string, force bool) (int, bool, error)
	IngestAll(ctx context.Context, projectsDir string, force bool) (ingest.Stats, error)
	PurgeMissing(ctx context.Context, projectsDir string) error
	ExtraRoots() []string
	WatchDir(dir string) bool
}

// replayer is implemented by an ingester that can tell which files are read again
// from the start on every change.
type replayer interface {
	WholeFileReplay(path string) bool
}

// Watcher watches projectsDir and incrementally ingests changes.
type Watcher struct {
	ing         ingester
	projectsDir string
	log         *slog.Logger
	// BackstopGuard, if set, is consulted before each backstop walk. It returns a
	// release func to run when the walk is done, or nil to skip this round (another
	// full walk is in flight). Lets the caller keep the walk off an Ingester that a
	// startup or read catch-up is already using.
	BackstopGuard func() (release func())
	// Now is the clock the replay limit reads; nil means time.Now.
	Now func() time.Time
	// notBefore holds when each slowly replayed file may be read again.
	notBefore map[string]time.Time
	// staleReads counts each file's replays in a row that indexed nothing.
	staleReads map[string]int
	// onWatch, if set, is told of each directory once it is watched. Tests wait on it.
	onWatch func(dir string)
}

// staleReporter is implemented by an ingester that says when a read was given up
// because the file changed under it.
type staleReporter interface {
	IngestFileStale(ctx context.Context, path string) (stale bool, err error)
}

// staleReadMsg is logged for a replay that indexed nothing; the measurements count it.
const staleReadMsg = "replay given up: the file changed while it was read"

// pendingChecker is implemented by an ingester that can tell whether a file is new
// or changed, so that Run can queue what arrived before its watches existed.
type pendingChecker interface {
	Pending(path string) bool
}

// New creates a Watcher.
func New(ing *ingest.Ingester, projectsDir string, log *slog.Logger) *Watcher {
	return &Watcher{ing: ing, projectsDir: projectsDir, log: log}
}

// Run watches until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fsw.Close()

	dirty := map[string]struct{}{}
	var debounce, deferred <-chan time.Time
	// Only the first walk queues files: what changes later raises an event, and the
	// backstop reads whatever those miss.
	var queue func(string)
	if pc, ok := w.ing.(pendingChecker); ok {
		queue = func(path string) {
			if strings.HasSuffix(path, ".jsonl") && pc.Pending(path) {
				dirty[path] = struct{}{}
			}
		}
	}
	w.walkRoots(fsw, queue)
	if len(dirty) > 0 {
		debounce = time.After(debounceWindow)
	}
	flush := func() {
		deferred = nil
		if wait := w.Flush(ctx, dirty); wait > 0 {
			deferred = time.After(wait)
		}
	}
	backstop := time.NewTicker(backstopPeriod)
	defer backstop.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil

		case ev, ok := <-fsw.Events:
			if !ok {
				return nil
			}
			w.handleEvent(fsw, ev, dirty)
			if len(dirty) > 0 && debounce == nil {
				debounce = time.After(debounceWindow)
			}

		case <-debounce:
			debounce = nil
			flush()

		case <-deferred:
			flush()

		case err, ok := <-fsw.Errors:
			if !ok {
				return nil
			}
			w.log.Warn("watcher error", "err", err)

		case <-backstop.C:
			// Recover any events fsnotify dropped, and pick up new dirs.
			w.watchAllRoots(fsw)
			w.backstop(ctx)
		}
	}
}

// Flush ingests the dirty files and removes them from the set. A slowly replayed
// file that is not due yet stays in it, and the returned duration says when to
// call again (0: nothing is waiting). Such a file is read once it is due whether
// or not it changed again, so the index ends up complete. IngestAll is not
// limited, and at shutdown the next start's catch-up reads what was waiting.
func (w *Watcher) Flush(ctx context.Context, dirty map[string]struct{}) time.Duration {
	now := time.Now
	if w.Now != nil {
		now = w.Now
	}
	rp, _ := w.ing.(replayer)
	sr, _ := w.ing.(staleReporter)
	for path := range dirty {
		if ctx.Err() != nil {
			return 0
		}
		start := now()
		if start.Before(w.notBefore[path]) {
			continue
		}
		replays := rp != nil && rp.WholeFileReplay(path)
		var stale bool
		var err error
		if replays && sr != nil {
			stale, err = sr.IngestFileStale(ctx, path)
		} else {
			_, _, err = w.ing.IngestFile(ctx, path, false)
		}
		if err != nil {
			w.log.Warn("watch ingest failed", "file", path, "err", err)
		}
		if !stale {
			delete(dirty, path)
			delete(w.staleReads, path)
		}
		if !replays {
			continue
		}
		end := now()
		var pause time.Duration
		if took := end.Sub(start); took >= replaySlow {
			pause = min(replayFactor*took, replayMaxWait)
		}
		if stale {
			// Nothing was indexed, so the file stays and is tried again soon. A file
			// written all the time would keep this up, so after a few tries it is
			// paced like any other.
			if w.staleReads == nil {
				w.staleReads = map[string]int{}
			}
			w.staleReads[path]++
			w.log.Debug(staleReadMsg, "file", path, "in_a_row", w.staleReads[path])
			if w.staleReads[path] <= replayStaleRetries || pause == 0 {
				pause = debounceWindow
			}
		}
		if pause > 0 {
			if w.notBefore == nil {
				w.notBefore = map[string]time.Time{}
			}
			w.notBefore[path] = end.Add(pause)
		} else {
			delete(w.notBefore, path)
		}
	}
	var wait time.Duration
	at := now()
	for path := range dirty {
		// Already due (a later file in this pass took the time) still needs a call.
		d := max(w.notBefore[path].Sub(at), time.Millisecond)
		if wait == 0 || d < wait {
			wait = d
		}
	}
	return wait
}

func (w *Watcher) backstop(ctx context.Context) {
	if w.BackstopGuard != nil {
		release := w.BackstopGuard()
		if release == nil {
			return // another walk is running; the next tick retries
		}
		defer release()
	}
	if _, err := w.ing.IngestAll(ctx, w.projectsDir, false); err != nil && ctx.Err() == nil {
		w.log.Warn("backstop ingest failed", "err", err)
	}
	if err := w.ing.PurgeMissing(ctx, w.projectsDir); err != nil && ctx.Err() == nil {
		w.log.Warn("backstop purge failed", "err", err)
	}
}

func (w *Watcher) handleEvent(fsw *fsnotify.Watcher, ev fsnotify.Event, dirty map[string]struct{}) {
	if ev.Op&(fsnotify.Create|fsnotify.Write) != 0 {
		fi, err := os.Stat(ev.Name)
		if err == nil && fi.IsDir() {
			// New project directory: watch it and ingest anything already inside.
			if !w.ing.WatchDir(ev.Name) {
				return
			}
			w.addDirsRecursive(fsw, ev.Name)
			if files, err := ingest.WalkSessionFiles(ev.Name, w.log); err == nil {
				for _, f := range files {
					dirty[f] = struct{}{}
				}
			}
			return
		}
		if strings.HasSuffix(ev.Name, ".jsonl") {
			dirty[ev.Name] = struct{}{}
		}
	}
}

// watchAllRoots watches the Claude Code projects dir plus every registered source's
// extra root (e.g. ~/.codex/sessions), so new sessions in any source are live-ingested.
func (w *Watcher) watchAllRoots(fsw *fsnotify.Watcher) { w.walkRoots(fsw, nil) }

// walkRoots is watchAllRoots that also offers each file in a watched directory to
// file, if set. A directory is watched before it is listed, so a file is either
// offered or raises an event.
func (w *Watcher) walkRoots(fsw *fsnotify.Watcher, file func(string)) {
	w.walkDirs(fsw, w.projectsDir, file)
	for _, r := range w.ing.ExtraRoots() {
		w.walkDirs(fsw, r, file)
	}
}

func (w *Watcher) addDirsRecursive(fsw *fsnotify.Watcher, root string) {
	w.walkDirs(fsw, root, nil)
}

func (w *Watcher) walkDirs(fsw *fsnotify.Watcher, root string, file func(string)) {
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if !w.ing.WatchDir(path) {
				return filepath.SkipDir
			}
			// fsnotify dedupes repeated Add calls, so re-adding is safe.
			if addErr := fsw.Add(path); addErr != nil {
				w.log.Warn("watch add failed", "dir", path, "err", addErr)
			} else if w.onWatch != nil {
				w.onWatch(path)
			}
		} else if file != nil {
			file(path)
		}
		return nil
	})
}
