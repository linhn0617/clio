package ingest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A last line still being written is not parsed yet and may be a <private> one.
func TestAntigravityNoDatabaseTitleWithAnUnfinishedLastLine(t *testing.T) {
	agyDataDir(t)
	e := newAgyEnv(t)
	path := agySummariesFor(t, e.root, agyTestConv, "about hunter2", "[]")
	first := agyContent(0, agyUserInput, "hello")
	tail := `{"step_index":1,"type":"USER_INPUT","content":"<private>hunter2`
	want := func(step, title string) {
		t.Helper()
		if got := agySessionMeta(t, e); got != "|"+title {
			t.Errorf("%s: session = %q, want title %q", step, got, title)
		}
	}
	if err := e.ingest(t, first+tail, false); err != nil {
		t.Fatal(err)
	}
	want("first ingest", "hello")
	if n := e.unparsed(t); n != 0 {
		t.Errorf("unparsed = %d for a line still being written", n)
	}
	// Stored from the database, then a partial line while it cannot be read.
	if err := e.ingest(t, first, true); err != nil {
		t.Fatal(err)
	}
	want("complete file", "about hunter2")
	if err := os.WriteFile(path, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.ingest(t, first+tail, true); err != nil {
		t.Fatal(err)
	}
	want("stored database title", "hello")
}

// Without a database the title is the transcript's and follows it.
func TestAntigravityTitleFollowsTheTranscriptWithoutADatabase(t *testing.T) {
	agyDataDir(t)
	e := newAgyEnv(t)
	if err := e.ingest(t, agyContent(0, agyUserInput, "old words"), false); err != nil {
		t.Fatal(err)
	}
	if err := e.ingest(t, agyContent(0, agyUserInput, "new words"), true); err != nil {
		t.Fatal(err)
	}
	if got := agySessionMeta(t, e); got != "|new words" {
		t.Errorf("session = %q, want the title of the current message", got)
	}
}

// A kept title goes through today's redaction rules.
func TestAntigravityKeptTitleIsRedactedAgain(t *testing.T) {
	const secret = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	agyDataDir(t)
	e := newAgyEnv(t)
	path := agySummariesFor(t, e.root, agyTestConv, "t", "[]")
	transcript := agyContent(0, agyUserInput, "hello")
	if err := e.ingest(t, transcript, false); err != nil {
		t.Fatal(err)
	}
	// As an earlier, narrower rule set would have left it.
	if _, err := e.db.Exec(`UPDATE sessions SET title = ?`, "token "+secret); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.ingest(t, transcript, true); err != nil {
		t.Fatal(err)
	}
	if got := agySessionMeta(t, e); strings.Contains(got, secret) || !strings.HasPrefix(got, "|token ") {
		t.Errorf("session = %q, want the kept title redacted", got)
	}
}

// What came before a transcript's first step is unknown, <private> included.
func TestAntigravityNoDatabaseTitleForALostBeginning(t *testing.T) {
	for name, transcript := range map[string]string{
		"starts late":   agyContent(40, agyUserInput, "hello"),
		"no step_index": strings.Replace(agyContent(0, agyUserInput, "hello"), `"step_index":0,`, "", 1),
	} {
		t.Run(name, func(t *testing.T) {
			agyDataDir(t)
			e := newAgyEnv(t)
			agySummariesFor(t, e.root, agyTestConv, "about hunter2", "[]")
			if err := e.ingest(t, transcript, false); err != nil {
				t.Fatal(err)
			}
			if got := agySessionMeta(t, e); got != "|hello" {
				t.Errorf("session = %q, want the title from the message", got)
			}
		})
	}
}

// A session that had its path filled in and lost it again is asked about again,
// although the database has not changed.
func TestAntigravityBackfillRemembersOnlySessionsWithoutAPath(t *testing.T) {
	agyDataDir(t)
	e := newAgyEnv(t)
	if err := e.ingest(t, agyContent(0, agyUserInput, "hello"), false); err != nil {
		t.Fatal(err)
	}
	agySummariesFor(t, e.root, agyTestConv, "t", `["file:///Users/dev/p"]`)
	pass := func() {
		t.Helper()
		if _, err := e.ing.IngestAll(context.Background(), filepath.Join(t.TempDir(), "none"), false); err != nil {
			t.Fatal(err)
		}
		if got := agySessionMeta(t, e); !strings.HasPrefix(got, "/Users/dev/p|") {
			t.Errorf("session = %q, want the path filled in", got)
		}
	}
	pass()
	if _, err := e.db.Exec(`UPDATE sessions SET project_path = NULL`); err != nil {
		t.Fatal(err)
	}
	pass()
}
