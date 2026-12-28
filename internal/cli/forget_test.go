package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/doctor"
	"github.com/linhn0617/clio/internal/lock"
)

const (
	fgOne   = "aaaa1111-1111-4111-8111-111111111111"
	fgTwo   = "aaaa2222-2222-4222-8222-222222222222"
	fgOther = "bbbb3333-3333-4333-8333-333333333333"
)

// forgetSandbox writes two sessions of /p/foo (the first with a subagent) and one of
// /p/foo-bar, each with its own word, and returns the projects dir.
func forgetSandbox(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "xdg"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	projects := filepath.Join(home, ".claude", "projects")
	for path, c := range map[string][3]string{
		"-p-foo/" + fgOne + ".jsonl":                   {fgOne, "/p/foo", "flamingoone qzj"},
		"-p-foo/" + fgOne + "/subagents/agent-1.jsonl": {fgOne, "/p/foo", "flamingochild"},
		"-p-foo/" + fgTwo + ".jsonl":                   {fgTwo, "/p/foo/sub", "flamingotwo"},
		"-p-foo-bar/" + fgOther + ".jsonl":             {fgOther, "/p/foo-bar", "flamingoother"},
	} {
		file := filepath.Join(projects, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		line := fmt.Sprintf(`{"type":"user","uuid":"u","sessionId":%q,"cwd":%q,"timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":%q}}`, c[0], c[1], c[2]+" note")
		if err := os.WriteFile(file, []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runIndexCmd(t); err != nil {
		t.Fatal(err)
	}
	return projects
}

func runForgetCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	cmd := newForgetCmd()
	cmd.SetArgs(append([]string{}, args...))
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	err := cmd.Execute()
	return out.String(), err
}

// indexedSessions reindexes and returns the ids in the index, comma separated.
func indexedSessions(t *testing.T) string {
	t.Helper()
	if _, err := runIndexCmd(t); err != nil {
		t.Fatal(err)
	}
	d := reopen(t)
	defer d.Close()
	var ids string
	if err := d.QueryRow(`SELECT COALESCE(group_concat(uuid, ','), '') FROM (SELECT uuid FROM sessions ORDER BY uuid)`).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	return ids
}

func answer(t *testing.T, yes bool, err error) {
	t.Helper()
	old := confirmForget
	confirmForget = func(context.Context, io.Writer, string) (bool, error) { return yes, err }
	t.Cleanup(func() { confirmForget = old })
}

func TestForgetOneSession(t *testing.T) {
	forgetSandbox(t)
	out, err := runForgetCmd(t, fgOne[:7], "--yes")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Includes 1 subagent session.", "Forgot 1 session.", "2 transcripts still on disk", "--undo", "--vacuum"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := indexedSessions(t); got != fgTwo+","+fgOther {
		t.Errorf("indexed: %s", got)
	}

	if out, err := runForgetCmd(t, "--list"); err != nil || !strings.Contains(out, fgOne) || strings.Contains(out, fgTwo) {
		t.Errorf("--list: %v\n%s", err, out)
	}
	if _, err := runForgetCmd(t, "--undo", fgOne[:7]); err == nil {
		t.Error("undo must need the full id")
	}
	if _, err := runForgetCmd(t, "--undo", fgOne); err != nil {
		t.Fatal(err)
	}
	if got := indexedSessions(t); got != fgOne+","+fgTwo+",agent-1,"+fgOther {
		t.Errorf("after undo: %s", got)
	}
}

func TestForgetProjectStopsAtFolderBoundary(t *testing.T) {
	forgetSandbox(t)
	out, err := runForgetCmd(t, "--project", "/p/foo/", "--yes")
	if err != nil || !strings.Contains(out, "Forgot 2 sessions.") {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := indexedSessions(t); got != fgOther {
		t.Errorf("indexed: %s, want only /p/foo-bar", got)
	}
}

func TestForgetDeletesNothingUnlessAgreed(t *testing.T) {
	projects := forgetSandbox(t)
	all := indexedSessions(t)
	same := func(what string) {
		t.Helper()
		if got := indexedSessions(t); got != all {
			t.Errorf("%s changed the index: %s", what, got)
		}
	}
	if out, err := runForgetCmd(t, fgOne, "--dry-run"); err != nil || !strings.Contains(out, "nothing was deleted") {
		t.Errorf("dry run: %v\n%s", err, out)
	}
	same("--dry-run")
	if _, err := runForgetCmd(t, fgOne); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("without a terminal: %v", err)
	}
	same("no terminal")
	answer(t, false, nil)
	if out, err := runForgetCmd(t, fgOne); err != nil || !strings.Contains(out, "nothing was deleted") {
		t.Errorf("answered no: %v\n%s", err, out)
	}
	same("answering no")
	answer(t, true, errors.New("no answer"))
	if _, err := runForgetCmd(t, fgOne); err == nil {
		t.Error("a failed question must fail")
	}
	same("a failed question")
	if _, err := runForgetCmd(t, "aaaa", "--yes"); err == nil || !strings.Contains(err.Error(), fgOne[:5]) {
		t.Errorf("ambiguous prefix: %v", err)
	}
	for _, args := range [][]string{
		{}, {"--yes"}, {""}, {"--project", ""}, {"--project", "/", "--yes"}, {"--project", "/p/none", "--yes"},
		{fgOne, "--project", "/p/foo", "--yes"}, {fgOne, "--list"}, {"--undo", ""}, {"--undo", fgOne, "--yes"},
		{"--vacuum", "--dry-run"}, {"nope", "--yes"},
	} {
		if _, err := runForgetCmd(t, args...); err == nil {
			t.Errorf("%q must be refused", args)
		}
	}
	same("a refused call")
	if _, err := os.Stat(filepath.Join(projects, "-p-foo", fgOne+".jsonl")); err != nil {
		t.Error(err)
	}

	answer(t, true, nil)
	if _, err := runForgetCmd(t, fgOne); err != nil {
		t.Fatal(err)
	}
	if got := indexedSessions(t); strings.Contains(got, fgOne) {
		t.Errorf("answering yes kept it: %s", got)
	}
}

func TestForgetRefusedWhileMCPRuns(t *testing.T) {
	forgetSandbox(t)
	all := indexedSessions(t)
	lockPath, err := config.LockPath()
	if err != nil {
		t.Fatal(err)
	}
	lease, leads, err := lock.AcquireOrFollow(lockPath)
	if err != nil || !leads {
		t.Fatalf("lead: %v %v", leads, err)
	}
	for _, args := range [][]string{{fgOne, "--yes"}, {"--undo", fgOne}, {"--vacuum"}} {
		if _, err := runForgetCmd(t, args...); err == nil || !strings.Contains(err.Error(), "index lock") {
			t.Errorf("%q: %v", args, err)
		}
	}
	if out, err := runForgetCmd(t, fgOne, "--dry-run"); err != nil {
		t.Errorf("a dry run only reads: %v\n%s", err, out)
	}
	lease.Release()
	if got := indexedSessions(t); got != all {
		t.Errorf("indexed: %s", got)
	}
}

func TestForgetWarnsAboutTheOnlyCopy(t *testing.T) {
	projects := forgetSandbox(t)
	if err := os.Remove(filepath.Join(projects, "-p-foo", fgTwo+".jsonl")); err != nil {
		t.Fatal(err)
	}
	out, err := runForgetCmd(t, fgTwo, "--dry-run")
	if err != nil || !strings.Contains(out, "cannot be undone") {
		t.Errorf("%v\n%s", err, out)
	}
	if out, _ := runForgetCmd(t, fgOne, "--dry-run"); strings.Contains(out, "cannot be undone") {
		t.Errorf("its transcript exists:\n%s", out)
	}
	if err := os.Remove(filepath.Join(projects, "-p-foo", fgOne, "subagents", "agent-1.jsonl")); err != nil {
		t.Fatal(err)
	}
	if out, _ := runForgetCmd(t, fgOne, "--dry-run"); !strings.Contains(out, "for 1 of them") {
		t.Errorf("its subagent's transcript is gone:\n%s", out)
	}
}

// The promise of --vacuum, checked on the bytes of every file next to the database.
func TestForgetVacuumLeavesNoText(t *testing.T) {
	forgetSandbox(t)
	onDisk := func(word string) (found bool) {
		t.Helper()
		dbPath, err := config.DBPath()
		if err != nil {
			t.Fatal(err)
		}
		files, _ := filepath.Glob(dbPath + "*")
		if len(files) == 0 {
			t.Fatal("no database file")
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			found = found || bytes.Contains(b, []byte(word))
		}
		return found
	}
	if !onDisk("flamingoone") || !onDisk("flamingochild") {
		t.Fatal("the text should be in the file before")
	}
	// An idle reader, as another clio would be, keeps the write-ahead log from being
	// removed when the command closes the database.
	reader := reopen(t)
	defer reader.Close()
	// The full-text index stores three-letter terms, so the words above never show
	// there; "qzj" occurs in the first session only.
	inFTS := func() (n int) {
		t.Helper()
		if err := reader.QueryRow(`SELECT count(*) FROM messages_fts_data WHERE instr(block, CAST('qzj' AS BLOB)) > 0`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if inFTS() == 0 {
		t.Fatal("the term should be in the full-text index before")
	}
	out, err := runForgetCmd(t, fgOne, "--yes", "--vacuum")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if n := inFTS(); n != 0 {
		t.Errorf("the deleted term is still in %d full-text blocks", n)
	}
	for _, w := range []string{"flamingoone", "flamingochild"} {
		if onDisk(w) {
			t.Errorf("%q is still in the database file", w)
		}
	}
	if !onDisk("flamingotwo") {
		t.Error("another session's text is gone")
	}

	// In two steps.
	if _, err := runForgetCmd(t, fgTwo, "--yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := runForgetCmd(t, "--vacuum"); err != nil {
		t.Fatal(err)
	}
	if onDisk("flamingotwo") {
		t.Error("text left after a separate --vacuum")
	}
}

func TestDoctorDoesNotCallForgottenAGap(t *testing.T) {
	projects := forgetSandbox(t)
	if _, err := runForgetCmd(t, fgOne, "--yes"); err != nil {
		t.Fatal(err)
	}
	dbPath, _ := config.DBPath()
	d := reopen(t)
	defer d.Close()
	for _, r := range doctor.Run(d, projects, dbPath) {
		if strings.Contains(r.Detail, "on disk") {
			if !r.OK || !strings.Contains(r.Detail, "2 on disk, 2 tracked, 2 forgotten") {
				t.Errorf("%+v", r)
			}
			return
		}
	}
	t.Error("no coverage line")
}
