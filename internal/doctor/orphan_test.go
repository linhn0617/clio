package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/ingest"
)

// A session without messages is a warning only when messages are missing: a
// transcript that never held one gives a re-index nothing to restore.
func TestDoctorSessionsWithoutMessages(t *testing.T) {
	const id = "01a22297-5521-7000-8000-000000000001"
	meta := `{"timestamp":"2026-07-01T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `","timestamp":"2026-07-01T10:00:00Z","cwd":"/p"}}` + "\n"
	reply := `{"timestamp":"2026-07-01T10:00:02Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}}` + "\n"
	usage := `{"timestamp":"2026-07-01T10:00:03Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}}` + "\n"
	question := strings.NewReplacer("assistant", "user", "output_text", "input_text").Replace(reply)
	for _, c := range []struct {
		name, content string
		lose, remove  bool
		ok            bool
		want          string
	}{
		{"never had one", meta, false, false, true, "0 sessions with missing messages, 1 empty"},
		{"transcript deleted", meta, false, true, true, "0 sessions with missing messages, 1 unknown"},
		{"replies lost, transcript deleted, no usage", meta + reply, true, true, true, "0 sessions with missing messages, 1 unknown"},
		{"replies lost, transcript deleted, usage known", meta + reply + usage, true, true, false, "1 sessions with missing messages"},
		{"messages lost", meta + question + reply, true, false, false, "1 sessions with missing messages"},
		{"replies lost", meta + reply, true, false, false, "1 sessions with missing messages"},
		{"messages lost, transcript deleted", meta + question, true, true, false, "1 sessions with missing messages"},
		{"all indexed", meta + question, false, false, true, "0 sessions with missing messages"},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
			path := filepath.Join(home, ".codex", "sessions", "2026", "07", "01", "rollout-2026-07-01T10-00-00-"+id+".jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(c.content), 0o600); err != nil {
				t.Fatal(err)
			}
			d, err := db.Open(filepath.Join(t.TempDir(), "d.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if _, _, err := ingest.NewWithBuiltinSources(d, nil).IngestFile(context.Background(), path, false); err != nil {
				t.Fatal(err)
			}
			var sessions int
			if err := d.QueryRow(`SELECT count(*) FROM sessions WHERE uuid = ? AND source = 'codex'`, id).Scan(&sessions); err != nil || sessions != 1 {
				t.Fatalf("sessions=%d err=%v", sessions, err)
			}
			if c.lose {
				if _, err := d.Exec(`DELETE FROM messages`); err != nil {
					t.Fatal(err)
				}
			}
			if c.remove {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if r := findResult(t, Run(d, t.TempDir(), d.Path()), "orphan sessions"); r.OK != c.ok || !strings.HasPrefix(r.Detail, c.want) {
				t.Errorf("got %+v; want ok=%v %q", r, c.ok, c.want)
			}
		})
	}
}
