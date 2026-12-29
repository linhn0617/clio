package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Codex can replace an old rollout with rollout-*.jsonl.zst, which clio does not
// read. doctor must say so, and must stay silent about every other file there.
func TestCompressedCodexTranscripts(t *testing.T) {
	const (
		plain = "rollout-2026-06-19T10-00-00-0199aaaa-bbbb-7ccc-8ddd-eeeeeeeeeeee.jsonl"
		id    = "0199aaaa-bbbb-7ccc-8ddd-eeeeeeeeeeee"
	)
	for _, tc := range []struct {
		name      string
		files     []string
		tracked   string        // a source_file already in the index
		missing   bool          // and marked as gone from disk
		written   time.Duration // how long after indexing the compressed file is dated
		forgotten string
		elsewhere string // a session indexed from another path
		found     bool
		ok        bool
		want      []string
	}{
		{name: "not indexed", files: []string{plain + ".zst"},
			found: true, want: []string{"1 not in the index", plain + ".zst", "zstd -d", "clio index"}},
		{name: "indexed before", files: []string{plain + ".zst"}, tracked: plain,
			found: true, ok: true, want: []string{"1 indexed before", "--purge-missing"}},
		{name: "indexed before and marked missing", files: []string{plain + ".zst"}, tracked: plain, missing: true,
			found: true, ok: true, want: []string{"1 indexed before", "--purge-missing"}},
		{name: "indexed in part", files: []string{plain + ".zst"}, tracked: plain, missing: true, written: time.Second,
			found: true, want: []string{"1 may have changed after being indexed", plain + ".zst", "zstd -d"}},
		{name: "indexed in part within one second", files: []string{plain + ".zst"}, tracked: plain, written: time.Millisecond,
			found: true, want: []string{"1 may have changed after being indexed"}},
		{name: "indexed from another folder", files: []string{plain + ".zst"}, elsewhere: id},
		{name: "control codes in the name", files: []string{"rollout-\x1b]52;c;eA==\x07.jsonl.zst"},
			found: true, want: []string{"1 not in the index"}},
		// The zstd command keeps whole seconds only.
		{name: "indexed before, date without its fraction", files: []string{plain + ".zst"}, tracked: plain, written: -time.Millisecond,
			found: true, ok: true, want: []string{"1 indexed before"}},
		{name: "one of each", files: []string{plain + ".zst", "rollout-other.jsonl.zst"}, tracked: plain,
			found: true, want: []string{"1 not in the index", "rollout-other.jsonl.zst", "1 indexed before"}},
		{name: "plain copy beside it", files: []string{plain, plain + ".zst"}},
		{name: "forgotten", files: []string{plain + ".zst"}, forgotten: id},
		{name: "files that are no transcript", files: []string{
			plain, "rollout-compress-locked-Ab12.tmp", ".rollout-materialize-Ab12", plain + ".paginated.zst",
			plain + ".bak", plain + ".zst.tmp", "notes.jsonl.zst", "rollout-notes.zst", ".DS_Store"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			d, dir := testDoctorDB(t)
			projects := filepath.Join(home, ".claude", "projects")
			day := filepath.Join(home, ".codex", "sessions", "2026", "06", "19")
			for _, p := range []string{projects, day} {
				if err := os.MkdirAll(p, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range tc.files {
				if err := os.WriteFile(filepath.Join(day, f), []byte("{}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// The same name under Claude Code's root is nobody's transcript.
			if err := os.WriteFile(filepath.Join(projects, "rollout-x.jsonl.zst"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.tracked != "" {
				var missingAt any
				if tc.missing {
					missingAt = 1
				}
				// Codex gives the compressed file the modification time of the original.
				at := time.Unix(1_750_000_000, int64(time.Millisecond))
				zst := filepath.Join(day, tc.tracked+".zst")
				if err := os.Chtimes(zst, at.Add(tc.written), at.Add(tc.written)); err != nil {
					t.Fatal(err)
				}
				if _, err := d.Exec(`INSERT INTO ingest_state (source_file, last_size, last_mtime, last_byte_offset, tail_fingerprint, last_ingested_at, source_missing_at) VALUES (?, 3, ?, 3, '', 0, ?)`,
					filepath.Join(day, tc.tracked), at.UnixNano(), missingAt); err != nil {
					t.Fatal(err)
				}
			}
			if tc.forgotten != "" {
				if _, err := d.Exec(`INSERT INTO forgotten_sessions (session_uuid, forgotten_at) VALUES (?, 1)`, tc.forgotten); err != nil {
					t.Fatal(err)
				}
			}

			if tc.elsewhere != "" {
				if _, err := d.Exec(`INSERT INTO sessions (uuid, source_file, source, started_at, ended_at) VALUES (?, ?, 'codex', 1, 1)`,
					tc.elsewhere, filepath.Join(filepath.Dir(day), "20", plain)); err != nil {
					t.Fatal(err)
				}
			}

			r, found := hasResult(RunWith(d, projects, filepath.Join(dir, "x.sqlite"), Options{Quick: true}), "compressed transcripts")
			if found != tc.found || r.OK != tc.ok {
				t.Fatalf("found=%v OK=%v %q, want found=%v OK=%v", found, r.OK, r.Detail, tc.found, tc.ok)
			}
			if strings.ContainsAny(r.Detail, "\x1b\x07") {
				t.Errorf("detail %q holds control codes", r.Detail)
			}
			for _, w := range tc.want {
				if !strings.Contains(r.Detail, w) {
					t.Errorf("detail %q lacks %q", r.Detail, w)
				}
			}
			if tc.ok && strings.Contains(r.Detail, "not in the index") {
				t.Errorf("detail %q reports a gap", r.Detail)
			}
		})
	}
}
