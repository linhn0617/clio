package ingest

import (
	"io"
	"os"
	"strings"

	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/model"
)

// Source is a pluggable ingestion adapter for one agent tool's transcripts. It owns
// file ownership, the canonical session id, the extra roots to walk, and the
// whole-file parse + session-metadata aggregation. The incremental/commit/FTS/redact
// machinery is shared and format-agnostic. Exactly one source owns any discovered
// file; the claude-code source is the fallback, consulted last.
type Source interface {
	Name() string
	Owns(path string) bool
	SessionIDFromPath(path string) string
	// Roots returns extra directories this source contributes to a full scan, beyond
	// the Claude Code projects dir passed to IngestAll. The claude-code source returns
	// none (it is walked via that projects dir).
	Roots() ([]string, error)
	// ParseFile parses one source file region into a session and its messages. It owns
	// the per-line parse and metadata aggregation for its format.
	ParseFile(ing *Ingester, f *os.File, startOffset int64, startSeq int, path string) (parseResult, error)
	// WholeFileReplay reports whether this source's files must be reconstructed by a
	// full replay from offset 0 rather than resumed from a stored byte offset (e.g. an
	// op-log format where a later record can overwrite earlier state). Claude Code and
	// Codex are true append-only event streams and return false. Antigravity returns
	// true: that agy only ever appends to a transcript has been seen but not established.
	WholeFileReplay() bool
}

// parseResult is one source file parsed into a session and its messages.
type parseResult struct {
	Session  model.Session
	Messages []model.Message
	ClioIDs  []string // clio MCP tool_use ids to exclude from the index (claude-code only)
	Consumed int64
	Unparsed int64
	// Usage is this pass's token-usage extraction (nil = source produced none;
	// treated as a no-op). Populated by every built-in source; a usage failure
	// never fails the parse — text indexing is the product, usage an enrichment.
	Usage *usageResult
	// HeadMark, from a whole-file-replay source, is stored as the file's head
	// fingerprint instead of the hash, which only incremental resume reads.
	HeadMark string
}

// claudeCodeSource ingests Claude Code transcripts (~/.claude/projects/**/*.jsonl,
// including subagent transcripts). It is the default/fallback source: its parse logic
// is the existing streamParse, unchanged.
type claudeCodeSource struct{}

func (claudeCodeSource) Name() string { return model.SourceClaudeCode }

// Owns matches any .jsonl path; the claude-code source is the fallback, so more
// specific sources (e.g. codex) are consulted first by sourceFor.
func (claudeCodeSource) Owns(path string) bool { return strings.HasSuffix(path, ".jsonl") }

func (claudeCodeSource) SessionIDFromPath(path string) string { return sessionUUIDFromPath(path) }

func (claudeCodeSource) Roots() ([]string, error) { return nil, nil }

func (claudeCodeSource) WholeFileReplay() bool { return false }

func (claudeCodeSource) ParseFile(ing *Ingester, f *os.File, startOffset int64, startSeq int, path string) (parseResult, error) {
	parser := NewParser(startSeq)
	if excluded, err := ing.loadExcludedToolUses(); err != nil {
		ing.log.Warn("load excluded tool uses failed", "err", err)
	} else {
		parser.Seed(excluded)
	}
	if startOffset > 0 { // a whole-file parse sees the queued messages itself
		if err := ing.seedQueued(parser, sessionUUIDFromPath(path)); err != nil {
			return parseResult{}, err
		}
		if err := parser.settleQueued(io.NewSectionReader(f, 0, startOffset)); err != nil {
			return parseResult{}, err
		}
	}
	msgs, sess, consumed, unparsed, err := ing.streamParse(f, startOffset, parser, path)
	if err != nil {
		return parseResult{}, err
	}
	// Usage pass over the committed complete-line watermark [0, startOffset+consumed).
	// Whole-file by design: the messages table is a filtered subset (clio-MCP
	// tool-use events are dropped yet still carry usage), so the original file is
	// the only complete state. Runs here — outside the write transaction.
	// No tail shortcut: literal last-wins means even a usage-less tail line can
	// change the aggregate (it tombstones an earlier same-uuid entry), so every
	// touch rescans. Cost is bounded by the tail-ingest gate.
	usage := scanClaudeUsage(f, startOffset+consumed, path, ing.log)
	usage.Rows = fillSessionUUID(usage.Rows, sess.UUID)
	return parseResult{Session: sess, Messages: msgs, ClioIDs: parser.ClioToolUseIDs(), Consumed: consumed, Unparsed: unparsed, Usage: usage}, nil
}

// pathUnderAny reports whether path lies within any of roots.
func pathUnderAny(path string, roots []string) bool {
	for _, r := range roots {
		if pathUnder(path, r) {
			return true
		}
	}
	return false
}

// sourceFor returns the registered source that owns path (more specific sources first;
// the claude-code fallback owns any remaining .jsonl outside their roots), or nil when
// none does. A file another source's root holds but that source does not own is not
// a Claude Code transcript.
func (ing *Ingester) sourceFor(path string) Source {
	inOtherRoot := false
	for _, s := range ing.sources {
		if _, fallback := s.(claudeCodeSource); fallback && inOtherRoot {
			continue
		}
		if s.Owns(path) {
			return s
		}
		if !inOtherRoot {
			_, inOtherRoot = rootHolding(s, path)
		}
	}
	return nil
}

// rootHolding returns the root of s that path lies within. An unavailable root
// holds nothing.
func rootHolding(s Source, path string) (string, bool) {
	roots, err := s.Roots()
	if err != nil {
		return "", false
	}
	for _, r := range roots {
		if r != "" && pathUnder(path, r) {
			return r, true
		}
	}
	return "", false
}

// extraRoots is the union of registered sources' extra roots, for IngestAll and
// PurgeMissing to span every source. A source whose root is unavailable is skipped
// (logged), never treated as an error.
func (ing *Ingester) extraRoots() []string {
	var out []string
	for _, s := range ing.sources {
		roots, err := s.Roots()
		if err != nil {
			ing.log.Warn("source roots unavailable", "source", s.Name(), "err", err)
			continue
		}
		out = append(out, roots...)
	}
	return out
}

// ExtraRoots returns the registered sources' extra roots (beyond the Claude Code
// projects dir), so the watcher can live-watch every source.
func (ing *Ingester) ExtraRoots() []string { return ing.extraRoots() }

// passSource is implemented by a source that keeps state for the length of one
// ingest pass. startPass returns the source to use in the pass, and the function
// that ends it.
type passSource interface {
	Source
	startPass(ing *Ingester) (Source, func())
}

// passSweeper is implemented by a pass-scoped source that may have left files behind
// in an earlier run. IngestAll calls it as the pass starts.
type passSweeper interface {
	sweepLeftovers()
}

// projectBackfiller is implemented by a source whose project paths can appear after
// a session was indexed. IngestAll calls it once, after the files.
type projectBackfiller interface {
	backfillProjects(ing *Ingester) error
}

// WholeFileReplay reports whether path's source reads the whole file again on every
// change, which the watcher limits for large files.
func (ing *Ingester) WholeFileReplay(path string) bool {
	s := ing.sourceFor(path)
	return s != nil && s.WholeFileReplay()
}

// Pending reports whether path is a transcript a source owns that is not indexed
// yet or has changed since, which is what an ingest of it would read.
func (ing *Ingester) Pending(path string) bool {
	if ing.sourceFor(path) == nil {
		return false
	}
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	prior, err := ing.loadState(path)
	return err != nil || classifyChange(prior, fi.Size(), fi.ModTime().UnixNano()) != changeSkip
}

// ingestPass holds the pass-scoped sources by name.
type ingestPass map[string]Source

func (ing *Ingester) startPass() (ingestPass, func()) {
	pass := ingestPass{}
	var ends []func()
	for _, s := range ing.sources {
		if p, ok := s.(passSource); ok {
			scoped, end := p.startPass(ing)
			pass[s.Name()] = scoped
			ends = append(ends, end)
		}
	}
	return pass, func() {
		for _, end := range ends {
			end()
		}
	}
}

// watchLimiter is implemented by a Source whose root holds directories that can never
// lead to a transcript, so that the watcher does not spend file descriptors on them.
type watchLimiter interface {
	// WatchDir reports whether dir, which lies within root, can lead to a transcript.
	WatchDir(root, dir string) bool
}

// WatchDir reports whether the watcher should watch dir. Every directory is watched
// unless it lies within the root of a source that says otherwise.
func (ing *Ingester) WatchDir(dir string) bool {
	for _, s := range ing.sources {
		if l, ok := s.(watchLimiter); ok {
			if root, held := rootHolding(s, dir); held {
				return l.WatchDir(root, dir)
			}
		}
	}
	return true
}

// addCodexSource registers the Codex CLI source rooted at ~/.codex/sessions, but only
// when that directory exists. Codex not being installed is not an error: the source is
// simply not registered, so nothing is walked, watched, or purged for it. Unexported:
// production callers get this via NewWithBuiltinSources; tests inject a codexSource
// with a controlled root directly via AddSource, so a second, real-environment
// registration here would risk pulling in the host's actual ~/.codex/sessions.
func (ing *Ingester) addCodexSource() {
	root, err := config.CodexSessionsDir()
	if err != nil {
		ing.log.Warn("codex sessions dir unavailable", "err", err)
		return
	}
	if fi, statErr := os.Stat(root); statErr != nil || !fi.IsDir() {
		return
	}
	ing.AddSource(codexSource{root: root})
}

// addAntigravitySource registers the Antigravity CLI source rooted at
// ~/.gemini/antigravity-cli/brain, on the same terms as addCodexSource: a missing
// directory means the source is not registered, silently.
func (ing *Ingester) addAntigravitySource() {
	root, err := config.AntigravityBrainDir()
	if err != nil {
		ing.log.Warn("antigravity brain dir unavailable", "err", err)
		return
	}
	if fi, statErr := os.Stat(root); statErr != nil || !fi.IsDir() {
		return
	}
	ing.AddSource(antigravitySource{root: root})
}

// SessionIDFromPath returns the id of the session a transcript's path names, or "".
func (ing *Ingester) SessionIDFromPath(path string) string {
	if src := ing.sourceFor(path); src != nil {
		return src.SessionIDFromPath(path)
	}
	return ""
}
