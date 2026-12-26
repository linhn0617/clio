package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/registry"
)

// Coverage compares only the files a source declares as transcripts.
func TestCoverageCountsOnlyTranscripts(t *testing.T) {
	d, dir := testDoctorDB(t)
	claudeDir := filepath.Join(dir, "claude-projects")
	brain := filepath.Join(dir, "brain")
	withControlledRegistrySeed(t, []registry.Entry{
		{Name: "claude-code", RootLabel: "claude projects dir", RootDir: func() (string, error) { return claudeDir, nil }},
		{Name: "antigravity", RootLabel: "antigravity brain dir", RootDir: func() (string, error) { return brain, nil },
			IsTranscript: registry.IsAntigravityTranscript},
	})
	write := func(path string) string {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	logs := filepath.Join(brain, "conv-1", ".system_generated", "logs")
	full := write(filepath.Join(logs, "transcript_full.jsonl"))
	write(filepath.Join(logs, "transcript.jsonl"))
	write(filepath.Join(logs, "chunks", "transcript", "00000000.jsonl"))
	write(filepath.Join(logs, "chunks", "transcript_full", "00000000.jsonl"))
	// The claude-code source declares nothing: its output must not change.
	cc := write(filepath.Join(claudeDir, "p", "s.jsonl"))

	track := func(path string) {
		if _, err := d.Exec(`INSERT INTO ingest_state (source_file, last_size, last_mtime, last_byte_offset, tail_fingerprint, last_ingested_at) VALUES (?, 3, 0, 3, '', 0)`, path); err != nil {
			t.Fatal(err)
		}
	}
	coverage := func() Result {
		r, ok := hasResult(Run(d, claudeDir, filepath.Join(dir, "x.sqlite")), "ingest coverage")
		if !ok {
			t.Fatal("no ingest coverage result")
		}
		return r
	}

	track(cc)
	track(full)
	r := coverage()
	want := "claude-projects: 1 on disk, 1 tracked; brain: 1 on disk, 1 tracked, 3 ignored"
	if !r.OK || r.Detail != want {
		t.Errorf("coverage = OK=%v %q, want OK=true %q", r.OK, r.Detail, want)
	}

	// An untracked transcript still fails, even though a tracked ignored file
	// below the same root would make up the count.
	track(filepath.Join(logs, "transcript.jsonl"))
	write(filepath.Join(brain, "conv-2", ".system_generated", "logs", "transcript_full.jsonl"))
	r = coverage()
	if r.OK || !strings.Contains(r.Detail, "brain: 2 on disk, 1 tracked, 3 ignored") {
		t.Errorf("coverage with an untracked transcript = OK=%v %q", r.OK, r.Detail)
	}
}
