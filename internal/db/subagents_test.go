package db

import (
	"slices"
	"testing"
)

func TestSubagentParents(t *testing.T) {
	for path, want := range map[string][]string{
		"/h/p/A.jsonl":                                 nil,
		"/h/p/A/subagents/agent-1.jsonl":               {"A"},
		"/h/p/A/subagents/workflows/w/agent-1.jsonl":   {"A"},
		"/h/p/A/subagents/B/subagents/agent-1.jsonl":   {"A", "B"},
		`C:\h\p\A\subagents\workflows\w\agent-1.jsonl`: {"A"},
		`C:\h\p\A\subagents\agent-1.jsonl`:             {"A"},
		"/h/subagents.jsonl":                           nil,
	} {
		if got := SubagentParents(path); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}
