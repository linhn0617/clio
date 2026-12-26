package registry

import (
	"path/filepath"
	"testing"
)

func TestIsAntigravityTranscript(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "home", "dev", "brain")
	logs := filepath.Join(root, "conv-1", ".system_generated", "logs")
	full := filepath.Join(logs, "transcript_full.jsonl")
	tests := []struct {
		name, root, path string
		want             bool
	}{
		{"exact path", root, full, true},
		{"root with trailing separator", root + string(filepath.Separator), full, true},
		{"sibling transcript.jsonl", root, filepath.Join(logs, "transcript.jsonl"), false},
		{"full chunk", root, filepath.Join(logs, "chunks", "transcript_full", "00000000.jsonl"), false},
		{"short chunk", root, filepath.Join(logs, "chunks", "transcript", "00000000.jsonl"), false},
		{"deeper", root, filepath.Join(root, "conv-1", "copy", ".system_generated", "logs", "transcript_full.jsonl"), false},
		{"shallower", root, filepath.Join(root, ".system_generated", "logs", "transcript_full.jsonl"), false},
		{"wrong directory names", root, filepath.Join(root, "conv-1", "system_generated", "logs", "transcript_full.jsonl"), false},
		{"outside the root", root, filepath.Join(string(filepath.Separator), "tmp", "conv-1", ".system_generated", "logs", "transcript_full.jsonl"), false},
		{"climbs out of the root", root, filepath.Join(root, "..", ".system_generated", "logs", "transcript_full.jsonl"), false},
		{"empty root", "", full, false},
		{"empty root, relative path", "", filepath.Join("conv-1", ".system_generated", "logs", "transcript_full.jsonl"), false},
	}
	for _, tc := range tests {
		if got := IsAntigravityTranscript(tc.root, tc.path); got != tc.want {
			t.Errorf("%s: IsAntigravityTranscript(%q, %q) = %v, want %v", tc.name, tc.root, tc.path, got, tc.want)
		}
	}
}

func TestAntigravityWatchDir(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "home", "dev", "brain")
	sg := filepath.Join(root, "conv-1", ".system_generated")
	tests := []struct {
		dir  string
		want bool
	}{
		{root, true},
		{filepath.Join(root, "conv-1"), true},
		{sg, true},
		{filepath.Join(sg, "logs"), true},
		{filepath.Join(sg, "steps"), false},
		{filepath.Join(sg, "steps", "2"), false},
		{filepath.Join(sg, "tasks"), false},
		{filepath.Join(sg, "logs", "chunks"), false},
		{filepath.Join(sg, "logs", "chunks", "transcript_full"), false},
		{filepath.Join(root, "conv-1", "scratch"), false},
		{filepath.Dir(root), false},
	}
	for _, tc := range tests {
		if got := AntigravityWatchDir(root, tc.dir); got != tc.want {
			t.Errorf("AntigravityWatchDir(%q) = %v, want %v", tc.dir, got, tc.want)
		}
	}
	if AntigravityWatchDir("", sg) {
		t.Error("an empty root must watch nothing")
	}
}
