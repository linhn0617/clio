package registry

import (
	"path/filepath"
	"strings"
)

// IsCodexTranscript reports whether path is a rollout file below the Codex
// sessions root. The ingest adapter and doctor share it.
func IsCodexTranscript(root, path string) bool {
	base := filepath.Base(path)
	return strings.HasPrefix(base, "rollout-") && strings.HasSuffix(base, ".jsonl") && partsBelow(root, path) != nil
}

// CodexCompressed returns the rollout that path is Codex's compressed form of
// (rollout-*.jsonl.zst below the sessions root), or "". Codex's temporary files have
// other names.
func CodexCompressed(root, path string) string {
	plain, ok := strings.CutSuffix(path, ".zst")
	if !ok || !IsCodexTranscript(root, plain) {
		return ""
	}
	return plain
}

// Ignored reports whether path lies below a source's root without being one of
// that source's transcripts: no source indexes it. A row may still track it,
// written by an earlier clio that read it as a Claude Code session.
func Ignored(roots []RootStatus, path string) bool {
	for _, r := range roots {
		if r.IsTranscript != nil && partsBelow(r.Dir, path) != nil && !r.IsTranscript(r.Dir, path) {
			return true
		}
	}
	return false
}
