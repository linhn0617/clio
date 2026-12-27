package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/ingest"
)

type row = map[string]any

func typed(min int, content any, extra ...row) row {
	r := row{
		"type": "user", "sessionId": "cur-11111", "cwd": "/p",
		"timestamp": fmt.Sprintf("2026-12-01T10:%02d:00.000Z", min),
		"message":   row{"role": "user", "content": content},
	}
	for _, e := range extra {
		for k, v := range e {
			r[k] = v
		}
	}
	return r
}

func queued(min int, prompt, kind string) row {
	return row{
		"type": "attachment", "sessionId": "cur-11111",
		"timestamp":  fmt.Sprintf("2026-12-01T10:%02d:00.000Z", min),
		"attachment": row{"type": "queued_command", "commandMode": "prompt", "prompt": prompt, "origin": row{"kind": kind}},
	}
}

func writeTranscript(t *testing.T, rows ...row) string {
	t.Helper()
	var b strings.Builder
	for _, r := range rows {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		// Claude Code writes compact JSON with "type" among the keys.
		b.Write(line)
		b.WriteByte('\n')
	}
	path := filepath.Join(t.TempDir(), "cur-11111.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// recallHistory is a temp index holding one earlier session of /p.
func recallHistory(t *testing.T) {
	t.Helper()
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	if err := os.MkdirAll(filepath.Join(xdg, "clio"), 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(xdg, "clio", "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().Unix()
	if _, err := d.Exec(`INSERT INTO sessions(uuid, project_path, source_file, ended_at, turn_count, title) VALUES ('prev-0000','/p','a.jsonl',?,2,'Previous work')`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO messages(session_uuid, seq, ts, role, content, raw_json) VALUES ('prev-0000',0,?,'assistant','prev closing','{}')`, now); err != nil {
		t.Fatal(err)
	}
}

func compactHook(path string) recallHook {
	return recallHook{Cwd: "/p", SessionID: "cur-11111", Source: "compact", TranscriptPath: path}
}

func output(h recallHook) string { return recallOutput(h, "/p", "14d", 5, 600, false) }

func wantAll(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q\n---\n%s", w, got)
		}
	}
}

func wantNone(t *testing.T, got string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(got, w) {
			t.Errorf("should not contain %q\n---\n%s", w, got)
		}
	}
}

func TestRecallCompactQuotesOwnMessages(t *testing.T) {
	recallHistory(t)
	path := writeTranscript(t,
		typed(0, "build the importer\nwithout touching the schema"),
		row{"type": "assistant", "message": row{"role": "assistant", "content": "assistant words"}},
		typed(1, []row{{"type": "text", "text": "never push to main"}}),
		queued(2, "stop after the tests pass", "human"),
		typed(3, "use tabs", row{"origin": row{"kind": "human"}, "promptSource": "typed"}),
	)
	got := output(compactHook(path))
	wantAll(t, got, "build the importer without touching the schema", "never push to main",
		"stop after the tests pass", "use tabs", "cur-1111", "read_session", "prev closing")
	wantNone(t, got, "assistant words")
	a, b, c := strings.Index(got, "build the importer"), strings.Index(got, "never push"), strings.Index(got, "use tabs")
	if !(a < b && b < c) || c > strings.Index(got, "recent activity in") {
		t.Errorf("want the first request, then later ones oldest first, above the digest\n%s", got)
	}
}

// Only a compaction adds anything: the other starts print the digest unchanged.
func TestRecallOtherSourcesUnchanged(t *testing.T) {
	recallHistory(t)
	path := writeTranscript(t, typed(0, "build the importer"))
	for _, src := range []string{"startup", "resume", "clear", "fork", ""} {
		h := compactHook(path)
		h.Source = src
		want := recallDigest(h, "/p", "14d", 5, 600, false)
		if got := output(h); got != want || want == "" {
			t.Errorf("source %q: output changed\n%s", src, got)
		}
	}
	want := recallDigest(compactHook(path), "/p", "14d", 5, 600, false)
	if got := output(compactHook(path)); !strings.HasSuffix(got, "\n"+want) || got == want {
		t.Errorf("compaction must add its section and keep the digest byte for byte\n%s", got)
	}
}

func TestRecallCompactExcludesWhatTheUserDidNotType(t *testing.T) {
	cases := map[string]row{
		"slash command":      typed(1, "<command-name>/compact</command-name>\n<command-message>compact</command-message>\n<command-args>NOISE</command-args>"),
		"bare slash":         typed(1, "/NOISE"),
		"command output":     typed(1, "<local-command-stdout>NOISE</local-command-stdout>"),
		"bash mode":          typed(1, "<bash-input>NOISE</bash-input>"),
		"interrupt":          typed(1, "[Request interrupted by user for NOISE]"),
		"tool result":        typed(1, []row{{"type": "tool_result", "tool_use_id": "t1", "content": "NOISE"}}),
		"meta":               typed(1, "NOISE", row{"isMeta": true}),
		"sidechain":          typed(1, "NOISE", row{"isSidechain": true}),
		"subagent message":   typed(1, "NOISE", row{"origin": row{"kind": "peer"}, "isMeta": false}),
		"task notification":  typed(1, "NOISE", row{"origin": row{"kind": "task-notification"}}),
		"system prompt":      typed(1, "NOISE", row{"promptSource": "system"}),
		"agent-message":      typed(1, "<agent-message from=\"a\">\nNOISE\n</agent-message>"),
		"system reminder":    typed(1, "<system-reminder>\nNOISE\n</system-reminder>"),
		"compact summary":    typed(1, "This session is being continued: NOISE", row{"isCompactSummary": true, "isVisibleInTranscriptOnly": true}),
		"unflagged summary":  typed(1, "This session is being continued from a previous conversation NOISE"),
		"queued from agent":  queued(1, "NOISE", "peer"),
		"queued task report": queued(1, "NOISE", "task-notification"),
		"private block":      typed(1, "<private>NOISE</private>"),
	}
	for name, noise := range cases {
		t.Run(name, func(t *testing.T) {
			recallHistory(t)
			got := output(compactHook(writeTranscript(t, typed(0, "the real request"), noise)))
			wantAll(t, got, "the real request")
			wantNone(t, got, "NOISE")
		})
	}
}

func TestRecallCompactCapsLength(t *testing.T) {
	recallHistory(t)
	rows := []row{typed(0, "FIRST "+strings.Repeat("驗", 5000))}
	for i := 1; i <= 40; i++ {
		rows = append(rows, typed(i, fmt.Sprintf("msg-%02d %s", i, strings.Repeat("x", 900))))
	}
	h := compactHook(writeTranscript(t, rows...))
	got := output(h)
	section := strings.TrimSuffix(got, "\n"+recallDigest(h, "/p", "14d", 5, 600, false))
	if n := len([]rune(section)); n > compactMaxChars || section == got {
		t.Fatalf("section is %d runes, cap %d\n%s", n, compactMaxChars, got)
	}
	wantAll(t, section, "FIRST ", "msg-40", "… [truncated]", "not shown")
	wantNone(t, section, "msg-01 ", strings.Repeat("驗", compactFirstRunes+1), strings.Repeat("x", compactLaterRunes+1))
}

// A digest already near the hook limit is left whole: the section takes only
// the room that remains, and none when too little does.
func TestRecallCompactNeverExceedsHookLimit(t *testing.T) {
	rows := []row{typed(0, "FIRST "+strings.Repeat("y", 900))}
	for i := 1; i <= 8; i++ {
		rows = append(rows, typed(i, fmt.Sprintf("msg-%d %s", i, strings.Repeat("x", 400))))
	}
	path := writeTranscript(t, rows...)
	for _, c := range []struct {
		closing int
		section bool
	}{{7000, true}, {9000, false}} {
		t.Run(fmt.Sprint(c.closing), func(t *testing.T) {
			recallHistory(t)
			closing := strings.Repeat("z", c.closing)
			setClosing(t, closing)
			run := func(f func(recallHook, string, string, int, int, bool) string) string {
				return f(compactHook(path), "/p", "14d", 5, c.closing, false)
			}
			digest, got := run(recallDigest), run(recallOutput)
			if n := len([]rune(got)); n > recallMaxChars {
				t.Errorf("output is %d runes, cap %d", n, recallMaxChars)
			}
			for _, w := range []string{closing, "Recent sessions", "Previous work"} {
				if !strings.Contains(digest, w) {
					t.Fatalf("fixture digest lost %.20q", w)
				}
			}
			if !strings.HasSuffix(got, digest) {
				t.Errorf("digest must survive byte for byte")
			}
			if has := strings.Contains(got, "FIRST "); has != c.section {
				t.Errorf("section present = %v, want %v", has, c.section)
			}
		})
	}
}

// setClosing replaces the earlier session's closing message in the temp index.
func setClosing(t *testing.T, text string) {
	t.Helper()
	d, err := db.Open(filepath.Join(os.Getenv("XDG_DATA_HOME"), "clio", "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`UPDATE messages SET content = ? WHERE session_uuid = 'prev-0000'`, text); err != nil {
		t.Fatal(err)
	}
}

// Made-up credentials in the shapes the redaction rules know.
const (
	fakeGitHubToken = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	fakeAPIKey      = "sk-abcdefghijklmnopqrstuvwxyz0123"
)

func TestRecallCompactRedactsSecrets(t *testing.T) {
	recallHistory(t)
	got := output(compactHook(writeTranscript(t,
		typed(0, "deploy with "+fakeGitHubToken),
		typed(1, []row{{"type": "text", "text": "the key is " + fakeAPIKey}}),
		queued(2, "again "+fakeGitHubToken+" now", "human"),
	)))
	wantAll(t, got, "deploy with [REDACTED:", "the key is [REDACTED:", "again [REDACTED:")
	wantNone(t, got, fakeGitHubToken, fakeAPIKey)
}

// splitToken hides a token from the redaction rules until the terminal
// sequence inside it is stripped for printing.
func splitToken(tok string) string { return tok[:12] + "\x1b[0m" + tok[12:] }

func TestRecallCompactRedactsAfterStrippingControls(t *testing.T) {
	recallHistory(t)
	got := output(compactHook(writeTranscript(t,
		typed(0, "deploy with "+splitToken(fakeGitHubToken)),
		queued(1, "the key is "+splitToken(fakeAPIKey), "human"),
	)))
	wantAll(t, got, "deploy with [REDACTED:", "the key is [REDACTED:")
	wantNone(t, got, fakeGitHubToken, fakeAPIKey)
}

// The closing excerpt comes from the index, which holds what ingest could not
// recognise while the sequence split it.
func TestRecallClosingRedactsAfterStrippingControls(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	projects := t.TempDir()
	for _, dir := range []string{filepath.Join(xdg, "clio"), filepath.Join(projects, "-p")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(writeTranscript(t, typed(0, "go"), row{
		"type": "assistant", "sessionId": "cur-11111", "cwd": "/p", "timestamp": "2026-12-01T10:01:00.000Z",
		"message": row{"role": "assistant", "content": "done, token " + splitToken(fakeGitHubToken)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(projects, "-p", "cur-11111.jsonl")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(xdg, "clio", "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ingest.New(d, discardLogger()).IngestFile(t.Context(), src, false); err != nil {
		t.Fatal(err)
	}
	d.Close()
	got := recallDigest(recallHook{}, "/p", "3650d", 5, 600, false)
	wantAll(t, got, "Last session left off", "done, token [REDACTED:")
	wantNone(t, got, fakeGitHubToken)
}

// controlCases pair text that mixes a secret with control sequences with what
// must and must not be printed of it. Each is one that some fixed order of
// stripping and redacting gets wrong.
var controlCases = map[string]struct {
	text         string
	want, unwant []string
}{
	"private block closed inside an unterminated OSC": {
		"start <private>HIDDEN \x1b]0;title </private> end",
		[]string{"start"}, []string{"HIDDEN"},
	},
	"control character glued to a token": {
		"start foo\r" + fakeGitHubToken,
		[]string{"start foo", "[REDACTED:github-token]"}, []string{fakeGitHubToken},
	},
	"private key ended inside an unterminated OSC": {
		"start -----BEGIN PRIVATE KEY-----\nFAKEKEYBODY\n\x1b]0;title\n-----END PRIVATE KEY-----",
		[]string{"start", "[REDACTED:private-key]"}, []string{"FAKEKEYBODY"},
	},
	"escaped control inside JSON": {
		`start {"note":"` + fakeGitHubToken[:12] + `\u007f` + fakeGitHubToken[12:] + `"}`,
		[]string{"start", "[REDACTED:github-token]"}, []string{fakeGitHubToken},
	},
	"JSON that only parses once stripped": {
		"start {\"a\":\"\x1b[0m\",\"note\":\"" + fakeGitHubToken[:12] + `\u007f` + fakeGitHubToken[12:] + `"}`,
		[]string{"start", "[REDACTED:github-token]"}, []string{fakeGitHubToken},
	},
	"split past the length that already reads as a token": {
		"start " + fakeGitHubToken[:30] + "\x1b[0m" + fakeGitHubToken[30:] + " end",
		[]string{"start", "[REDACTED:github-token]", "end"}, []string{fakeGitHubToken[30:]},
	},
	"coloured token glued to a word": {
		"start foo\x1b[31m" + fakeGitHubToken + "\x1b[0m end",
		[]string{"start foo", "[REDACTED:github-token]", "end"}, []string{fakeGitHubToken},
	},
	"split token glued to a word": {
		"start foo\x1b[31m" + splitToken(fakeGitHubToken) + " end",
		[]string{"start foo", "[REDACTED:github-token]", "end"}, []string{fakeGitHubToken},
	},
	"private tag split by a sequence": {
		"start <pri\x1b[0mvate>HIDDEN</private> end",
		[]string{"start", "end"}, []string{"HIDDEN"},
	},
	"no secret": {
		"start \x1b[1;31mred\x1b[0m\r\nnext\x07 line",
		[]string{"start red next line"}, []string{"\x1b", "[0m", "REDACTED"},
	},
}

func TestRecallCompactRedactsAroundControls(t *testing.T) {
	for name, c := range controlCases {
		t.Run(name, func(t *testing.T) {
			recallHistory(t)
			got := output(compactHook(writeTranscript(t, typed(0, c.text), queued(1, "later "+c.text, "human"))))
			wantAll(t, got, "later start")
			wantAll(t, got, c.want...)
			wantNone(t, got, c.unwant...)
		})
	}
}

// The closing excerpt goes through ingest first, as in real use.
func TestRecallClosingRedactsAroundControls(t *testing.T) {
	for name, c := range controlCases {
		t.Run(name, func(t *testing.T) {
			indexTranscript(t, typed(0, "go"), row{
				"type": "assistant", "sessionId": "cur-11111", "cwd": "/p", "timestamp": "2026-12-01T10:01:00.000Z",
				"message": row{"role": "assistant", "content": c.text},
			})
			got := recallDigest(recallHook{}, "/p", "3650d", 5, 600, false)
			wantAll(t, got, "Last session left off")
			wantAll(t, got, c.want...)
			wantNone(t, got, c.unwant...)
		})
	}
}

// The index holds the text as typed, sequences included, so that is what finds
// the seq, while the quote shows the text without them.
func TestRecallCompactFindsSeqOfMessageWithControls(t *testing.T) {
	path := indexTranscript(t,
		typed(0, "build the \x1b[1mimporter\x1b[0m"),
		row{"type": "assistant", "sessionId": "cur-11111", "cwd": "/p", "message": row{"role": "assistant", "content": "ok"}},
		typed(1, "never \x1b[31mpush\x1b[0m to main"),
	)
	got := output(compactHook(path))
	wantAll(t, got, "seq 0: build the importer\n", "seq 2: never push to main\n")
	wantNone(t, got, "\x1b", "[31m")
}

// indexTranscript writes rows as a session of /p, ingests it into a temp index
// and returns the transcript's path.
func indexTranscript(t *testing.T, rows ...row) string {
	t.Helper()
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	projects := t.TempDir()
	for _, dir := range []string{filepath.Join(xdg, "clio"), filepath.Join(projects, "-p")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(writeTranscript(t, rows...))
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(projects, "-p", "cur-11111.jsonl")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(xdg, "clio", "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, _, err := ingest.New(d, discardLogger()).IngestFile(t.Context(), src, false); err != nil {
		t.Fatal(err)
	}
	return src
}

func TestRecallCompactPointsAtIndexedMessages(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	projects := t.TempDir()
	src := writeTranscript(t,
		typed(0, "build the importer"),
		row{"type": "assistant", "sessionId": "cur-11111", "cwd": "/p", "message": row{"role": "assistant", "content": "ok"}},
		typed(1, "never push to main"),
	)
	if err := os.MkdirAll(filepath.Join(xdg, "clio"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(projects, "-p"), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	indexed := filepath.Join(projects, "-p", "cur-11111.jsonl")
	if err := os.WriteFile(indexed, data, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(xdg, "clio", "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ingest.New(d, discardLogger()).IngestFile(t.Context(), indexed, false); err != nil {
		t.Fatal(err)
	}
	d.Close()
	// A message written after the last index pass is still quoted, without a seq.
	f, err := os.OpenFile(indexed, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(typed(2, "not indexed yet"))
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()

	got := output(compactHook(indexed))
	wantAll(t, got, "seq 0: build the importer", "seq 2: never push to main", ": not indexed yet")
	wantNone(t, got, "seq 3")
}

// The section is best effort: whatever goes wrong, the digest still prints.
func TestRecallCompactFailureKeepsDigest(t *testing.T) {
	recallHistory(t)
	garbage := filepath.Join(t.TempDir(), "bad.jsonl")
	if err := os.WriteFile(garbage, []byte("{\"type\":\"user\" nonsense\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "/nonexistent/x.jsonl", t.TempDir(), garbage, os.DevNull} {
		h := compactHook(path)
		want := recallDigest(h, "/p", "14d", 5, 600, false)
		if got := output(h); got != want || !strings.Contains(got, "prev closing") {
			t.Errorf("path %q: want the plain digest, got\n%s", path, got)
		}
	}
}

// A first-ever session of a project has no history, and a missing index has no
// pointers, but the transcript is still there.
func TestRecallCompactWithoutHistory(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "nowhere"))
	got := output(compactHook(writeTranscript(t, typed(0, "build the importer"))))
	wantAll(t, got, "build the importer")
	wantNone(t, got, "seq ", "recent activity")
}

// The command itself, fed a hook payload on stdin, exits cleanly.
func TestRecallCommandCompactPayload(t *testing.T) {
	recallHistory(t)
	payload, err := json.Marshal(row{"cwd": "/p", "session_id": "cur-11111", "source": "compact",
		"transcript_path": writeTranscript(t, typed(0, "build the importer"))})
	if err != nil {
		t.Fatal(err)
	}
	in, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = inW.Write(payload)
	_ = inW.Close()
	oldIn, oldOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = in, out
	cmd := newRecallCmd()
	cmd.SetArgs([]string{"--project", "/p"})
	err = cmd.Execute()
	os.Stdin, os.Stdout = oldIn, oldOut
	_ = out.Close()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(outR)
	wantAll(t, string(got), "build the importer", "prev closing")
}
