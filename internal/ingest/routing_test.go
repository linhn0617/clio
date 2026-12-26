package ingest

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A .jsonl below another source's root that no adapter owns must not fall through
// to the claude-code fallback, through either entry point.
func TestFallbackNeverClaimsAnotherSourcesRoot(t *testing.T) {
	const line = `{"type":"user","timestamp":"2026-05-01T10:00:00Z","sessionId":"stray","message":{"role":"user","content":"stray"}}` + "\n"
	for _, entry := range []string{"IngestAll", "IngestFile"} {
		t.Run(entry, func(t *testing.T) {
			database := openTestDB(t)
			ing := New(database, nil)
			root := t.TempDir()
			ing.AddSource(codexSource{root: root})
			stray := filepath.Join(root, "2026", "stray.jsonl")
			if err := os.MkdirAll(filepath.Dir(stray), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(stray, []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			var err error
			if entry == "IngestAll" {
				_, err = ing.IngestAll(context.Background(), t.TempDir(), false)
			} else {
				_, _, err = ing.IngestFile(context.Background(), stray, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"sessions", "ingest_state"} {
				var n int
				if err := database.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if n != 0 {
					t.Errorf("%s rows = %d, want 0", table, n)
				}
			}
		})
	}
}

func TestWatchDirAsksTheSourceOwningTheRoot(t *testing.T) {
	root, codexRoot := t.TempDir(), t.TempDir()
	ing := New(openTestDB(t), nil)
	ing.AddSource(codexSource{root: codexRoot})
	ing.AddSource(antigravitySource{root: root})
	sg := filepath.Join(root, "conv", ".system_generated")
	for dir, want := range map[string]bool{
		root:                                true,
		filepath.Join(sg, "logs"):           true,
		filepath.Join(sg, "steps"):          false,
		filepath.Join(sg, "steps", "3"):     false,
		filepath.Join(sg, "logs", "chunks"): false,
		// Sources that declare nothing are watched as before.
		filepath.Join(codexRoot, "2026", "05", "steps"): true,
		filepath.Join(t.TempDir(), "p", "subagents"):    true,
	} {
		if got := ing.WatchDir(dir); got != want {
			t.Errorf("WatchDir(%q) = %v, want %v", dir, got, want)
		}
	}
}

// One root being a string prefix of another must not make it hold the other's
// files.
func TestRoutingWithRootsSharingAPrefix(t *testing.T) {
	base := t.TempDir()
	short, long := filepath.Join(base, "b"), filepath.Join(base, "bc")
	ing := New(openTestDB(t), nil)
	ing.AddSource(codexSource{root: short})
	ing.AddSource(antigravitySource{root: long})
	for path, want := range map[string]string{
		filepath.Join(short, "rollout-1.jsonl"):                                           "codex",
		filepath.Join(short, "stray.jsonl"):                                               "",
		filepath.Join(long, "conv", ".system_generated", "logs", "transcript_full.jsonl"): "antigravity",
		filepath.Join(long, "rollout-1.jsonl"):                                            "",
		filepath.Join(base, "bcd", "x.jsonl"):                                             "claude-code",
	} {
		got := ""
		if s := ing.sourceFor(path); s != nil {
			got = s.Name()
		}
		if got != want {
			t.Errorf("sourceFor(%s) = %q, want %q", path, got, want)
		}
	}
}
