package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/ingest"
)

// Without a cwd the project is guessed from the folder name, where "-" stands for
// both "/" and "-". A guess is not enough to delete by.
func TestForgetProjectSkipsGuessedPath(t *testing.T) {
	projects := forgetSandbox(t)
	const guessed = "cccc4444-4444-4444-8444-444444444444"
	file := filepath.Join(projects, "-p-foo-baz", guessed+".jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","uuid":"u","sessionId":"` + guessed + `","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"baz note"}}` + "\n"
	if err := os.WriteFile(file, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runIndexCmd(t); err != nil {
		t.Fatal(err)
	}
	// One whose transcript is gone, but whose stored event still names the folder.
	if err := os.Remove(filepath.Join(projects, "-p-foo", fgTwo+".jsonl")); err != nil {
		t.Fatal(err)
	}
	out, err := runForgetCmd(t, "--project", "/p/foo", "--yes")
	if err != nil || !strings.Contains(out, "Forgot 2 sessions.") {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, guessed[:8]) || !strings.Contains(out, "Left alone") {
		t.Errorf("the session left alone is not named:\n%s", out)
	}
	if got := indexedSessions(t); got != fgOther+","+guessed {
		t.Errorf("indexed: %s", got)
	}
	// By its id it can still be forgotten.
	if _, err := runForgetCmd(t, guessed, "--yes"); err != nil {
		t.Fatal(err)
	}
	if got := indexedSessions(t); got != fgOther {
		t.Errorf("indexed: %s", got)
	}
}

func TestForgetQuestionStopsOnInterrupt(t *testing.T) {
	r, w := io.Pipe() // never answered
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		ok, err := askYesNo(ctx, r, io.Discard, "Delete?")
		if ok {
			t.Error("an interrupt counted as yes")
		}
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "nothing was deleted") {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for an answer")
	}
}

func TestForgetQuestionAnswers(t *testing.T) {
	for in, want := range map[string]bool{"y\n": true, "YES\n": true, "\n": false, "n\n": false, "yep\n": false} {
		if got, err := askYesNo(context.Background(), strings.NewReader(in), io.Discard, "?"); err != nil || got != want {
			t.Errorf("%q: %v, %v", in, got, err)
		}
	}
	if ok, err := askYesNo(context.Background(), strings.NewReader("y"), io.Discard, "?"); ok || err == nil {
		t.Error("input that ends before Enter is no answer")
	}
}

// Another process forgets one of the listed sessions while the question is open.
func TestForgetProjectToleratesOneAlreadyGone(t *testing.T) {
	forgetSandbox(t)
	old := confirmForget
	t.Cleanup(func() { confirmForget = old })
	confirmForget = func(ctx context.Context, _ io.Writer, _ string) (bool, error) {
		d := reopen(t)
		defer d.Close()
		return true, ingest.New(d, nil).Forget(ctx, fgOne)
	}
	if out, err := runForgetCmd(t, "--project", "/p/foo"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := indexedSessions(t); got != fgOther {
		t.Errorf("indexed: %s", got)
	}
}

// Raw events pruned, then the transcript deleted: both are normal for an old session,
// and the project it recorded still counts.
func TestForgetProjectTakesPrunedSession(t *testing.T) {
	projects := forgetSandbox(t)
	d := reopen(t)
	if _, err := d.Exec(`UPDATE messages SET raw_json = ''`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if err := os.Remove(filepath.Join(projects, "-p-foo", fgTwo+".jsonl")); err != nil {
		t.Fatal(err)
	}
	if out, err := runForgetCmd(t, "--project", "/p/foo", "--yes"); err != nil || !strings.Contains(out, "Forgot 2 sessions.") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestForgetProjectSaysWhatItCannotForget(t *testing.T) {
	forgetSandbox(t)
	d := reopen(t)
	if _, err := d.Exec(`INSERT INTO sessions(uuid, project_path, source_file, source, project_recorded) VALUES ('', '/p/foo', '/gone', 'codex', 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	out, err := runForgetCmd(t, "--project", "/p/foo", "--yes")
	if err != nil || !strings.Contains(out, "no id, so it cannot be forgotten") || !strings.HasSuffix(strings.TrimSpace(out), "1 session was left alone, as listed above.") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestForgetPendingCodex(t *testing.T) {
	forgetSandbox(t)
	d := reopen(t)
	if _, err := d.Exec("INSERT INTO sessions(uuid, source_file,source,project_recorded) VALUES ('pending',?,'codex',NULL),('confirmed',?,'codex',1)", t.TempDir(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	d.Close()
	out, err := runForgetCmd(t, "confirmed", "--yes")
	if err != nil || !strings.Contains(out, "1 Codex session") || !strings.Contains(out, "parent") {
		t.Fatal(out, err)
	}
}

func TestForgetProjectOfflineCodex(t *testing.T) {
	forgetSandbox(t)
	d := reopen(t)
	file := filepath.Join(os.Getenv("HOME"), ".codex", "sessions", "rollout-offline.jsonl")
	if _, err := d.Exec("INSERT INTO sessions(uuid,source_file,source,project_path) VALUES ('offline',?,'codex','/p/foo')", file); err != nil {
		t.Fatal(err)
	}
	d.Close()
	out, err := runForgetCmd(t, "--project", "/p/foo", "--yes")
	if err != nil || !strings.Contains(out, "1 Codex session") || !strings.Contains(indexedSessions(t), "offline") {
		t.Fatal(out, err)
	}
}
