package registry

import (
	"path/filepath"
	"strings"
)

// The Antigravity CLI layout below its brain root:
//
//	<conversation_id>/.system_generated/logs/transcript_full.jsonl
//
// Everything else in a conversation directory (transcript.jsonl, logs/chunks,
// steps, ...) repeats or supplements that file and is not a transcript.
const (
	antigravitySystemDir  = ".system_generated"
	antigravityLogsDir    = "logs"
	antigravityTranscript = "transcript_full.jsonl"
)

// IsAntigravityTranscript reports whether path is exactly a conversation's
// transcript below the brain root. A suffix match is not enough: it would also
// accept a copy the agent wrote elsewhere under the root.
func IsAntigravityTranscript(root, path string) bool {
	p := partsBelow(root, path)
	return len(p) == 4 && p[1] == antigravitySystemDir && p[2] == antigravityLogsDir && p[3] == antigravityTranscript
}

// AntigravityWatchDir reports whether dir can lead to a transcript: the brain
// root, a conversation directory, its .system_generated directory or that
// directory's logs. agy can create one directory per step, and on macOS every
// watched directory and file in it holds a file descriptor.
func AntigravityWatchDir(root, dir string) bool {
	if root != "" && filepath.Clean(dir) == filepath.Clean(root) {
		return true
	}
	p := partsBelow(root, dir)
	switch len(p) {
	case 1:
		return true
	case 2:
		return p[1] == antigravitySystemDir
	case 3:
		return p[1] == antigravitySystemDir && p[2] == antigravityLogsDir
	}
	return false
}

// partsBelow splits path into its components below root, or returns nil when root
// is empty or path is not strictly inside it.
func partsBelow(root, path string) []string {
	if root == "" {
		return nil
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil
	}
	return strings.Split(rel, string(filepath.Separator))
}
