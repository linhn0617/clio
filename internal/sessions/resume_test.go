package sessions

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const (
	idClaude = "11111111-1111-4111-8111-111111111111"
	idOther  = "22222222-2222-4222-8222-222222222222"
)

func touch(t *testing.T, path string) string {
	t.Helper()
	return write(t, path, "{}\n")
}

func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// cwdLine is a transcript line that records the folder it was written in.
func cwdLine(t *testing.T, cwd string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"type": "user", "cwd": cwd})
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func TestResumeCommand(t *testing.T) {
	dir := t.TempDir()
	live := touch(t, filepath.Join(dir, "live.jsonl"))
	gone := filepath.Join(dir, "gone.jsonl")
	proj := filepath.Join(dir, "it's $(here)")
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	recorded := write(t, filepath.Join(dir, "recorded.jsonl"), "{}\nnot json\n"+cwdLine(t, proj))
	quoted := "cd '" + dir + `/it'\''s $(here)' && `

	cases := []struct {
		name, id, project, source, file, want string
	}{
		{"claude", idClaude, proj, "claude-code", recorded, quoted + "claude --resume " + idClaude},
		{"codex", idClaude, proj, "codex", live, quoted + "codex resume " + idClaude},
		{"folder guessed, none recorded", idClaude, proj, "claude-code", live, "claude --resume " + idClaude},
		{"folder differs from the recorded one", idClaude, dir, "claude-code", recorded, "claude --resume " + idClaude},
		{"project folder gone", idClaude, filepath.Join(dir, "renamed"), "claude-code", live, "claude --resume " + idClaude},
		{"project path is a file", idClaude, live, "claude-code", live, "claude --resume " + idClaude},
		{"no project path", idClaude, "", "claude-code", live, "claude --resume " + idClaude},
		{"transcript deleted", idClaude, proj, "claude-code", gone, ""},
		{"no transcript path", idClaude, proj, "claude-code", "", ""},
		{"source without a resume command", idClaude, proj, "antigravity", live, ""},
		{"id that is not a uuid", "x; echo pwned", proj, "claude-code", live, ""},
		{"uuid with a trailing newline", idClaude + "\n", proj, "claude-code", live, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := testDB(t)
			seedSessionWithSource(t, d, c.id, c.project, c.source, c.file)
			got, err := ResumeCommand(context.Background(), d, c.id)
			if err != nil || got != c.want {
				t.Fatalf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

// The cd must reach the folder whatever its name holds, and run nothing in it.
func TestResumeCommandPathSurvivesShell(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(dir, "a 'b' \"c\" $(touch pwned) `touch pwned`; touch pwned")
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	d := testDB(t)
	seedSessionWithSource(t, d, idClaude, proj, "claude-code", write(t, filepath.Join(dir, "s.jsonl"), cwdLine(t, proj)))
	got, err := ResumeCommand(context.Background(), d, idClaude)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", `claude() { pwd; echo "$@"; }; `+got)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != proj+"\n--resume "+idClaude+"\n" {
		t.Fatalf("shell ran %q: %q, %v", got, out, err)
	}
	for _, p := range []string{dir, proj} {
		if _, err := os.Stat(filepath.Join(p, "pwned")); err == nil {
			t.Fatal("the folder name was executed")
		}
	}
}

func TestResumeCommandSubagentUsesParent(t *testing.T) {
	dir := t.TempDir()
	d := testDB(t)
	seedSessionWithSource(t, d, idClaude, "", "claude-code", touch(t, filepath.Join(dir, "p.jsonl")))
	child := touch(t, filepath.Join(dir, "c.jsonl"))
	for id, parent := range map[string]string{"agent-a1": idClaude, "agent-b2": idOther} {
		seedSessionWithSource(t, d, id, "", "claude-code", child)
		if _, err := d.Exec(`UPDATE sessions SET parent_session = ? WHERE uuid = ?`, parent, id); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := ResumeCommand(context.Background(), d, "agent-a1"); err != nil || got != "claude --resume "+idClaude {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := ResumeCommand(context.Background(), d, "agent-b2"); err == nil || got != "" {
		t.Fatalf("a parent that is not indexed must give no command: %q, %v", got, err)
	}
}

// Codex subagents can spawn their own, so the command is the outermost session's.
func TestResumeCommandCodexSubagentUsesRoot(t *testing.T) {
	const idMid, idLeaf = "33333333-3333-4333-8333-333333333333", "44444444-4444-4444-8444-444444444444"
	d := testDB(t)
	file := write(t, filepath.Join(t.TempDir(), "r.jsonl"), `{"type":"session_meta","payload":{"id":"x","source":"cli"}}`+"\n")
	for id, parent := range map[string]string{idClaude: "", idMid: idClaude, idLeaf: idMid} {
		seedSessionWithSource(t, d, id, "", "codex", file)
		if _, err := d.Exec(`UPDATE sessions SET parent_session = ? WHERE uuid = ?`, parent, id); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := ResumeCommand(context.Background(), d, idLeaf); err != nil || got != "codex resume "+idClaude {
		t.Fatalf("got %q, %v", got, err)
	}
	// Ids come from files, so two can name each other.
	if _, err := d.Exec(`UPDATE sessions SET parent_session = ? WHERE uuid = ?`, idLeaf, idClaude); err != nil {
		t.Fatal(err)
	}
	if _, err := ResumeCommand(context.Background(), d, idLeaf); err != nil {
		t.Fatal(err)
	}
}

// A Codex subagent whose parent is not in the index (yet) gives no command.
func TestResumeCommandCodexSubagent(t *testing.T) {
	for name, c := range map[string]struct{ meta, want string }{
		"parent thread":   {`{"type":"session_meta","payload":{"id":"x","parent_thread_id":"` + idOther + `"}}`, ""},
		"subagent source": {`{"type":"session_meta","payload":{"id":"x","source":{"subagent":"review"}}}`, ""},
		"user session":    {`{"type":"session_meta","payload":{"id":"x","source":"cli"}}`, "codex resume " + idClaude},
	} {
		t.Run(name, func(t *testing.T) {
			d := testDB(t)
			file := write(t, filepath.Join(t.TempDir(), "r.jsonl"), c.meta+"\n")
			seedSessionWithSource(t, d, idClaude, "", "codex", file)
			if got, err := ResumeCommand(context.Background(), d, idClaude); err != nil || got != c.want {
				t.Fatalf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
}
