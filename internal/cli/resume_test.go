package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/linhn0617/clio/internal/db"
)

const (
	resumeLive = "11111111-1111-4111-8111-111111111111"
	resumeGone = "22222222-2222-4222-8222-222222222222"
)

// seedResume indexes two sessions with two matching messages each; only
// resumeLive still has its transcript.
func seedResume(t *testing.T, file string) func(*db.DB) {
	return func(d *db.DB) {
		for id, f := range map[string]string{resumeLive: file, resumeGone: file + ".deleted"} {
			if _, err := d.Exec(`INSERT INTO sessions(uuid, project_path, source_file, started_at, ended_at, turn_count, title, source) VALUES (?,'',?,1,1,1,'t','claude-code')`, id, f); err != nil {
				t.Fatal(err)
			}
			for seq := 0; seq < 2; seq++ {
				if _, err := d.Exec(`INSERT INTO messages(session_uuid, seq, role, content, ts, raw_json) VALUES (?,?,'user','flamingo note',1,'{}')`, id, seq); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func runResume(t *testing.T, cmd *cobra.Command, args ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return string(runSeededCapturingStdout(t, cmd, seedResume(t, file), args...))
}

func TestSearchPrintsResumeOncePerSession(t *testing.T) {
	out := runResume(t, newSearchCmd(), "flamingo")
	if n := strings.Count(out, "[user]"); n != 4 {
		t.Fatalf("want 4 hits, got %d:\n%s", n, out)
	}
	if strings.Count(out, "resume: ") != 1 || !strings.Contains(out, "    resume: claude --resume "+resumeLive+"\n") {
		t.Fatalf("want one resume line, for the session that still has a transcript:\n%s", out)
	}
}

func TestSearchJSONResume(t *testing.T) {
	var hits []map[string]any
	out := runResume(t, newSearchCmd(), "flamingo", "--json")
	if err := json.Unmarshal([]byte(out), &hits); err != nil || len(hits) != 4 {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, h := range hits {
		got, has := h["Resume"]
		if h["SessionUUID"] == resumeLive && got != "claude --resume "+resumeLive {
			t.Errorf("live session: Resume = %v", got)
		}
		if h["SessionUUID"] == resumeGone && has {
			t.Errorf("deleted transcript: Resume = %v, want no field", got)
		}
	}
}

func TestShowResume(t *testing.T) {
	want := "claude --resume " + resumeLive
	if out := runResume(t, newShowCmd(), resumeLive); !strings.Contains(out, "\nResume: "+want+"\n") {
		t.Errorf("markdown:\n%s", out)
	}
	if out := runResume(t, newShowCmd(), resumeGone); strings.Contains(out, "Resume") {
		t.Errorf("a deleted transcript cannot be resumed:\n%s", out)
	}
	if out := runResume(t, newShowCmd(), resumeLive, "--format", "raw"); strings.Contains(out, "resume") {
		t.Errorf("raw must stay the original events only:\n%s", out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(runResume(t, newShowCmd(), resumeLive, "--json")), &doc); err != nil || doc["resume"] != want {
		t.Errorf("json: %v, resume = %v", err, doc["resume"])
	}
}

func TestShowCodexDescendants(t *testing.T) {
	seed := func(d *db.DB) {
		if _, err := d.Exec(`INSERT INTO sessions(uuid,source_file,source,parent_session,project_recorded) VALUES
 ('root','r','codex',NULL,1),('child','c','codex','root',1),('grand','g','codex','child',1);
 INSERT INTO messages(session_uuid,seq,role,content,ts,raw_json) VALUES ('grand',0,'user','nested text',1,'{}')`); err != nil {
			t.Fatal(err)
		}
	}
	for _, inline := range []bool{false, true} {
		args := []string{"root", "--source", "codex", "--json"}
		if inline {
			args = append(args, "--include-subagents")
		}
		out := string(runSeededCapturingStdout(t, newShowCmd(), seed, args...))
		if !strings.Contains(out, `"UUID": "grand"`) || !strings.Contains(out, `"UUID": "child"`) || strings.Contains(out, "nested text") != inline {
			t.Errorf("inline=%v: %s", inline, out)
		}
	}
}
