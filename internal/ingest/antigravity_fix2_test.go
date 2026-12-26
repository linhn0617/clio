package ingest

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// agyBreakCopies returns a source whose copies can be made to fail: while *broken,
// the database grows during every attempt.
func agyBreakCopies(t *testing.T, e *agyEnv, broken *bool, copies *int) {
	t.Helper()
	e.ing = New(e.db, agyQuiet)
	e.ing.AddSource(antigravitySource{root: e.root, afterCopy: func() {
		*copies++
		if !*broken {
			return
		}
		f, err := os.OpenFile(filepath.Join(filepath.Dir(e.root), agySummariesName), os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write([]byte{0}); err != nil {
			t.Fatal(err)
		}
	}})
}

func agyAll(t *testing.T, e *agyEnv, force bool) {
	t.Helper()
	if _, err := e.ing.IngestAll(context.Background(), t.TempDir(), force); err != nil {
		t.Fatal(err)
	}
}

// A lookup that fails must not rename the session; a database without the row does.
func TestAntigravityTitleSurvivesAFailedLookup(t *testing.T) {
	agyDataDir(t)
	e := newAgyEnv(t)
	broken, copies := false, 0
	agyBreakCopies(t, e, &broken, &copies)
	path := agySummariesFor(t, e.root, agyTestConv, "Summary title", "[]")
	first := agyContent(0, agyUserInput, "hello")
	if err := e.ingest(t, first, false); err != nil {
		t.Fatal(err)
	}
	want := func(step, title string) {
		t.Helper()
		if got := agySessionMeta(t, e); got != "|"+title {
			t.Errorf("%s: session = %q, want title %q", step, got, title)
		}
	}
	want("first ingest", "Summary title")

	broken = true
	agyAll(t, e, true)
	want("full pass with a failing copy", "Summary title")

	// The stored title is a database one; private text must replace it anyway.
	private := first + agyContent(1, agyUserInput, "also <private>hunter2</private>")
	if err := e.ingest(t, private, false); err != nil {
		t.Fatal(err)
	}
	want("private text while unavailable", "hello")

	broken = false
	if err := e.ingest(t, first, true); err != nil {
		t.Fatal(err)
	}
	want("database back", "Summary title")

	// Readable, but the conversation has no row.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	agySummariesFor(t, e.root, "another", "t", "[]")
	if err := e.ingest(t, first, true); err != nil {
		t.Fatal(err)
	}
	want("no row", "hello")
}

// A skipped line may have held a <private> element, so the database title, which may
// paraphrase it, is not used: neither freshly read nor as already stored.
func TestAntigravityNoDatabaseTitleWhenALineWasSkipped(t *testing.T) {
	first := agyContent(0, agyUserInput, "hello")
	for name, bad := range map[string]string{
		"malformed":    `{"step_index":1,"type":"USER_INPUT","content":"<private>hunter2` + "\n",
		"unknown type": agyContent(1, "SOMETHING_NEW", "<private>hunter2</private>"),
	} {
		t.Run(name, func(t *testing.T) {
			agyDataDir(t)
			e := newAgyEnv(t)
			path := agySummariesFor(t, e.root, agyTestConv, "about hunter2", "[]")
			if err := e.ingest(t, first+bad, false); err != nil {
				t.Fatal(err)
			}
			if got := agySessionMeta(t, e); got != "|hello" {
				t.Errorf("readable database: session = %q, want %q", got, "|hello")
			}

			// Stored from the database first, then a skipped line with no database.
			if err := e.ingest(t, first, true); err != nil {
				t.Fatal(err)
			}
			if got := agySessionMeta(t, e); got != "|about hunter2" {
				t.Fatalf("setup: session = %q", got)
			}
			if err := os.WriteFile(path, []byte("not a database"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := e.ingest(t, first+bad, false); err != nil {
				t.Fatal(err)
			}
			if got := agySessionMeta(t, e); got != "|hello" {
				t.Errorf("lost database: session = %q, want %q", got, "|hello")
			}
		})
	}
}

// A session that never gets a path must not cost a copy on every pass.
func TestAntigravityBackfillCopiesOnlyWhenTheDatabaseChanged(t *testing.T) {
	agyDataDir(t)
	e := newAgyEnv(t)
	broken, copies := false, 0
	agyBreakCopies(t, e, &broken, &copies)
	agySummariesFor(t, e.root, agyTestConv, "t", "[]")
	if err := e.ingest(t, agyContent(0, agyUserInput, "hello"), false); err != nil {
		t.Fatal(err)
	}
	pass := func(step string, want int) {
		t.Helper()
		copies = 0
		agyAll(t, e, false)
		if copies != want {
			t.Errorf("%s: copies = %d, want %d", step, copies, want)
		}
	}
	// The new transcript is under e.root, which IngestAll walks; it is unchanged.
	pass("first retry", 1)
	pass("nothing changed", 0)
	pass("still nothing changed", 0)

	agySummariesFor(t, e.root, "another", "t", "[]")
	broken = true
	pass("changed, copy fails", 2)
	broken = false
	pass("retried after a failure", 1)
	pass("unchanged again", 0)

	agySummariesFor(t, e.root, agyTestConv, "t", `["file:///Users/dev/late"]`)
	pass("row gained a workspace", 1)
	if got := agySessionMeta(t, e); got != "/Users/dev/late|t" && got != "/Users/dev/late|hello" {
		t.Errorf("session = %q, want the late path", got)
	}
}

// Only work on Antigravity transcripts touches clio's data directory.
func TestAntigravityLeftoversAreSweptOnlyByPasses(t *testing.T) {
	data := agyDataDir(t)
	e := newAgyEnv(t)
	leftover := filepath.Join(data, agyCopyPrefix+strconv.Itoa(agyDead)+"-1")
	if err := os.MkdirAll(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	exists := func() bool { _, err := os.Stat(leftover); return err == nil }

	claude := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(claude, []byte(`{"type":"user","sessionId":"s","message":{"role":"user","content":"hi"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ing := New(e.db, slog.New(slog.DiscardHandler))
	ing.AddSource(antigravitySource{root: e.root})
	if _, _, err := ing.IngestFile(context.Background(), claude, false); err != nil {
		t.Fatal(err)
	}
	if !exists() {
		t.Fatal("indexing a Claude Code file swept the data directory")
	}
	if _, err := ing.IngestAll(context.Background(), t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
	if exists() {
		t.Error("IngestAll did not remove the leftover copy")
	}
}

// Without an absolute data directory nothing is removed, wherever "" would lead.
func TestAntigravitySweepNeedsAnAbsoluteDataDir(t *testing.T) {
	t.Chdir(t.TempDir())
	name := agyCopyPrefix + strconv.Itoa(agyDead) + "-1"
	if err := os.Mkdir(name, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"", ".", "./"} {
		sweepAgyCopiesIn(data, agyQuiet)
		if _, err := os.Stat(name); err != nil {
			t.Fatalf("sweeping %q removed a directory: %v", data, err)
		}
	}
}
