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
	"unicode"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/ingest"
	"github.com/linhn0617/clio/internal/sessions"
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

// Made-up credentials that are only ever written split by a control code.
const (
	fakeSlackHead, fakeSlackTail   = "xoxb-1234567890-1234567890-", "abcdefghijklmnopqrstuvwx"
	fakeGoogleHead, fakeGoogleTail = "AIzaabcdefghijklmnopqrst", "uvwxyz012345678"
)

// The notices printed in place of text that is not safe to quote.
const (
	hiddenOne     = "(messages not shown because they contain terminal control codes or exceed 1 MB: 1)"
	hiddenClosing = "(not shown: may contain a secret)"
)

// controlCases are texts whose control codes keep a secret from the redaction
// rules, before or after a terminal would have removed them. All are left out.
var controlCases = map[string]struct {
	text   string
	unwant []string
}{
	"JSON whose escaped colour touches a token": {
		`start {"log":"\u001b[31mghp_abcdefghijklmnopqrstuvwxyz0123456789\u001b[0m"}`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"charset sequence before a token": {
		"start \x1b(Bghp_abcdefghijklmnopqrstuvwxyz0123456789 end",
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"token split after a dash": {
		"start " + fakeSlackHead + "\x1b[0m" + fakeSlackTail + " end",
		[]string{"xoxb-1234567890", "abcdefghijklmnopqrstuvwx"},
	},
	"private opener split, closer inside an OSC": {
		"start <pri\x1b[0mvate>HIDDEN \x1b]0;t </private> end", []string{"HIDDEN"},
	},
	"private closer split by an OSC": {
		"start <private>HIDDEN</private\x1b]0;t> end", []string{"HIDDEN"},
	},
	"private closer inside an OSC": {
		"start <private>HIDDEN \x1b]0;title </private\x1b[0m> end", []string{"HIDDEN"},
	},
	"private key with a split BEGIN line": {
		"start -----BEGIN PRI\x1b[0mVATE KEY-----\nFAKEKEYBODY\n-----END PRIVATE KEY----- end",
		[]string{"FAKEKEYBODY"},
	},
	"private key with a split END line": {
		"start -----BEGIN PRIVATE KEY-----\nFAKEKEYBODY\n-----END PRI\x1b[0mVATE KEY----- end",
		[]string{"FAKEKEYBODY"},
	},
	"private key whose END line an OSC swallows": {
		"start -----BEGIN PRI\x1b[0mVATE KEY-----\nFAKEKEYBODY\n\x1b]0;title\n-----END PRIVATE KEY-----",
		[]string{"FAKEKEYBODY"},
	},
	"token split and glued to a word": {
		"start " + fakeGoogleHead + "\x1b[1m" + fakeGoogleTail + "\x1b[0mword",
		[]string{"AIzaabcdefghij", "uvwxyz012345678"},
	},
	"colour between a key and its quoted value": {
		"start DB_PASSWORD=\x1b[1;32m\"hunter2secret\"", []string{"hunter2", "secret\""},
	},
	"escaped colour between a key and its quoted value": {
		`start DB_PASSWORD=\x1b[1;32m"hunter2secret"`, []string{"hunter2", "secret\""},
	},
	"colour and a space between a key and its quoted value": {
		"start DB_PASSWORD=\x1b[1;32m \"hunter2secret\"", []string{"hunter2", "secret\""},
	},
	"colour between a key and a quoted value that starts with !": {
		"start DB_PASSWORD=\x1b[1;32m\"!hunter2secret\"", []string{"hunter2", "secret\""},
	},
	"colour between a key and a quoted value that starts with ?!": {
		"start DB_PASSWORD=\x1b[1;32m\"?!hunter2secret\"", []string{"hunter2", "secret\""},
	},
	"incomplete CSI before a token": {
		"start \x1b[31ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"token split by a reset": {
		"start ghp_abcdefgh\x1b[0mijklmnopqrstuvwxyz0123456789 end",
		[]string{"ghp_abcdefgh", "ijklmnopqrstuvwxyz0123456789"},
	},
	"token split past the length that already reads as one": {
		"start ghp_abcdefghijklmnopqrstuvwxyz\x1b[0m0123456789 end",
		[]string{"ghp_abcdefgh", "0123456789"},
	},
	"split token glued to a word": {
		"start foo\x1b[31mghp_abcdefgh\x1b[0mijklmnopqrstuvwxyz0123456789 end",
		[]string{"ghp_abcdefgh", "ijklmnopqrstuvwxyz0123456789"},
	},
	"carriage return before a token": {
		"start foo\rghp_abcdefghijklmnopqrstuvwxyz0123456789",
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"escaped DEL inside JSON": {
		`start {"note":"ghp_abcdefgh\u007fijklmnopqrstuvwxyz0123456789"}`,
		[]string{"ghp_abcdefgh", "ijklmnopqrstuvwxyz0123456789"},
	},
	"JSON that a raw sequence keeps from parsing": {
		"start {\"a\":\"\x1b[0m\",\"note\":\"" + `ghp_abcdefgh\u007fijklmnopqrstuvwxyz0123456789"}`,
		[]string{"ghp_abcdefgh", "ijklmnopqrstuvwxyz0123456789"},
	},
	"C1 introducer": {
		"start \u009b31mghp_abcdefghijklmnopqrstuvwxyz0123456789",
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"hex escape": {
		`start \X1B[31mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"octal escape": {
		`start \033[31mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"short escape": {
		`start \e[31mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"escaped C1": {
		`start \u009B31mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"braced escape": {
		`start \u{1b}[31mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"caret notation": {
		`start ^[[31mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"braced zero, \\u": {
		`start ghp_abcdefgh\u{0}ijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefgh", "ijklmnopqrstuvwxyz0123456789"},
	},
	"braced zeros, \\x": {
		`start ghp_abcdefgh\x{00}ijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefgh", "ijklmnopqrstuvwxyz0123456789"},
	},
	"octal C1": {
		`start \23331mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"octal C1 that a year could start with": {
		`start \205ghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"octal C1 at the end, first": {
		`start ghp_abcdefghijklmnopqrstuvwxyz0123456789 \200`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"octal C1 at the end, last": {
		`start ghp_abcdefghijklmnopqrstuvwxyz0123456789 \207`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"short octal escape, charset": {
		`start \33(Bghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"short octal escape, title": {
		`start \33]0;t\7ghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"short octal escape at the end": {
		`start ghp_abcdefghijklmnopqrstuvwxyz0123456789 \33`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"caret notation with colons": {
		`start ^[[38:5:196mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"caret notation with a < parameter": {
		`start ^[[<0;1;1Mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"caret notation with a = parameter": {
		`start ^[[=1hghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"caret notation with a > parameter": {
		`start ^[[>4;2mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"caret notation, charset": {
		`start ^[(Bghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"short octal escape, colour": {
		`start \33[31mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"octal DEL": {
		`start ghp_abcdefgh\177ijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefgh", "ijklmnopqrstuvwxyz0123456789"},
	},
	"long unicode escape": {
		`start \U0000001b[31mghp_abcdefghijklmnopqrstuvwxyz0123456789`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"short escape at the end": {
		`start ghp_abcdefghijklmnopqrstuvwxyz0123456789 \e`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"escape that only decoding JSON reveals": {
		`start {"a":"\u005cu001b[31mghp_abcdefghijklmnopqrstuvwxyz0123456789"}`,
		[]string{"ghp_abcdefghijkl", "mnopqrstuvwxyz0123456789"},
	},
	"no secret": {
		"start \x1b[1;31mred\x1b[0m\r\nnext\x07 line", []string{"red", "next"},
	},
}

func wantNoControls(t *testing.T, got string) {
	t.Helper()
	for _, r := range got {
		if unicode.IsControl(r) && r != '\n' {
			t.Errorf("control character %U in the output\n---\n%q", r, got)
			return
		}
	}
}

func TestRecallCompactLeavesOutControlCodes(t *testing.T) {
	for name, c := range controlCases {
		t.Run(name, func(t *testing.T) {
			recallHistory(t)
			got := output(compactHook(writeTranscript(t, typed(0, "the task"), queued(1, c.text, "human"), typed(2, "the latest"))))
			wantAll(t, got, "the task", "the latest", hiddenOne, "prev closing")
			wantNone(t, got, c.unwant...)
			wantNone(t, got, "start")
			wantNoControls(t, got)
		})
	}
}

// The closing excerpt goes through ingest first, as in real use.
func TestRecallClosingLeavesOutControlCodes(t *testing.T) {
	for name, c := range controlCases {
		t.Run(name, func(t *testing.T) {
			got := closingDigest(t, c.text)
			wantAll(t, got, "Last session left off", hiddenClosing, "Recent sessions")
			wantNone(t, got, c.unwant...)
			wantNone(t, got, "start")
			wantNoControls(t, got)
		})
	}
}

// closingDigest is the digest of a project whose one session ended with text.
func closingDigest(t *testing.T, text string) string {
	t.Helper()
	indexTranscript(t, typed(0, "go"), row{
		"type": "assistant", "sessionId": "cur-11111", "cwd": "/p", "timestamp": "2026-12-01T10:01:00.000Z",
		"message": row{"role": "assistant", "content": text},
	})
	return recallDigest(recallHook{}, "/p", "3650d", 5, 600, false)
}

// Text without control codes is quoted as written, white space aside, however
// close it comes to looking like an escape.
func TestRecallQuotesTextWithoutControlCodes(t *testing.T) {
	cases := map[string]struct{ text, want string }{
		"CJK and emoji":     {"把匯入器做完 🙂 不要動 schema", "把匯入器做完 🙂 不要動 schema"},
		"newline and tab":   {"one\n\ttwo\r\nthree", "one two three"},
		"code":              {"run `go test ./...` then `x := a[0]`", "run `go test ./...` then `x := a[0]`"},
		"JSON":              {`use {"a":"line\nnext\ttab \"q\"","n":[1,2]} as is`, `use {"a":"line\nnext\ttab \"q\"","n":[1,2]} as is`},
		"escapes and paths": {`printf '\n\t\x41\u00e9\u0009\u{1F600}' > C:\example\2024`, `printf '\n\t\x41\u00e9\u0009\u{1F600}' > C:\example\2024`},
		"regexp":            {`match ^[a-z]+\d$ and ^[[:alpha:]] twice`, `match ^[a-z]+\d$ and ^[[:alpha:]] twice`},
		"regexp classes":    {`^[[:alpha:]_] or ^[(0-9)+] or ^[(A-Z] or ^[[:^digit:]]`, `^[[:alpha:]_] or ^[(0-9)+] or ^[(A-Z] or ^[[:^digit:]]`},
		"regexp, lower b":   {`match ^[(b|c)] or ^[(bar)]`, `match ^[(b|c)] or ^[(bar)]`},
		"Windows paths":     {`D:\apps C:\vendor \examples \2024 \2031-01 \20240131 \0a1b2c`, `D:\apps C:\vendor \examples \2024 \2031-01 \20240131 \0a1b2c`},
		"question":          {"Is it ghp_abcdefghijklmnopqrstuvwxyz0123456789? Yes, ghp_abcdefghijklmnopqrstuvwxyz0123456789!", "Is it [REDACTED:github-token]? Yes, [REDACTED:github-token]!"},
		"question at end":   {"Is it ghp_abcdefghijklmnopqrstuvwxyz0123456789?", "Is it [REDACTED:github-token]?"},
		"token":             {"deploy with ghp_abcdefghijklmnopqrstuvwxyz0123456789, then stop", "deploy with [REDACTED:github-token], then stop"},
		"password":          {`set DB_PASSWORD="hunter2secret", then stop`, `set DB_PASSWORD=[REDACTED:secret], then stop`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			closing := closingDigest(t, c.text)
			wantAll(t, closing, "):\n  "+c.want+"\n")
			recallHistory(t)
			got := output(compactHook(writeTranscript(t, typed(0, c.text), typed(1, "later "+c.text))))
			wantAll(t, got, ": "+c.want+"\n", ": later "+c.want+"\n")
			for _, out := range []string{closing, got} {
				wantNone(t, out, "control codes", "not shown", "ghp_", "hunter2")
			}
		})
	}
}

// Leaving out the first request must not promote the second one to its place.
func TestRecallCompactFirstRequestLeftOut(t *testing.T) {
	recallHistory(t)
	coloured := typed(0, "the \x1b[1mtask\x1b[0m")
	got := output(compactHook(writeTranscript(t, coloured, typed(1, "second"), typed(2, "\x1b[1mthird"), typed(2, "\x1b[1mthird"))))
	wantAll(t, got, "First request:\n  (not shown)\nLater messages, oldest first:\n",
		"(messages not shown because they contain terminal control codes or exceed 1 MB: 2)")
	if strings.Index(got, ": second") < strings.Index(got, "Later messages") {
		t.Errorf("the second message must not read as the first request\n%s", got)
	}
	got = output(compactHook(writeTranscript(t, coloured)))
	wantAll(t, got, "First request:\n  (not shown)\n", hiddenOne, "prev closing")
	wantNone(t, got, "Later messages", "task")
}

// Command output the user did not type is not counted, whatever it holds.
func TestRecallCompactDoesNotCountUntypedControlCodes(t *testing.T) {
	recallHistory(t)
	got := output(compactHook(writeTranscript(t, typed(0, "the task"),
		typed(1, "<local-command-stdout>\x1b[1mNOISE\x1b[0m</local-command-stdout>"))))
	wantAll(t, got, "the task")
	wantNone(t, got, "NOISE", "control codes")
}

// A message too large to redact in time is left out and counted, first or not. One
// at the limit still goes through, and large text the user did not type is ignored.
func TestRecallCompactLeavesOutHugeMessages(t *testing.T) {
	recallHistory(t)
	const limit = 1048576 // spelled out, so that changing compactMaxText fails here
	sized := func(prefix string, n int) string { return prefix + strings.Repeat("x ", n)[:n-len(prefix)] }
	got := output(compactHook(writeTranscript(t, typed(0, "the task"),
		typed(1, sized("ATLIMIT ", limit)),
		typed(2, []row{{"type": "text", "text": "SMALLPART"}, {"type": "text", "text": sized("HUGE ", limit)}}),
		typed(3, sized("<local-command-stdout>", limit+1)),
		typed(4, "the latest"))))
	wantAll(t, got, "the task", "ATLIMIT x x", "the latest", hiddenOne, "prev closing")
	wantNone(t, got, "SMALLPART", "HUGE", "local-command")

	got = output(compactHook(writeTranscript(t, typed(0, sized("HUGE ", limit+1)), typed(1, "second"))))
	wantAll(t, got, "First request:\n  (not shown)\nLater messages, oldest first:\n", ": second", hiddenOne)
	wantNone(t, got, "HUGE")
}

// With the least room the section may have, the first request takes it all: the
// section must still say that there was more.
func TestRecallCompactSaysWhenLaterMessagesDoNotFit(t *testing.T) {
	recallHistory(t)
	path := writeTranscript(t, typed(0, strings.Repeat("f", 900)),
		typed(1, "\x1b[1mcoloured"), typed(2, strings.Repeat("x", 900)))
	got := compactSection(compactHook(path), compactMinChars)
	wantAll(t, got, strings.Repeat("f", 700)+" … [truncated]", "(later messages not shown: no room)")
	wantNone(t, got, "xxx", "Later messages, oldest first")
	if n := len([]rune(got)); n > compactMinChars {
		t.Errorf("section is %d runes, room %d", n, compactMinChars)
	}
}

func BenchmarkRecallControlCodes(b *testing.B) {
	text := strings.Repeat("ab\x07", 64<<10/3)
	b.Run("closing", func(b *testing.B) {
		for b.Loop() {
			applyTailBound(&sessions.Recall{LastAssistant: &sessions.TailExcerpt{Text: text}}, 600)
		}
	})
	b.Run("compact", func(b *testing.B) {
		for b.Loop() {
			_, _ = readOwnMessage(ownLine{texts: []string{text}})
		}
	})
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
