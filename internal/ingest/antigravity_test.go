package ingest

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/model"
)

// Transcripts written by hand for shapes no capture from agy holds. They record
// clio's assumptions, not observed behaviour; if a real sample disagrees, the
// sample wins.
const (
	// SYNTHESIZED. Not observed: a main file that lost its beginning, for example
	// by compaction of a very long conversation. The first step_index is above 0.
	agySynthLostBeginning = `{"step_index":40,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"<USER_REQUEST>\nlater turn\n</USER_REQUEST>"}
{"step_index":41,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-26T09:00:01Z","model":"m","input_tokens":1,"cache_read_tokens":0,"output_tokens":1,"response_id":"synth-lost-1","content":"later answer"}
`
	// SYNTHESIZED. Not observed: two lines with the same step_index.
	agySynthRepeatedStep = `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"<USER_REQUEST>\nfirst text\n</USER_REQUEST>"}
{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"<USER_REQUEST>\nsecond text\n</USER_REQUEST>"}
`
	// SYNTHESIZED. Not observed: a step type clio does not know, USER_INPUT from a
	// source other than USER_EXPLICIT, and a line that is not JSON.
	agySynthUnknownSteps = `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"<USER_REQUEST>\nbefore\n</USER_REQUEST>"}
{"step_index":1,"source":"MODEL","type":"SOMETHING_NEW","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"unknown type"}
{"step_index":2,"source":"SYSTEM","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:01Z","content":"not typed by the user"}
{not json
{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-26T09:00:02Z","content":"after"}
`
	// SYNTHESIZED. Not observed: a non-zero exit_code on a step whose status is
	// ERROR (the captured failure was DONE).
	agySynthErrorExitCode = `{"step_index":0,"source":"MODEL","type":"GENERIC","status":"ERROR","exit_code":2,"created_at":"2026-12-26T09:00:00Z","content":"Created At: 2026-12-26T17:00:00+08:00\nCompleted At: 2026-12-26T17:00:01+08:00\nCommand exited with code 2.","error":"exit status 2"}
`
)

const agyTestConv = "conv-1"

type agyEnv struct {
	db   *db.DB
	ing  *Ingester
	path string
	root string
}

func newAgyEnv(t *testing.T) *agyEnv {
	t.Helper()
	// The summaries database, when a test makes one, sits beside the brain root.
	root := filepath.Join(t.TempDir(), "brain")
	database := openTestDB(t)
	ing := New(database, slog.New(slog.DiscardHandler))
	ing.AddSource(antigravitySource{root: root})
	path := filepath.Join(root, agyTestConv, ".system_generated", "logs", "transcript_full.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return &agyEnv{db: database, ing: ing, path: path, root: root}
}

func (e *agyEnv) ingest(t *testing.T, transcript string, force bool) error {
	t.Helper()
	if err := os.WriteFile(e.path, []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.ing.IngestFile(context.Background(), e.path, force)
	return err
}

// agyRun ingests one transcript into a fresh index.
func agyRun(t *testing.T, transcript string) *agyEnv {
	t.Helper()
	e := newAgyEnv(t)
	if err := e.ingest(t, transcript, false); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *agyEnv) messages(t *testing.T) []agyMsg {
	t.Helper()
	return agyMessages(t, e.db, agyTestConv)
}

func (e *agyEnv) queryStrings(t *testing.T, query string) []string {
	t.Helper()
	rows, err := e.db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *agyEnv) targets(t *testing.T) []string {
	t.Helper()
	return e.queryStrings(t, `SELECT kind || ' ' || value FROM tool_targets ORDER BY rowid`)
}

func (e *agyEnv) unparsed(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT unparsed_lines FROM ingest_state WHERE source_file = ?`, e.path).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// agyLine builds one synthesized transcript line.
func agyLine(i int, typ string, fields map[string]any) string {
	m := map[string]any{"step_index": i, "type": typ, "status": "DONE", "source": "MODEL", "created_at": "2026-12-26T09:00:00Z"}
	switch typ {
	case agyUserInput:
		m["source"] = agyUserExplicit
	case agySystemMessage:
		m["source"] = "SYSTEM"
	}
	for k, v := range fields {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func agyContent(i int, typ, content string) string {
	return agyLine(i, typ, map[string]any{"content": content})
}

func agyCalls(i int, calls ...map[string]any) string {
	return agyLine(i, agyPlannerResponse, map[string]any{"tool_calls": calls})
}

func agyCallOf(name string, args map[string]any) map[string]any {
	return map[string]any{"name": name, "args": args}
}

func assertAgyMessages(t *testing.T, got []agyMsg, want ...agyMsg) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("messages = %q\nwant %q", got, want)
	}
}

func TestAntigravitySourceIdentity(t *testing.T) {
	s := antigravitySource{root: "brain"}
	path := filepath.Join("brain", "conv-1", ".system_generated", "logs", "transcript_full.jsonl")
	if s.Name() != "antigravity" || !s.WholeFileReplay() || !s.Owns(path) || s.SessionIDFromPath(path) != "conv-1" {
		t.Errorf("name=%q replay=%v owns=%v id=%q", s.Name(), s.WholeFileReplay(), s.Owns(path), s.SessionIDFromPath(path))
	}
	if s.Owns(filepath.Join(filepath.Dir(path), "transcript.jsonl")) || s.SessionIDFromPath("elsewhere/x.jsonl") != "" {
		t.Error("claims a path that is not its own")
	}
	if roots, err := s.Roots(); err != nil || !slices.Equal(roots, []string{"brain"}) {
		t.Errorf("roots = %v, %v", roots, err)
	}
	if roots, _ := (antigravitySource{}).Roots(); len(roots) != 0 {
		t.Errorf("empty root yields roots %v", roots)
	}
}

func TestAntigravityUserText(t *testing.T) {
	const meta = "\n<ADDITIONAL_METADATA>\nThe current local time is: x.\n</ADDITIONAL_METADATA>"
	const settings = "\n<USER_SETTINGS_CHANGE>\nchanged\n</USER_SETTINGS_CHANGE>"
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	tests := []struct{ name, content, want string }{
		{"wrapper with metadata", "<USER_REQUEST>\nchange the file\n</USER_REQUEST>" + meta + settings, "change the file"},
		{"tags mentioned inside the request", "<USER_REQUEST>\nwhat is </USER_REQUEST> and <ADDITIONAL_METADATA>?\n</USER_REQUEST>" + meta,
			"what is </USER_REQUEST> and <ADDITIONAL_METADATA>?"},
		{"unknown trailing element", "<USER_REQUEST>\nhi\n</USER_REQUEST>\n<SOMETHING_ELSE>\nx\n</SOMETHING_ELSE>", "hi"},
		// SYNTHESIZED: user input without the wrapper has not been observed.
		{"no wrapper", "no wrapper <OTHER>kept</OTHER>" + meta + settings, "no wrapper <OTHER>kept</OTHER>"},
		{"no wrapper, unclosed element", "text <ADDITIONAL_METADATA> and more", "text <ADDITIONAL_METADATA> and more"},
		// SYNTHESIZED: an opener without a closer has not been observed.
		{"opener without closer", "<USER_REQUEST>\nnever closed", "never closed"},
		{"metadata only", strings.TrimPrefix(meta, "\n"), ""},
		{"private only", "<USER_REQUEST>\n<private>hidden</private>\n</USER_REQUEST>" + meta, ""},
		{"secret in the request", "<USER_REQUEST>\nuse " + secret + " now\n</USER_REQUEST>", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := agyRun(t, agyContent(0, agyUserInput, tc.content))
			got := e.messages(t)
			var turns int
			if err := e.db.QueryRow(`SELECT turn_count FROM sessions WHERE uuid = ?`, agyTestConv).Scan(&turns); err != nil {
				t.Fatal(err)
			}
			if tc.name == "secret in the request" {
				if len(got) != 1 || strings.Contains(got[0].content, secret) || !strings.HasPrefix(got[0].content, "use ") || !strings.HasSuffix(got[0].content, " now") {
					t.Fatalf("messages = %q", got)
				}
				if raw := e.queryStrings(t, `SELECT raw_json FROM messages`); strings.Contains(raw[0], secret) {
					t.Error("secret kept in raw_json")
				}
				return
			}
			if tc.want == "" {
				if len(got) != 0 || turns != 0 {
					t.Errorf("messages = %q turns = %d, want none", got, turns)
				}
				return
			}
			assertAgyMessages(t, got, agyU(tc.want))
			if turns != 1 {
				t.Errorf("turns = %d", turns)
			}
		})
	}
}

func TestAntigravityUnknownStepsAreCounted(t *testing.T) {
	e := agyRun(t, agySynthUnknownSteps)
	assertAgyMessages(t, e.messages(t), agyU("before"), agyA("after"))
	if n := e.unparsed(t); n != 3 {
		t.Errorf("unparsed = %d, want 3 (unknown type, other USER_INPUT source, malformed line)", n)
	}
}

func TestAntigravityOverCapAndPartialLines(t *testing.T) {
	long := agyContent(1, agyPlannerResponse, strings.Repeat("x", maxLineBytes))
	partial := strings.TrimSuffix(agyContent(3, agyPlannerResponse, "unfinished"), "\n")
	e := agyRun(t, agyContent(0, agyPlannerResponse, "one")+long+agyContent(2, agyPlannerResponse, "two")+partial)
	assertAgyMessages(t, e.messages(t), agyA("one"), agyA("two"))
	if n := e.unparsed(t); n != 1 {
		t.Errorf("unparsed = %d, want 1", n)
	}
	// The next pass picks the line up once it is complete.
	if err := e.ingest(t, agyContent(0, agyPlannerResponse, "one")+partial+"\n", false); err != nil {
		t.Fatal(err)
	}
	assertAgyMessages(t, e.messages(t), agyA("one"), agyA("unfinished"))
}

func TestAntigravitySystemMessages(t *testing.T) {
	report := func(sender, words string) string {
		return "The following is a <SYSTEM_MESSAGE> not actually sent by the user.\n\n<SYSTEM_MESSAGE>\n" +
			"[Message] timestamp=2026-12-26T08:33:48Z sender=" + sender + " priority=MESSAGE_PRIORITY_HIGH content=Task id " + words + "\ndone-long\n</SYSTEM_MESSAGE>"
	}
	// The fixture of sample 3ea644d0 (golden test) covers the real report shape.
	for name, tc := range map[string]struct {
		content string
		stored  bool
	}{
		"task report":            {report("conv-1/task-2", "x finished with result:"), true},
		"restart notice":         {report("system", "[Notice] All your subagents have been stopped"), false},
		"another conversation":   {report("conv-2/task-2", "x finished with result:"), false},
		"not a task number":      {report("conv-1/task-two", "x finished with result:"), false},
		"not finished":           {report("conv-1/task-2", "x is still running:"), false},
		"report quoted in prose": {"the log says [Message] sender=conv-1/task-2 content=x finished with result:", false},
	} {
		t.Run(name, func(t *testing.T) {
			e := agyRun(t, agyContent(0, agyUserInput, "<USER_REQUEST>\nq\n</USER_REQUEST>")+agyContent(1, agySystemMessage, tc.content))
			want := []agyMsg{agyU("q")}
			if tc.stored {
				want = append(want, agyRes("Task id x finished with result:\ndone-long"))
			}
			assertAgyMessages(t, e.messages(t), want...)
			var turns int
			if err := e.db.QueryRow(`SELECT turn_count FROM sessions`).Scan(&turns); err != nil {
				t.Fatal(err)
			}
			if turns != 1 || e.unparsed(t) != 0 {
				t.Errorf("turns=%d unparsed=%d", turns, e.unparsed(t))
			}
		})
	}
}

func TestAntigravityRepeatedStepKeepsBothTexts(t *testing.T) {
	e := agyRun(t, agySynthRepeatedStep)
	assertAgyMessages(t, e.messages(t), agyU("first text"), agyU("second text"))
}

func TestAntigravityToolCalls(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	// The secret starts before byte 200 of the command and ends after it.
	command := "echo " + strings.Repeat("y", 180) + " " + secret
	e := agyRun(t, agyCalls(0,
		agyCallOf("write_file", map[string]any{"Path": "/repo/a.txt", "Content": "FILE-BODY"}),
		agyCallOf("edit_file", map[string]any{"Path": "/repo/b.txt", "Target": "OLD-TEXT", "Replacement": "NEW-TEXT"}),
		agyCallOf("read_file", map[string]any{"Path": "/repo/c.txt"}),
		agyCallOf("run_command", map[string]any{"CommandLine": "ls -la"}),
		agyCallOf(agyMCPTool, map[string]any{"ServerName": "github", "ToolName": "list_issues", "Arguments": map[string]any{"q": "MCP-ARGUMENT"}}),
		agyCallOf("brand_new_tool", map[string]any{"Path": "/not/a/target"}),
		agyCallOf("read_file", map[string]any{}),
		agyCallOf("run_command", map[string]any{"CommandLine": 7}),
		agyCallOf("run_command", map[string]any{"CommandLine": command}),
	))
	got := e.messages(t)
	want := []string{
		"write_file /repo/a.txt", "edit_file /repo/b.txt", "read_file /repo/c.txt", "run_command ls -la",
		"call_mcp_tool github list_issues", "brand_new_tool", "read_file", "run_command",
	}
	if len(got) != len(want)+1 {
		t.Fatalf("messages = %q", got)
	}
	for i, w := range want {
		if got[i] != agyUse(w) {
			t.Errorf("message %d = %q, want %q", i, got[i].content, w)
		}
	}
	targets := e.targets(t)
	wantTargets := []string{
		"tool write_file", "file /repo/a.txt", "tool edit_file", "file /repo/b.txt",
		"tool read_file", "file /repo/c.txt", "tool run_command", "command ls -la",
		"tool call_mcp_tool", "tool brand_new_tool", "tool read_file", "tool run_command", "tool run_command",
	}
	if len(targets) != len(wantTargets)+1 || !slices.Equal(targets[:len(wantTargets)], wantTargets) {
		t.Errorf("targets = %q", targets)
	}
	// Nothing of the secret survives the 200-byte cut, in any stored form.
	for _, q := range []string{
		`SELECT content FROM messages`, `SELECT params_summary FROM tool_calls`, `SELECT value FROM tool_targets`,
	} {
		for _, v := range e.queryStrings(t, q) {
			if strings.Contains(v, "ghp_") {
				t.Errorf("%s: secret prefix survived in %q", q, v)
			}
			for _, body := range []string{"FILE-BODY", "OLD-TEXT", "NEW-TEXT", "MCP-ARGUMENT"} {
				if strings.Contains(v, body) {
					t.Errorf("%s: %s must not be stored: %q", q, body, v)
				}
			}
		}
	}
}

func TestAntigravityClioCallsAreDropped(t *testing.T) {
	clio := agyCallOf(agyMCPTool, map[string]any{"ServerName": "clio", "ToolName": "search", "Arguments": map[string]any{}})
	e := agyRun(t, agyCalls(0, clio, agyCallOf("run_command", map[string]any{"CommandLine": "pwd"}))+
		agyContent(1, agyGeneric, "clio result")+
		agyContent(2, agyGeneric, "pwd result, lost with it")+
		agyContent(3, agyPlannerResponse, "next step")+
		agyContent(4, agyGeneric, "kept after a model step")+
		agyCalls(5, clio)+
		agyContent(6, agyGeneric, "second clio result")+
		agyContent(7, agyUserInput, "<USER_REQUEST>\nnext turn\n</USER_REQUEST>")+
		agyContent(8, agyGeneric, "kept after a user step"))
	assertAgyMessages(t, e.messages(t),
		agyUse("run_command pwd"), agyA("next step"), agyRes("kept after a model step"),
		agyU("next turn"), agyRes("kept after a user step"))
	if got := e.targets(t); !slices.Equal(got, []string{"tool run_command", "command pwd"}) {
		t.Errorf("targets = %q", got)
	}
}

func TestAntigravityToolResults(t *testing.T) {
	const created, completed = "Created At: 2026-12-26T17:00:00+08:00", "Completed At: 2026-12-26T17:00:01Z"
	const notice = "The tool's output was truncated.\nCommand exited with code 2.\n<truncated 5 of 9 bytes from the middle of the output>"
	for name, tc := range map[string]struct{ content, want string }{
		"both time lines":      {created + "\n" + completed + "\n" + notice, notice},
		"only the first":       {created + "\nbody", created + "\nbody"},
		"only the second":      {completed + "\nbody", completed + "\nbody"},
		"wrong order":          {completed + "\n" + created + "\nbody", completed + "\n" + created + "\nbody"},
		"unparsable time":      {created + "\nCompleted At: soon\nbody", created + "\nCompleted At: soon\nbody"},
		"nothing but times":    {created + "\n" + completed, ""},
		"no newline after one": {created, created},
	} {
		t.Run(name, func(t *testing.T) {
			e := agyRun(t, agyContent(0, agyGeneric, tc.content))
			if tc.want == "" {
				assertAgyMessages(t, e.messages(t))
				return
			}
			assertAgyMessages(t, e.messages(t), agyRes(tc.want))
			if raw := e.queryStrings(t, `SELECT raw_json FROM messages`)[0]; strings.Contains(tc.content, created) && !strings.Contains(raw, created) {
				t.Errorf("raw_json lost the time line: %s", raw)
			}
		})
	}

	t.Run("non-zero exit code on an ERROR step", func(t *testing.T) {
		assertAgyMessages(t, agyRun(t, agySynthErrorExitCode).messages(t), agyRes("Command exited with code 2."))
	})
	t.Run("error used when content is empty", func(t *testing.T) {
		// SYNTHESIZED: every captured ERROR step also had content.
		e := agyRun(t, agyLine(0, agyGeneric, map[string]any{"status": "ERROR", "error": "denied"}))
		assertAgyMessages(t, e.messages(t), agyRes("denied"))
	})
	t.Run("output.txt is never read", func(t *testing.T) {
		e := newAgyEnv(t)
		out := filepath.Join(e.root, agyTestConv, ".system_generated", "steps", "0", "output.txt")
		if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, []byte("MARKERWORD\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := e.ingest(t, agyContent(0, agyGeneric, "short"), false); err != nil {
			t.Fatal(err)
		}
		assertAgyMessages(t, e.messages(t), agyRes("short"))
		if raw := e.queryStrings(t, `SELECT raw_json FROM messages`)[0]; strings.Contains(raw, "MARKERWORD") {
			t.Error("output.txt reached raw_json")
		}
	})
}

// agySnapshot is every row a refused pass must leave alone.
func agySnapshot(t *testing.T, e *agyEnv) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT seq || '|' || role || '|' || content || '|' || raw_json FROM messages ORDER BY seq`,
		`SELECT uuid || '|' || turn_count || '|' || started_at || '|' || ended_at || '|' || title FROM sessions`,
		`SELECT model || '|' || input_tokens || '|' || output_tokens || '|' || total_tokens FROM session_usage`,
		`SELECT last_size || '|' || last_mtime || '|' || last_byte_offset || '|' || tail_fingerprint || '|' || last_ingested_at || '|' || usage_skipped FROM ingest_state`,
	} {
		out = append(out, e.queryStrings(t, q)...)
	}
	return out
}

func TestAntigravityLostBeginning(t *testing.T) {
	original := agyContent(0, agyUserInput, "<USER_REQUEST>\nfirst turn\n</USER_REQUEST>") +
		agyLine(1, agyPlannerResponse, map[string]any{"content": "first answer", "model": "m", "input_tokens": 3, "output_tokens": 4, "response_id": "r1"})
	for name, force := range map[string]bool{"incremental": false, "forced": true} {
		t.Run(name, func(t *testing.T) {
			e := newAgyEnv(t)
			if err := e.ingest(t, original, false); err != nil {
				t.Fatal(err)
			}
			before := agySnapshot(t, e)
			for _, lost := range []string{
				agySynthLostBeginning,
				// Cut mid-line, as a byte slice would be.
				"content\":\"tail of a line\"}\n" + agySynthLostBeginning,
			} {
				err := e.ingest(t, lost, force)
				if err == nil || !strings.Contains(err.Error(), "step_index 40") {
					t.Fatalf("err = %v, want a refusal", err)
				}
				if after := agySnapshot(t, e); !slices.Equal(before, after) {
					t.Errorf("rows changed:\n%q\n%q", before, after)
				}
			}
		})
	}
	t.Run("nothing indexed yet", func(t *testing.T) {
		var log strings.Builder
		e := newAgyEnv(t)
		e.ing.log = slog.New(slog.NewTextHandler(&log, nil))
		if err := e.ingest(t, agySynthLostBeginning, false); err != nil {
			t.Fatal(err)
		}
		assertAgyMessages(t, e.messages(t), agyU("later turn"), agyA("later answer"))
		if !strings.Contains(log.String(), "does not start at step 0") {
			t.Errorf("no warning logged: %s", log.String())
		}
	})
}

type agyUsageRow struct {
	model                                  string
	input, output, cacheRead, total, other int64
	categories                             string
}

func agyUsageRows(t *testing.T, database *db.DB, uuid string) []agyUsageRow {
	t.Helper()
	rows, err := database.Query(`SELECT source, model, input_tokens, output_tokens, cache_read_tokens, total_tokens,
		cache_creation_tokens + reasoning_tokens + tool_tokens, COALESCE(categories_json,'')
		FROM session_usage WHERE session_uuid = ? ORDER BY model`, uuid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []agyUsageRow
	for rows.Next() {
		var source string
		var r agyUsageRow
		if err := rows.Scan(&source, &r.model, &r.input, &r.output, &r.cacheRead, &r.total, &r.other, &r.categories); err != nil {
			t.Fatal(err)
		}
		if source != model.SourceAntigravity {
			t.Errorf("source = %q", source)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Totals summed by hand from the PLANNER_RESPONSE lines of each fixture.
func TestAntigravityFixtureUsage(t *testing.T) {
	database := openTestDB(t)
	ing := New(database, nil)
	ing.AddSource(antigravitySource{root: agyFixtureBrain})
	ingest := func() {
		if _, err := ing.IngestAll(context.Background(), t.TempDir(), true); err != nil {
			t.Fatal(err)
		}
	}
	ingest()
	// {input, output, cache read, total = input + output + cache read}
	want := map[string][4]int64{
		agyMultiChunkConv:                      {266120, 1063, 119538, 386721},
		"3aa3a3ef-9a2b-42f0-9340-42b33d90cfe1": {12761, 58, 0, 12819},
		"3ea644d0-c636-43df-846f-eee46c4b27f6": {20284, 828, 33215, 54327},
		agyContinuedConv:                       {30174, 509, 21182, 51865},
		"a3cc19a0-bb0e-4413-8b8e-cad9d08bdf37": {15388, 273, 10554, 26215},
		"a70993e1-a7ee-4d56-870f-4426d4640059": {21154, 127, 12769, 34050},
		agyInteractiveConv:                     {26230, 1327, 65563, 93120},
		"adb32913-130e-420c-accb-1d10e4799d38": {12044, 200, 0, 12244},
		"ca1373b0-9fc8-4776-b829-a02ebcb8a3d5": {18337, 433, 22895, 41665},
		"cc77c385-cd6c-4bf8-a80e-1874d1cc9f85": {15118, 155, 10558, 25831},
		"e18d3964-5a63-44c8-8076-3316a2ff18c7": {19325, 649, 30880, 50854},
	}
	check := func() {
		for conv, w := range want {
			got := agyUsageRows(t, database, conv)
			row := agyUsageRow{model: "gemini-4-neon-high", input: w[0], output: w[1], cacheRead: w[2], total: w[3]}
			if !slices.Equal(got, []agyUsageRow{row}) {
				t.Errorf("%s usage = %+v, want %+v", conv[:8], got, row)
			}
		}
	}
	check()
	ingest() // identical rows the second time
	check()
}

func TestAntigravityUsageEdges(t *testing.T) {
	step := func(i int, fields map[string]any) string { return agyLine(i, agyPlannerResponse, fields) }
	tokens := func(mdl, id string, in, cache, out int) map[string]any {
		m := map[string]any{"input_tokens": in, "cache_read_tokens": cache, "output_tokens": out}
		if mdl != "" {
			m["model"] = mdl
		}
		if id != "" {
			m["response_id"] = id
		}
		return m
	}
	extra := tokens("b", "r3", 100, 0, 1)
	extra["thinking_tokens"] = 9
	e := agyRun(t,
		step(0, tokens("a", "r1", 1000, 1000, 1000))+ // replaced by step 1
			step(1, tokens("a", "r1", 2568, 9826, 60))+
			step(2, tokens("a", "r2", 1, 2, 3))+
			step(3, extra)+
			step(4, tokens("b", "", 7, 7, 7))+ // no response_id: skipped
			step(5, map[string]any{"model": "b", "response_id": "r4"})+ // no token fields: skipped
			step(6, tokens("", "r5", 5, 0, 5)))
	want := []agyUsageRow{
		{model: "(unknown)", input: 5, output: 5, total: 10},
		{model: "a", input: 2569, output: 63, cacheRead: 9828, total: 12460},
		{model: "b", input: 100, output: 1, total: 101, categories: `{"thinking_tokens":9}`},
	}
	if got := agyUsageRows(t, e.db, agyTestConv); !slices.Equal(got, want) {
		t.Errorf("usage = %+v\nwant %+v", got, want)
	}
	var skipped, unmapped int
	if err := e.db.QueryRow(`SELECT usage_skipped, usage_unmapped FROM ingest_state`).Scan(&skipped, &unmapped); err != nil {
		t.Fatal(err)
	}
	if skipped != 2 || unmapped != 1 {
		t.Errorf("skipped=%d unmapped=%d, want 2 and 1", skipped, unmapped)
	}
	// A replay replaces the counters with its own result rather than adding to them.
	grown := string(readFixture(t, e.path)) + step(7, tokens("a", "r6", 1, 1, 1))
	if err := e.ingest(t, grown, false); err != nil {
		t.Fatal(err)
	}
	if err := e.db.QueryRow(`SELECT usage_skipped, usage_unmapped FROM ingest_state`).Scan(&skipped, &unmapped); err != nil {
		t.Fatal(err)
	}
	if skipped != 2 || unmapped != 1 {
		t.Errorf("after a replay skipped=%d unmapped=%d, want 2 and 1", skipped, unmapped)
	}
}
