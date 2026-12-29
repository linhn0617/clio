package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/linhn0617/clio/internal/ask"
	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/lock"
)

// askFixtureTS is the timestamp of every row addAskSession and addAskMsg insert.
// Some tests seed two databases and compare the output; with a per-row
// time.Now(), a seed that crosses a second boundary makes a later session newer,
// and the recency bonus reorders it (see fixtureTS in internal/ask/ask_test.go).
var askFixtureTS = time.Now().Unix()

func addAskSession(t *testing.T, d *db.DB, uuid, project string) {
	t.Helper()
	now := askFixtureTS
	if _, err := d.Exec(`INSERT INTO sessions(uuid, project_path, source_file, started_at, ended_at, turn_count) VALUES (?,?,?,?,?,1)`,
		uuid, project, uuid+".jsonl", now, now); err != nil {
		t.Fatal(err)
	}
}

func addAskMsg(t *testing.T, d *db.DB, sess string, seq int, role, content string) {
	t.Helper()
	if _, err := d.Exec(`INSERT INTO messages(session_uuid, seq, ts, role, content, raw_json) VALUES (?,?,?,?,?,?)`,
		sess, seq, askFixtureTS, role, content, "{}"); err != nil {
		t.Fatal(err)
	}
}

// runAskJSONCapturingStdout sets up a fresh indexed db under a temp
// XDG_DATA_HOME, seeds it, runs `clio ask <question> --json <extraArgs...>`,
// and decodes the emitted bundle. `clio ask --json` encodes straight to
// os.Stdout (internal/cli/ask.go), not cmd.OutOrStdout(), so stdout itself
// must be redirected to capture it.
func runAskJSONCapturingStdout(t *testing.T, seed func(d *db.DB), question string, extraArgs ...string) ask.Answer {
	t.Helper()
	raw := runAskCapturingStdout(t, seed, append([]string{question, "--json"}, extraArgs...)...)
	var a ask.Answer
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatalf("decode --json output: %v\n%s", err, raw)
	}
	return a
}

// runAskCapturingStdout runs `clio ask <args...>` over a freshly seeded index
// and returns what it wrote to stdout.
func runAskCapturingStdout(t *testing.T, seed func(d *db.DB), args ...string) []byte {
	t.Helper()
	return runSeededCapturingStdout(t, newAskCmd(), seed, args...)
}

// runSeededCapturingStdout is runAskCapturingStdout for any command that reads the index.
func runSeededCapturingStdout(t *testing.T, cmd *cobra.Command, seed func(d *db.DB), args ...string) []byte {
	t.Helper()
	raw, err := runSeeded(t, cmd, seed, args...)
	if err != nil {
		t.Fatalf("%s: %v", cmd.Name(), err)
	}
	return raw
}

// runSeeded is runSeededCapturingStdout for a command that may fail.
func runSeeded(t *testing.T, cmd *cobra.Command, seed func(d *db.DB), args ...string) ([]byte, error) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if _, err := config.EnsureDataDir(); err != nil {
		t.Fatal(err)
	}
	dbPath, err := config.DBPath()
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	seed(d)
	d.Close()

	// Hold the leader lock so openAndCatchUp (internal/cli/common.go) takes
	// its read-only, no-catch-up path instead of running a real incremental
	// ingest against config.ClaudeProjectsDir() — which, unmocked in this
	// test process, resolves to the machine's actual ~/.claude/projects and
	// would scan real history, not the seeded temp db.
	lockPath, err := config.LockPath()
	if err != nil {
		t.Fatal(err)
	}
	lease, isLeader, err := lock.AcquireOrFollow(lockPath)
	if err != nil || !isLeader {
		t.Fatalf("expected to lead: leader=%v err=%v", isLeader, err)
	}
	defer lease.Release()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStdout := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = origStdout }()

	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(args)
	execErr := cmd.Execute()
	w.Close()
	os.Stdout = origStdout

	raw, readErr := io.ReadAll(r)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return raw, execErr
}

// The text view prints one short line per excerpt; that line must still show
// the words that matched, however far into the message they are.
func TestAskTextViewShowsMatchedWords(t *testing.T) {
	content := strings.Repeat("lorem ipsum ", 100) + "zanzibar outage" + strings.Repeat(" dolor sit", 100)
	out := string(runAskCapturingStdout(t, func(d *db.DB) {
		addAskSession(t, d, "s1", "/p")
		addAskMsg(t, d, "s1", 0, "user", content)
	}, "zanzibar outage"))
	var hit string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "»") {
			hit = line
		}
	}
	if !strings.Contains(hit, "zanzibar outage") {
		t.Fatalf("hit line lost the matched words: %q", out)
	}
}

// The display length must not change what the token budget admits.
func TestAskTextAndJSONReturnSameSessions(t *testing.T) {
	content := "資料庫遷移" + strings.Repeat("填充內容測試文字說明範例持續資料流程細節描述完整", 30)
	seed := func(d *db.DB) {
		for _, uuid := range []string{"s1", "s2", "s3", "s4"} {
			addAskSession(t, d, uuid, "/p")
			addAskMsg(t, d, uuid, 0, "user", content)
		}
	}
	// One "session excerpts hits" entry per session, in output order.
	var want []string
	for _, g := range runAskJSONCapturingStdout(t, seed, "資料庫遷移").Groups {
		hits := 0
		for _, e := range g.Excerpts {
			if e.IsHit {
				hits++
			}
		}
		want = append(want, fmt.Sprintf("%s %d %d", g.SessionUUID, len(g.Excerpts), hits))
	}
	var got []string
	var id string
	var excerpts, hits int
	flush := func() {
		if id != "" {
			got = append(got, fmt.Sprintf("%s %d %d", id, excerpts, hits))
		}
		id, excerpts, hits = "", 0, 0
	}
	for _, line := range strings.Split(string(runAskCapturingStdout(t, seed, "資料庫遷移")), "\n") {
		if head, _, ok := strings.Cut(line, "]"); ok && strings.HasPrefix(head, "[") {
			flush()
			id = head[1:]
		} else if strings.HasPrefix(line, "  » ") {
			excerpts, hits = excerpts+1, hits+1
		} else if strings.HasPrefix(line, "    ") {
			excerpts++
		}
	}
	flush()
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Fatalf("text view %v, --json %v", got, want)
	}
}

// TestAskMaxTokensFlagThreadsThroughToGroupCount is the CLI wiring guard,
// mirroring the MCP handler's equivalent test: a --max-tokens value that
// never reaches ask.Options.MaxTokens would make every invocation fall back
// to the package default (2000) regardless of the flag, so this asserts a
// large explicit budget keeps more of 4 equal-sized, budget-straddling
// groups than the (flagless) default does.
func TestAskMaxTokensFlagThreadsThroughToGroupCount(t *testing.T) {
	filler := strings.Repeat("填充內容測試文字說明範例持續資料流程細節描述完整", 30) // >600 CJK runes
	content := "資料庫遷移" + filler
	seed := func(d *db.DB) {
		for _, uuid := range []string{"s1", "s2", "s3", "s4"} {
			addAskSession(t, d, uuid, "/p")
			addAskMsg(t, d, uuid, 0, "user", content)
		}
	}

	def := runAskJSONCapturingStdout(t, seed, "資料庫遷移")
	over := runAskJSONCapturingStdout(t, seed, "資料庫遷移", "--max-tokens", "999999")

	if len(def.Groups) != 3 {
		t.Fatalf("setup: default budget should keep exactly 3 of the 4 ~601-token groups, got %d", len(def.Groups))
	}
	if len(over.Groups) != 4 {
		t.Fatalf("--max-tokens 999999 should keep all 4 groups, got %d — the flag is not reaching ask.Options.MaxTokens", len(over.Groups))
	}
}

// Omitting --max-tokens (or passing 0) must apply the same package default
// (2000) as explicitly passing it.
func TestAskMaxTokensFlagOmittedAppliesDefault(t *testing.T) {
	seed := func(d *db.DB) {
		addAskSession(t, d, "s1", "/p")
		addAskMsg(t, d, "s1", 0, "user", "we keep hitting an authentication failure")
	}

	omitted := runAskJSONCapturingStdout(t, seed, "authentication failure")
	explicit := runAskJSONCapturingStdout(t, seed, "authentication failure", "--max-tokens", "2000")

	if len(omitted.Groups) != len(explicit.Groups) {
		t.Fatalf("omitting --max-tokens should match --max-tokens 2000: %d groups vs %d", len(omitted.Groups), len(explicit.Groups))
	}
}
