package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/db"
)

type htmlMsg struct{ session, role, content string }

// seedHTML indexes parent "main-session" with one subagent, "agent-one".
func seedHTML(t *testing.T, title, project, agentType string, msgs ...htmlMsg) func(*db.DB) {
	return func(d *db.DB) {
		if _, err := d.Exec(`INSERT INTO sessions(uuid, project_path, source_file, started_at, ended_at, turn_count, title, source, parent_session, agent_type) VALUES
 ('main-session',?,'m.jsonl',1,1,1,?,'claude-code',NULL,NULL),
 ('agent-one',?,'a.jsonl',1,1,1,?,'claude-code','main-session',?)`, project, title, project, title, agentType); err != nil {
			t.Fatal(err)
		}
		for i, m := range msgs {
			if _, err := d.Exec(`INSERT INTO messages(session_uuid, seq, role, content, ts, raw_json) VALUES (?,?,?,?,1,'{"raw":"RAWEVENT"}')`, m.session, i, m.role, m.content); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func showHTML(t *testing.T, seed func(*db.DB), args ...string) string {
	t.Helper()
	return string(runSeededCapturingStdout(t, newShowCmd(), seed, append([]string{"main-session", "--format", "html"}, args...)...))
}

var (
	htmlTag  = regexp.MustCompile(`<[^>]*>`)
	htmlAttr = regexp.MustCompile(`\s([a-zA-Z-]+)="([^"]*)"`)
	// The complete set of tags the page itself is made of. None of them runs code
	// or fetches anything.
	htmlOwnTags = strings.Fields(`!doctype html head meta title style body header main section article h1 h2 h3 p div ol li a details summary footer span code`)
)

// checkInert fails unless every tag and attribute in the page is one of clio's own.
func checkInert(t *testing.T, page string) {
	t.Helper()
	for _, tag := range htmlTag.FindAllString(page, -1) {
		name := strings.ToLower(strings.Trim(strings.Fields(strings.Trim(tag, "<>/"))[0], "/"))
		if !slices.Contains(htmlOwnTags, name) {
			t.Errorf("foreign tag %q", tag)
		}
		for _, a := range htmlAttr.FindAllStringSubmatch(tag, -1) {
			switch key, val := strings.ToLower(a[1]), a[2]; key {
			case "class", "id", "charset", "name", "content", "http-equiv", "dir":
			case "href":
				if !strings.HasPrefix(val, "#") {
					t.Errorf("link out of the file: %q", tag)
				}
			default:
				t.Errorf("unexpected attribute %q in %q", key, tag)
			}
		}
	}
}

func TestShowHTMLEscapesEveryIndexedField(t *testing.T) {
	const hostile = `</title></style></details><script>alert(1)</script><img src=x onerror="alert(1)">"'><a href="javascript:alert(1)">x</a><!-- {{.}} ${x} &lt;b&gt;`
	var msgs []htmlMsg
	for _, role := range []string{"user", "assistant", "system", "thinking", "tool_use", "tool_result", hostile} {
		msgs = append(msgs, htmlMsg{"main-session", role, hostile}, htmlMsg{"agent-one", role, hostile})
	}
	out := showHTML(t, seedHTML(t, hostile, "/p/"+hostile, hostile, msgs...), "--include-subagents")
	checkInert(t, out)
	if strings.Contains(out, "<script") || strings.Contains(out, "<img") || strings.Contains(out, "<!--") {
		t.Errorf("indexed text became markup:\n%s", out)
	}
	// Shown as typed: the text's own "&lt;" must not come out as "<".
	if !strings.Contains(out, "&lt;script&gt;alert(1)&lt;/script&gt;") || !strings.Contains(out, "&amp;lt;b&amp;gt;") {
		t.Errorf("text lost or not escaped:\n%s", out)
	}
}

func TestShowHTMLIsOneSelfContainedFile(t *testing.T) {
	out := showHTML(t, seedHTML(t, "Fix login", "/Users/alice/proj", "Explore",
		htmlMsg{"main-session", "user", "see https://example.com/a.png\nsecond line"}))
	checkInert(t, out)
	if !strings.HasPrefix(out, "<!doctype html>") || !strings.HasSuffix(strings.TrimSpace(out), "</html>") {
		t.Errorf("not a complete document:\n%s", out)
	}
	// Second barrier, should an escaping bug ever slip in.
	csp := regexp.MustCompile(`http-equiv="Content-Security-Policy" content="([^"]*)"`).FindStringSubmatch(out)
	if csp == nil || !strings.Contains(csp[1], "default-src") || strings.Contains(csp[1], "script-src") || strings.Contains(csp[1], "http") {
		t.Errorf("CSP = %q", csp)
	}
	if css := regexp.MustCompile(`(?s)<style>(.*)</style>`).FindStringSubmatch(out); css == nil || strings.Contains(css[1], "url(") || strings.Contains(css[1], "@import") {
		t.Errorf("style sheet missing or loading something: %q", css)
	}
	if !strings.Contains(out, "see https://example.com/a.png\nsecond line") {
		t.Errorf("message text changed:\n%s", out)
	}
}

func TestShowHTMLLeavesOutThePathAndTheResumeCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for path, want := range map[string]string{
		"/Users/alice/proj":     "proj",
		`C:\Users\alice\winprj`: "winprj",
		"/Users/alice/slash/":   "slash",
		home:                    "~",
	} {
		out := showHTML(t, seedHTML(t, "t", path, "Explore"))
		if strings.Contains(out, "alice") || strings.Contains(out, filepath.Base(home)) {
			t.Errorf("%s: the page names the account:\n%s", path, out)
		}
		if !strings.Contains(out, `<span class="project">`+want+`</span>`) {
			t.Errorf("%s: want project %q:\n%s", path, want, out)
		}
	}

	file := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := string(runSeededCapturingStdout(t, newShowCmd(), seedResume(t, file), resumeLive, "--format", "html")); strings.Contains(out, "claude --resume") {
		t.Errorf("the reader cannot resume the author's session:\n%s", out)
	}
}

func TestShowHTMLToolOutput(t *testing.T) {
	seed := seedHTML(t, "t", "/p", "Explore",
		htmlMsg{"main-session", "user", "QUESTION"}, htmlMsg{"main-session", "tool_use", "Bash CALL"},
		htmlMsg{"main-session", "tool_result", "OUTPUT"}, htmlMsg{"main-session", "thinking", "THOUGHT"}, htmlMsg{"main-session", "newrole", "OTHER"},
		htmlMsg{"agent-one", "tool_result", "SUBOUTPUT"}, htmlMsg{"agent-one", "assistant", "SUBANSWER"})

	out := showHTML(t, seed, "--include-subagents")
	for _, want := range []string{"QUESTION", "Bash CALL", "OUTPUT", "THOUGHT", "SUBOUTPUT", "SUBANSWER", `<span class="who">newrole</span>`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(out, "RAWEVENT") {
		t.Error("the raw event does not belong in the page")
	}
	const omitted = "Tool calls, tool results and thinking were left out"
	if strings.Contains(out, omitted) {
		t.Error("nothing was left out")
	}

	out = showHTML(t, seed, "--include-subagents", "--no-tool-output")
	for _, gone := range []string{"Bash CALL", "OUTPUT", "THOUGHT"} {
		if strings.Contains(out, gone) {
			t.Errorf("--no-tool-output kept %q", gone)
		}
	}
	if !strings.Contains(out, "QUESTION") || !strings.Contains(out, "SUBANSWER") || !strings.Contains(out, omitted) {
		t.Errorf("conversation or notice missing:\n%s", out)
	}
}

func TestShowHTMLSubagents(t *testing.T) {
	seed := seedHTML(t, "subtitle", "/p", "Explore", htmlMsg{"agent-one", "assistant", "SUBANSWER"})
	out := showHTML(t, seed)
	if strings.Contains(out, "SUBANSWER") || !strings.Contains(out, "Explore") || !strings.Contains(out, "transcripts are not in this file") {
		t.Errorf("want the subagent listed only, and said so:\n%s", out)
	}
	out = showHTML(t, seed, "--include-subagents")
	if !strings.Contains(out, "SUBANSWER") || !strings.Contains(out, `href="#sub-1"`) || !strings.Contains(out, `id="sub-1"`) || strings.Contains(out, "transcripts are not in this file") {
		t.Errorf("want the transcript, linked from the list:\n%s", out)
	}
	out = string(runSeededCapturingStdout(t, newShowCmd(), seed, "agent-one", "--format", "html"))
	if !strings.Contains(out, "subagent (Explore) of main-ses") || !strings.Contains(out, "SUBANSWER") {
		t.Errorf("a subagent's own page:\n%s", out)
	}
}

// Subagent ids start alike, so the page numbers them, oldest first. What a subagent
// was told came from another agent, not from the person whose chat this is.
func TestShowHTMLNumbersSubagentsAndLabelsTheirTask(t *testing.T) {
	base := seedHTML(t, "first", "/p", "Explore", htmlMsg{"main-session", "user", "TYPED"}, htmlMsg{"agent-one", "user", "TOLD"})
	seed := func(d *db.DB) {
		base(d)
		if _, err := d.Exec(`INSERT INTO sessions(uuid, project_path, source_file, started_at, ended_at, turn_count, title, source, parent_session) VALUES ('agent-two','/p','b.jsonl',5,5,1,'second','claude-code','main-session')`); err != nil {
			t.Fatal(err)
		}
	}
	out := showHTML(t, seed, "--include-subagents")
	one, two := strings.Index(out, "Subagent 1: first"), strings.Index(out, "Subagent 2: second")
	if one < 0 || two < one {
		t.Errorf("want subagents numbered oldest first:\n%s", out)
	}
	label := func(page, text string) string {
		who := regexp.MustCompile(`<span class="who">([^<]*)</span>`).FindAllStringSubmatch(page[:strings.Index(page, text)], -1)
		return who[len(who)-1][1]
	}
	if a, b := label(out, "TYPED"), label(out, "TOLD"); a != "User" || b != "Task" {
		t.Errorf("labels = %q, %q; want User, Task", a, b)
	}
	own := string(runSeededCapturingStdout(t, newShowCmd(), seed, "agent-one", "--format", "html"))
	if got := label(own, "TOLD"); got != "Task" {
		t.Errorf("a subagent's own page: label = %q, want Task", got)
	}
}

func TestShowHTMLSaysWhenLimitCutsIt(t *testing.T) {
	seed := seedHTML(t, "t", "/p", "Explore", htmlMsg{"main-session", "user", "FIRST"}, htmlMsg{"main-session", "user", "SECOND"})
	const cut = "Only the first 1 messages"
	if out := showHTML(t, seed, "--limit", "1"); strings.Contains(out, "SECOND") || !strings.Contains(out, cut) {
		t.Errorf("want one message and a notice:\n%s", out)
	}
	if out := showHTML(t, seed, "--limit", "2"); strings.Contains(out, "Only the first") {
		t.Errorf("nothing was cut:\n%s", out)
	}
}

// Text indexed under older rules, or split by control codes that the page drops,
// can still hold a secret. It is masked again on the way out.
func TestShowHTMLMasksAgain(t *testing.T) {
	token := "ghp_" + strings.Repeat("a1B2", 9)
	split := token[:10] + "\x1b[0m" + token[10:]
	out := showHTML(t, seedHTML(t, "title "+token, "/p/"+token, "x "+split,
		htmlMsg{"main-session", "user", "old " + token}, htmlMsg{"main-session", "tool_result", "split " + split},
		htmlMsg{"agent-one", "assistant", split}), "--include-subagents")
	if strings.Contains(out, token) || strings.ContainsRune(out, 0x1b) {
		t.Errorf("secret or control code in the page:\n%s", out)
	}
	if !strings.Contains(out, "old [REDACTED:github-token]") || !strings.Contains(out, "split [REDACTED:github-token]") {
		t.Errorf("want the masks in place:\n%s", out)
	}
}

func TestShowHTMLWarnsBeforeSharing(t *testing.T) {
	seed := seedHTML(t, "t", "/p", "Explore", htmlMsg{"main-session", "user", "hi"})
	run := func(format string) (string, string) {
		file, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		orig := os.Stderr
		os.Stderr = file
		defer func() { os.Stderr = orig }()
		out := string(runSeededCapturingStdout(t, newShowCmd(), seed, "main-session", "--format", format))
		stderr, err := os.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		return out, string(stderr)
	}
	out, stderr := run("html")
	for where, text := range map[string]string{"page": out, "stderr": stderr} {
		if !strings.Contains(text, "not every") || !strings.Contains(text, "shar") {
			t.Errorf("%s has no warning: %q", where, text)
		}
	}
	if _, stderr := run("markdown"); stderr != "" {
		t.Errorf("markdown: stderr = %q", stderr)
	}
}
