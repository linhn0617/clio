package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A .jsonl under the Codex root that is not a rollout is not Codex's to index:
// doctor must not fail on a new one, nor on one indexed by an earlier clio that
// has changed since.
func TestStrayFileUnderCodexRootIsIgnored(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	d, dir := testDoctorDB(t)
	projects := filepath.Join(home, ".claude", "projects")
	codex := filepath.Join(home, ".codex", "sessions")
	write := func(path, content string) string {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if err := os.MkdirAll(projects, 0o700); err != nil {
		t.Fatal(err)
	}
	rollout := write(filepath.Join(codex, "2026", "rollout-1.jsonl"), "{}\n")
	old := write(filepath.Join(codex, "old-stray.jsonl"), "{}\n{}\n")
	write(filepath.Join(codex, "new-stray.jsonl"), "{}\n")
	// Indexed and grown since, as far as ingest_state knows. Two days ago: past
	// what index freshness tolerates, were the stray's change to count.
	then := time.Now().Add(-2 * staleIndexAge)
	for path, size := range map[string]int{rollout: 3, old: 3} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`INSERT INTO ingest_state (source_file, last_size, last_mtime, last_byte_offset, tail_fingerprint, last_ingested_at) VALUES (?, ?, ?, ?, '', 0)`,
			path, size, fi.ModTime().UnixNano(), size); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(old, then, then); err != nil {
		t.Fatal(err)
	}

	results := RunWith(d, projects, filepath.Join(dir, "x.sqlite"), Options{Integration: true})
	for name, want := range map[string]string{
		"ingest coverage":       "sessions: 1 on disk, 1 tracked, 2 ignored",
		"source reconciliation": "1 ignored",
		"index freshness":       "no unindexed changes",
	} {
		r, ok := hasResult(results, name)
		if !ok {
			t.Fatalf("no %q result", name)
		}
		if !r.OK || !strings.Contains(r.Detail, want) {
			t.Errorf("%s = OK=%v %q, want OK and %q", name, r.OK, r.Detail, want)
		}
	}
}
