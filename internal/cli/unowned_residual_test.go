package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/sessions"
)

// An earlier clio indexed stray files under the Codex root as Claude sessions. No
// source reads them any more, so they can neither be restored nor safely pruned.
func TestUnownedFilesAreNotPrunedOrCountedAsResiduals(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, ".codex", "sessions")
	stray := filepath.Join(root, "stray.jsonl")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stray, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(t.TempDir(), "x.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, q := range []string{
		`INSERT INTO sessions(uuid, source_file, source) VALUES ('stray', '` + stray + `', 'claude-code')`,
		`INSERT INTO messages(session_uuid, seq, role, content, raw_json) VALUES ('stray', 0, 'user', 'x', '')`,
	} {
		if _, err := database.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	var errOut bytes.Buffer
	if err := checkPrunedResiduals(context.Background(), database, &errOut, nil, 0); err != nil {
		t.Errorf("a stray file fails the full reindex: %v", err)
	}
	fi, err := os.Stat(stray)
	if err != nil {
		t.Fatal(err)
	}
	c := sessions.PruneCandidate{UUID: "stray", SourceFile: stray, LastSize: fi.Size(), LastOffset: fi.Size(), LastMtime: fi.ModTime().UnixNano()}
	if got := classifyPrunable(c, []string{root}, nil); got != "undiscoverable" {
		t.Errorf("classifyPrunable = %q, want undiscoverable", got)
	}
}
