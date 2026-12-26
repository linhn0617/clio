package ingest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/model"
)

const agyDead = 2147483646 // a pid no process has

var agyQuiet = slog.New(slog.DiscardHandler)

// agyDataDir isolates clio's data directory for one test.
func agyDataDir(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	dir, err := config.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func agyCopies(t *testing.T) []string {
	t.Helper()
	data, err := config.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := filepath.Glob(filepath.Join(data, agyCopyPrefix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// agySnapshotDir records every file of dir with a hash of its bytes.
func agySnapshotDir(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		if e.IsDir() {
			fmt.Fprintf(&b, "%s/\n", e.Name())
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %x\n", e.Name(), sha256.Sum256(data))
	}
	return b.String()
}

func agyExec(t *testing.T, path string, queries ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// agyWriter opens the summaries database as agy would hold it: WAL, one connection.
func agyWriter(t *testing.T, path string) *sql.DB {
	t.Helper()
	w, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	w.SetMaxOpenConns(1)
	t.Cleanup(func() { w.Close() })
	for _, q := range []string{`PRAGMA journal_mode=WAL`, `PRAGMA wal_autocheckpoint=0`} {
		if _, err := w.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func agyPutRow(t *testing.T, db *sql.DB, id, title, uris string) {
	t.Helper()
	if _, err := db.Exec(`INSERT OR REPLACE INTO conversation_summaries
		(conversation_id, title, preview, last_modified_time, workspace_uris, last_user_input_time, non_top_level)
		VALUES (?, ?, '', '2026-12-26 08:00:00', ?, '2026-12-26 08:00:00', 1)`, id, title, uris); err != nil {
		t.Fatal(err)
	}
}

// agySummariesFor adds a row to the database beside root, making it if needed.
func agySummariesFor(t *testing.T, root, id, title, uris string) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(root), agySummariesName)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// agy keeps the database in WAL mode, where merely opening it creates files.
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(strings.Replace(agySummariesSchema, "CREATE TABLE", "CREATE TABLE IF NOT EXISTS", 1)); err != nil {
		t.Fatal(err)
	}
	agyPutRow(t, db, id, title, uris)
	return path
}

func TestAntigravitySummariesHelperRows(t *testing.T) {
	db, err := sql.Open("sqlite", newAgySummariesDB(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var rows, withURI int
	if err := db.QueryRow(`SELECT count(*), sum(workspace_uris = ?) FROM conversation_summaries`,
		`["file://`+agyFixtureProject+`"]`).Scan(&rows, &withURI); err != nil {
		t.Fatal(err)
	}
	if rows != len(agyFixtureConvs) || withURI != rows {
		t.Fatalf("rows = %d, with the fixture URI = %d, want %d", rows, withURI, len(agyFixtureConvs))
	}
}

func TestAntigravitySummariesLookupLeavesSourceAlone(t *testing.T) {
	agyDataDir(t)
	home := t.TempDir()
	root := filepath.Join(home, "brain")
	agySummariesFor(t, root, "a", "title a", `["file:///Users/dev/a"]`)
	before := agySnapshotDir(t, home)

	s := newAgySummaries(root, agyQuiet)
	row, ok := s.lookup("a")
	if !ok || row.title != "title a" || row.projectPath != "/Users/dev/a" {
		t.Fatalf("lookup = %+v %v", row, ok)
	}
	if after := agySnapshotDir(t, home); after != before {
		t.Errorf("source directory changed while the copy was open:\n%s\nwas\n%s", after, before)
	}
	copies := agyCopies(t)
	if len(copies) != 1 {
		t.Fatalf("copies = %v, want one", copies)
	}
	for path, want := range map[string]os.FileMode{copies[0]: 0o700, filepath.Join(copies[0], agySummariesName): 0o600} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s mode %v, want %v", path, fi.Mode().Perm(), want)
		}
	}
	if _, ok := s.lookup("absent"); ok {
		t.Error("a missing row was found")
	}
	s.close()
	if got := agyCopies(t); len(got) != 0 {
		t.Errorf("copies left after close: %v", got)
	}
	if after := agySnapshotDir(t, home); after != before {
		t.Errorf("source directory changed:\n%s\nwas\n%s", after, before)
	}
}

func TestAntigravitySummariesLookupWhileAgyWrites(t *testing.T) {
	agyDataDir(t)
	home := t.TempDir()
	root := filepath.Join(home, "brain")
	path := agySummariesFor(t, root, "old", "old", "[]")
	w := agyWriter(t, path)
	agyPutRow(t, w, "new", "only in the wal", `["file:///Users/dev/new"]`)

	// The row really is only in the -wal: the database file alone does not have it.
	alone := filepath.Join(t.TempDir(), "alone.db")
	if err := os.WriteFile(alone, readFixture(t, path), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := sql.Open("sqlite", alone)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var n int
	if err := a.QueryRow(`SELECT count(*) FROM conversation_summaries WHERE conversation_id = 'new'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the database file alone holds the new row (n=%d, err=%v)", n, err)
	}

	before := agySnapshotDir(t, home)
	for _, name := range []string{agySummariesName + " ", agySummariesName + "-wal ", agySummariesName + "-shm "} {
		if !strings.Contains(before, name) {
			t.Fatalf("expected %q beside the writer:\n%s", name, before)
		}
	}
	s := newAgySummaries(root, agyQuiet)
	defer s.close()
	if row, ok := s.lookup("new"); !ok || row.projectPath != "/Users/dev/new" {
		t.Fatalf("lookup = %+v %v, want the row that is only in the -wal", row, ok)
	}
	if after := agySnapshotDir(t, home); after != before {
		t.Errorf("source directory changed:\n%s\nwas\n%s", after, before)
	}

	// With the lookup still open, the writer commits and checkpoints in full.
	agyPutRow(t, w, "later", "later", "[]")
	var busy, logFrames, done int
	if err := w.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &done); err != nil || busy != 0 {
		t.Fatalf("checkpoint: busy=%d log=%d done=%d err=%v", busy, logFrames, done, err)
	}
}

func TestAntigravitySummariesChangedDuringCopy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		changes int // how many copy attempts see the source change
		ok      bool
	}{{"once", 1, true}, {"both", 2, false}} {
		t.Run(tc.name, func(t *testing.T) {
			agyDataDir(t)
			root := filepath.Join(t.TempDir(), "brain")
			agySummariesFor(t, root, "a", "t", "[]")
			s := newAgySummaries(root, agyQuiet)
			defer s.close()
			attempts := 0
			s.afterCopy = func() {
				attempts++
				if attempts <= tc.changes {
					agySummariesFor(t, root, fmt.Sprintf("row-%d", attempts), strings.Repeat("x", 5000*attempts), "[]")
				}
			}
			if _, ok := s.lookup("a"); ok != tc.ok {
				t.Errorf("lookup ok = %v, want %v", ok, tc.ok)
			}
			if attempts != 2 {
				t.Errorf("attempts = %d, want 2", attempts)
			}
			if !tc.ok {
				if got := agyCopies(t); len(got) != 0 {
					t.Errorf("copies left: %v", got)
				}
				if _, ok := s.lookup("a"); ok || attempts != 2 {
					t.Error("an unavailable lookup was tried again in the same pass")
				}
			}
		})
	}
}

func TestAntigravitySummariesSweep(t *testing.T) {
	data := agyDataDir(t)
	mk := func(name string) string {
		dir := filepath.Join(data, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, agySummariesName), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	crashed := mk(agyCopyPrefix + strconv.Itoa(agyDead) + "-1")
	ownStale := mk(agyCopyPrefix + strconv.Itoa(os.Getpid()) + "-1")
	otherRunning := mk(agyCopyPrefix + strconv.Itoa(os.Getppid()) + "-1")
	unrelated := mk("something-else")

	root := filepath.Join(t.TempDir(), "brain")
	agySummariesFor(t, root, "a", "t", "[]")
	live := newAgySummaries(root, agyQuiet)
	defer live.close()
	if _, ok := live.lookup("a"); !ok {
		t.Fatal("lookup failed")
	}
	liveDir := live.dir
	newAgySummaries(root, agyQuiet).sweep() // another pass starting

	for dir, want := range map[string]bool{crashed: false, ownStale: false, otherRunning: true, unrelated: true, liveDir: true} {
		if _, err := os.Stat(dir); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", filepath.Base(dir), err == nil, want)
		}
	}
}

func TestAntigravitySummariesUnavailable(t *testing.T) {
	remove := func(t *testing.T, path string) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	grow := func(t *testing.T, path string, size int64) {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, path string)
		copy  bool // the files are copied before the failure shows
	}{
		{"missing file", remove, false},
		{"missing table", func(t *testing.T, path string) {
			remove(t, path)
			agyExec(t, path, `CREATE TABLE other (x text)`)
		}, true},
		{"missing column", func(t *testing.T, path string) {
			remove(t, path)
			agyExec(t, path, `CREATE TABLE conversation_summaries (conversation_id text, title text)`,
				`INSERT INTO conversation_summaries VALUES ('`+agyTestConv+`', 'db title')`)
		}, true},
		{"not a database", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(strings.Repeat("not sqlite ", 500)), 0o600); err != nil {
				t.Fatal(err)
			}
		}, true},
		// Sparse files: SQLite would still read the database at the front.
		{"database over the limit", func(t *testing.T, path string) { grow(t, path, agySummariesMax+1) }, false},
		{"over the limit together with the wal", func(t *testing.T, path string) {
			grow(t, path, agySummariesMax/2+1)
			grow(t, path+"-wal", agySummariesMax/2)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agyDataDir(t)
			e := newAgyEnv(t)
			path := agySummariesFor(t, e.root, agyTestConv, "db title", `["file:///Users/dev/p"]`)
			tc.setup(t, path)
			copied := false
			e.ing = New(e.db, agyQuiet)
			e.ing.AddSource(antigravitySource{root: e.root, afterCopy: func() { copied = true }})
			if err := e.ingest(t, agyContent(0, agyUserInput, "hello"), false); err != nil {
				t.Fatalf("an unavailable database reached the caller: %v", err)
			}
			if got := agySessionMeta(t, e); got != "|hello" {
				t.Errorf("session = %q, want no path and the derived title", got)
			}
			if copied != tc.copy {
				t.Errorf("copied = %v, want %v", copied, tc.copy)
			}
			if got := agyCopies(t); len(got) != 0 {
				t.Errorf("copies left: %v", got)
			}
		})
	}
}

// A pass that fails after its lookup still removes the copy.
func TestAntigravitySummariesCopyRemovedWhenThePassFails(t *testing.T) {
	agyDataDir(t)
	e := newAgyEnv(t)
	agySummariesFor(t, e.root, agyTestConv, "t", "[]")
	copied := false
	e.ing = New(e.db, agyQuiet)
	e.ing.AddSource(antigravitySource{root: e.root, afterCopy: func() { copied = true }})
	if _, err := e.db.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON messages BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	if err := e.ingest(t, agyContent(0, agyUserInput, "hello"), false); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v, want the commit to fail", err)
	}
	if !copied {
		t.Fatal("no copy was made, so the test shows nothing")
	}
	if got := agyCopies(t); len(got) != 0 {
		t.Errorf("copies left: %v", got)
	}
}

func TestAntigravityProjectPath(t *testing.T) {
	for in, want := range map[string]string{
		`["file:///Users/dev/my%20app"]`:                    "/Users/dev/my app",
		`["file:///Users/dev/%E4%B8%AD"]`:                   "/Users/dev/中",
		`["file:///Users/dev/a","file:///Users/dev/b"]`:     "/Users/dev/a",
		`["vscode-remote://x/y","file:///Users/dev/b"]`:     "/Users/dev/b",
		`["file:relative/dir","file:///Users/dev/b"]`:       "/Users/dev/b",
		`["file://otherhost/share","file://localhost/opt"]`: "/opt",
		`["file:relative/dir"]`:                             "",
		`["/Users/dev/no-scheme"]`:                          "",
		`["file:///bad%zz"]`:                                "",
		`[]`:                                                "",
		`not json`:                                          "",
		``:                                                  "",
		// A drive letter is not special-cased until Windows has real samples.
		`["file:///C:/Users/dev/p"]`: agyDriveURIWant(),
	} {
		if got := agyProjectPath(in); got != want {
			t.Errorf("agyProjectPath(%s) = %q, want %q", in, got, want)
		}
	}
}

func agySessionMeta(t *testing.T, e *agyEnv) string {
	t.Helper()
	got := e.queryStrings(t, `SELECT COALESCE(project_path,'') || '|' || COALESCE(title,'') FROM sessions`)
	return strings.Join(got, "\n")
}

func TestAntigravityStoredProjectPathSurvivesALostDatabase(t *testing.T) {
	agyDataDir(t)
	e := newAgyEnv(t)
	path := agySummariesFor(t, e.root, agyTestConv, "p title", `["file:///Users/dev/p"]`)
	first := agyContent(0, agyUserInput, "hello")
	if err := e.ingest(t, first, false); err != nil {
		t.Fatal(err)
	}
	if got := agySessionMeta(t, e); got != "/Users/dev/p|p title" {
		t.Fatalf("session = %q", got)
	}
	if err := os.WriteFile(path, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.ingest(t, first+agyContent(1, agyPlannerResponse, "hi"), false); err != nil {
		t.Fatal(err)
	}
	if n := len(e.messages(t)); n != 2 {
		t.Fatalf("messages = %d: the replay did not happen", n)
	}
	if got := agySessionMeta(t, e); got != "/Users/dev/p|p title" {
		t.Errorf("session = %q, want the stored path and title kept", got)
	}
	// A row without a usable workspace does not erase it either.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	agySummariesFor(t, e.root, agyTestConv, "", `[]`)
	if err := e.ingest(t, first, true); err != nil {
		t.Fatal(err)
	}
	if got := agySessionMeta(t, e); got != "/Users/dev/p|hello" {
		t.Errorf("session = %q after an empty row", got)
	}
}

func TestAntigravityTitleRules(t *testing.T) {
	const secret = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	if redactString("token "+secret) == "token "+secret {
		t.Fatal("the sample secret is not recognised, so the redaction case shows nothing")
	}
	for _, tc := range []struct{ name, dbTitle, user, later, want string }{
		{"database title", "A summary", "first request", "", "A summary"},
		{"empty database title", "", "first request", "", "first request"},
		{"blank database title", "  ", "first request", "", "first request"},
		{"private in the first step", "about hunter2", "do <private>hunter2</private> this", "", "do  this"},
		{"private in a later step", "about hunter2", "first request", "also <PRIVATE>hunter2</PRIVATE>", "first request"},
		{"secret in the database title", "token " + secret, "first request", "", redactString("token " + secret)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agyDataDir(t)
			e := newAgyEnv(t)
			agySummariesFor(t, e.root, agyTestConv, tc.dbTitle, "[]")
			transcript := agyContent(0, agyUserInput, tc.user)
			if tc.later != "" {
				transcript += agyContent(1, agyUserInput, tc.later)
			}
			if err := e.ingest(t, transcript, false); err != nil {
				t.Fatal(err)
			}
			if got := agySessionMeta(t, e); got != "|"+tc.want {
				t.Errorf("session = %q, want title %q", got, tc.want)
			}
		})
	}
}

func TestAntigravityProjectPathBackfill(t *testing.T) {
	agyDataDir(t)
	e := newAgyEnv(t)
	copies := 0
	e.ing = New(e.db, agyQuiet)
	e.ing.AddSource(antigravitySource{root: e.root, afterCopy: func() { copies++ }})
	all := func(force bool) {
		t.Helper()
		if _, err := e.ing.IngestAll(context.Background(), t.TempDir(), force); err != nil {
			t.Fatal(err)
		}
	}
	for _, conv := range []string{agyTestConv, "conv-2"} {
		p := filepath.Join(e.root, conv, ".system_generated", "logs", "transcript_full.jsonl")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(agyContent(0, agyUserInput, "hello "+conv)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	all(false)
	meta := func() string {
		return strings.Join(e.queryStrings(t, `SELECT uuid || '|' || COALESCE(project_path,'') || '|' || title
			FROM sessions WHERE source = '`+model.SourceAntigravity+`' ORDER BY uuid`), ",")
	}
	if got := meta(); got != "conv-1||hello conv-1,conv-2||hello conv-2" {
		t.Fatalf("before the rows exist: %q", got)
	}

	// The rows arrive; the transcripts do not change.
	agySummariesFor(t, e.root, agyTestConv, "late title", `["file:///Users/dev/one"]`)
	agySummariesFor(t, e.root, "conv-2", "late title", `["file:///Users/dev/two"]`)
	copies = 0
	all(false)
	if got := meta(); got != "conv-1|/Users/dev/one|hello conv-1,conv-2|/Users/dev/two|hello conv-2" {
		t.Errorf("after the backfill: %q (only the path may change)", got)
	}
	if copies != 1 {
		t.Errorf("copies in one pass = %d, want 1", copies)
	}

	// Nothing lacks a path: the database is not copied, and no path is overwritten.
	agySummariesFor(t, e.root, agyTestConv, "", `["file:///Users/dev/moved"]`)
	copies = 0
	all(false)
	if copies != 0 || !strings.Contains(meta(), "conv-1|/Users/dev/one|") {
		t.Errorf("copies = %d, sessions = %q", copies, meta())
	}

	// A full pass reads every file again and still copies once.
	copies = 0
	all(true)
	if copies != 1 {
		t.Errorf("copies in a full pass = %d, want 1", copies)
	}
	if got := agyCopies(t); len(got) != 0 {
		t.Errorf("copies left: %v", got)
	}
}

// agyDriveURIWant is what a drive-letter URI yields: the URI's path where that is
// absolute, nothing on Windows.
func agyDriveURIWant() string {
	if filepath.IsAbs("/C:/Users/dev/p") {
		return "/C:/Users/dev/p"
	}
	return ""
}
