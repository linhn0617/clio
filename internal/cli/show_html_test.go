package cli

import (
	"bytes"
	"errors"
	"html/template"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/db"
)

type htmlMsg struct{ session, role, content string }

// seedHTML indexes parent "main-session" with one subagent, "agent-one".
func seedHTML(t *testing.T, title, project, agentType string, msgs ...htmlMsg) func(*db.DB) {
	return func(d *db.DB) {
		if _, err := d.Exec(`INSERT INTO sessions(uuid, project_path, source_file, started_at, ended_at, turn_count, title, source, parent_session, agent_type, project_recorded) VALUES
 ('main-session',?,'m.jsonl',1,1,1,?,'claude-code',NULL,NULL,1),
 ('agent-one',?,'a.jsonl',1,1,1,?,'claude-code','main-session',?,1)`, project, title, project, title, agentType); err != nil {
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
	if csp == nil || csp[1] != "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'" {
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
		strings.ToUpper(home):   "~",
		"/Users/alice":          "~",
		"/home/alice/":          "~",
		"/var/home/alice":       "~",
		`c:\Users\alice`:        "~",
		"/root":                 "~",
		"/mnt/c/Users/alice":    "~",
		"/c/Users/alice":        "~",
		`\\host\Users\alice`:    "~",
	} {
		out := showHTML(t, seedHTML(t, "t", path, "Explore"))
		if strings.Contains(out, "alice") || strings.Contains(out, filepath.Base(home)) {
			t.Errorf("%s: the page names the account:\n%s", path, out)
		}
		if !strings.Contains(out, `<span class="project">`+want+`</span>`) {
			t.Errorf("%s: want project %q:\n%s", path, want, out)
		}
	}

	// A path guessed from the transcript folder's name: "-Users-first-last" reads as
	// /Users/first/last, so its last part may be half of an account name.
	guessed := func(d *db.DB) {
		seedHTML(t, "t", "/Users/first/last", "Explore")(d)
		if _, err := d.Exec(`UPDATE sessions SET project_recorded = 0`); err != nil {
			t.Fatal(err)
		}
	}
	if out := showHTML(t, guessed); strings.Contains(out, `class="project"`) || strings.Contains(out, "last") {
		t.Errorf("a guessed path must be left out:\n%s", out)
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

// Text indexed under older rules can still hold a secret that today's rules know.
func TestShowHTMLMasksAgain(t *testing.T) {
	token := "ghp_" + strings.Repeat("a1B2", 9)
	out := showHTML(t, seedHTML(t, "title "+token, "/p/"+token, "x "+token,
		htmlMsg{"main-session", "user", "old " + token}, htmlMsg{"agent-one", "assistant", "sub " + token}), "--include-subagents")
	if strings.Contains(out, token) {
		t.Errorf("secret in the page:\n%s", out)
	}
	for _, want := range []string{"old [REDACTED:github-token]", "sub [REDACTED:github-token]", "title [REDACTED:github-token]"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

// A control code can hide a secret from the rules, and removing the code joins
// what it kept apart. Such text is not shown at all, as in recall.
func TestShowHTMLLeavesOutTextWithControlCodes(t *testing.T) {
	token := "ghp_" + strings.Repeat("a1B2", 9)
	hidden := []string{
		"id\x1b[32m" + token,                       // the code's last letter runs into the token
		"id\x00" + token,                           // only the code sets it apart
		token[:10] + "\x1b[0m" + token[10:],        // split in two
		"Bearer [REDACTED:token]\x1b[0mmnopqrstuv", // masked up to the code
		"ghp_a1B2\x1b[0\n…[truncated]…\nB2a1tail",  // cut inside a code
		"quote\u009d tail9d",                       // C1
		"over\rwrite-cr",                           // lone carriage return
	}
	msgs := []htmlMsg{{"main-session", "user", "line one\r\nline two"}}
	for i, text := range hidden {
		role := []string{"user", "assistant", "tool_use", "tool_result", "thinking"}[i%5]
		msgs = append(msgs, htmlMsg{"main-session", role, text}, htmlMsg{"agent-one", role, text})
	}
	out := showHTML(t, seedHTML(t, "bad\x1b[0mtitle", "/p/bad\x1b[0mfolder", "bad\x00type", msgs...), "--include-subagents")
	for _, gone := range []string{token, token[:10], token[10:], "mnopqrstuv", "B2a1tail", "tail9d", "write-cr", "title", "folder", "type"} {
		if strings.Contains(out, ">"+gone) || strings.Contains(out, gone+"<") || strings.Contains(out, token[:10]) || strings.Contains(out, "mnopqrstuv") {
			t.Errorf("%q in the page:\n%s", gone, out)
			break
		}
	}
	for _, gone := range []string{token[10:], "B2a1tail", "tail9d", "write-cr", "badtitle", "badfolder", "badtype", "bad"} {
		if strings.Contains(out, gone) {
			t.Errorf("%q in the page", gone)
		}
	}
	if n := strings.Count(out, "Not shown: this message holds terminal control characters"); n != 2*len(hidden) {
		t.Errorf("%d notices, want %d:\n%s", n, 2*len(hidden), out)
	}
	if !strings.Contains(out, "line one\nline two") || !strings.Contains(out, "(untitled session)") {
		t.Errorf("a CRLF is a line ending, and a title that cannot be shown is a placeholder:\n%s", out)
	}
	checkInert(t, out)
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
		if !strings.Contains(text, "not every") || !strings.Contains(text, "shar") || !strings.Contains(text, "folded parts included") {
			t.Errorf("%s has no warning: %q", where, text)
		}
	}
	if _, stderr := run("markdown"); stderr != "" {
		t.Errorf("markdown: stderr = %q", stderr)
	}
}

// Titles, tool summaries and very long messages were cut to a length when
// indexed. A secret under the cut is too short for its rule, so the piece goes.
func TestShowHTMLDropsWhatACutLeftOfASecret(t *testing.T) {
	token := "npm_" + strings.Repeat("a1B2", 9)
	title := (strings.Repeat("word ", 14) + token)[:100]
	summary := (strings.Repeat("a ", 90) + "ghp_" + strings.Repeat("a1B2", 9))[:200]
	// The page is larger than a pipe holds, so it goes to a file.
	path := filepath.Join(t.TempDir(), "page.html")
	showHTML(t, seedHTML(t, title, "/p", "Explore",
		htmlMsg{"main-session", "tool_use", "Bash " + summary},
		htmlMsg{"main-session", "tool_use", "Bash ls -la"},
		htmlMsg{"main-session", "tool_result", "first line\n" + strings.Repeat("pad pad\n", 4096) + "head text ghp_a1B2a1\n…[truncated]…\nB2a1B2tail more text\n" + strings.Repeat("pad pad\n", 4096) + "last line"},
		htmlMsg{"main-session", "assistant", "KEEPONE the mark is\n…[truncated]…\nKEEPTWO in the source"},
		// A rule that reads past the line end would take the mark for the value.
		htmlMsg{"main-session", "tool_result", strings.Repeat("pad pad\n", 4096) + "DB_PASSWORD=\n…[truncated]…\nq7Wz9Kd2Lm5Xp8Rt3Vb6 rest\n" + strings.Repeat("pad pad\n", 4096)},
		// Masking needs the line at the cut to see the key below it.
		htmlMsg{"main-session", "tool_result", strings.Repeat("pad pad\n", 4096) + "tail\n…[truncated]…\n-----BEGIN RSA PRIVATE KEY-----\nKEYBODYKEYBODY\n-----END RSA PRIVATE KEY-----\n" + strings.Repeat("pad pad\n", 4096)},
		// A control character in a line that goes still hides the message.
		htmlMsg{"main-session", "tool_result", strings.Repeat("pad pad\n", 4096) + "DB_PASSWORD=\n…[truncated]…\ncodeline\x1b[0m\n" + strings.Repeat("pad pad\n", 4096)},
		htmlMsg{"agent-one", "user", "x"}), "--include-subagents", "--output", path)
	page, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := string(page)
	if strings.Contains(out, "KEYBODYKEYBODY") || strings.Contains(out, "codeline") {
		t.Errorf("a key whose first line is at the cut, or a control character in a line that goes, is in the page:\n%s", out)
	}
	for _, gone := range []string{"npm_a1", "ghp_a1", "B2a1B2tail", "head text", "more text", "DB_PASSWORD", "q7Wz9Kd2"} {
		if strings.Contains(out, gone) {
			t.Errorf("piece of a secret %q in the page:\n%s", gone, out)
		}
	}
	for _, want := range []string{"word word …", "a a …", "Bash ls -la", "pad pad  …[truncated]…  pad pad", "first line", "last line", "KEEPONE the mark is …[truncated]… KEEPTWO in the source"} {
		if !strings.Contains(strings.ReplaceAll(out, "\n", " "), want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	whole := strings.Repeat("字", 100)
	if out := showHTML(t, seedHTML(t, whole, "/p", "Explore")); !strings.Contains(out, "<h1 dir=\"auto\">"+whole+"</h1>") {
		t.Errorf("a title without a cut word must stay whole:\n%s", out)
	}
}

// --output writes the bytes itself, so no shell re-encodes the page, and leaves an
// existing file alone unless the whole output could be built.
func TestShowOutputFile(t *testing.T) {
	seed := seedHTML(t, "標題", "/p", "Explore", htmlMsg{"main-session", "user", "你好"})
	for _, format := range []string{"html", "markdown", "json", "raw"} {
		path := filepath.Join(t.TempDir(), "chat.out")
		if err := os.WriteFile(path, []byte("OLD"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil { // whatever the umask
			t.Fatal(err)
		}
		want := runSeededCapturingStdout(t, newShowCmd(), seed, "main-session", "--format", format)
		if stdout := runSeededCapturingStdout(t, newShowCmd(), seed, "main-session", "--format", format, "--output", path); len(stdout) != 0 {
			t.Errorf("%s: stdout = %q", format, stdout)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != string(want) || len(want) == 0 {
			t.Errorf("%s: %v\nfile:   %q\nstdout: %q", format, err, data, want)
		}
		if fi, err := os.Stat(path); err == nil && runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode = %v, want 0600: the file is a private conversation", format, fi.Mode().Perm())
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".clio-show-*")); len(left) != 0 {
			t.Errorf("%s: temporary file left behind: %v", format, left)
		}
	}

	path := filepath.Join(t.TempDir(), "keep.html")
	for _, args := range [][]string{{"no-such-session", "--format", "html"}, {"main-session", "--format", "pdf"}} {
		if err := os.WriteFile(path, []byte("OLD"), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := newShowCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		if _, err := runSeeded(t, cmd, seed, append(args, "--output", path)...); err == nil {
			t.Errorf("%v: want an error", args)
		}
		if data, _ := os.ReadFile(path); string(data) != "OLD" {
			t.Errorf("%v: the existing file was changed: %q", args, data)
		}
	}
}

// Only a real control character hides a message. Program text that writes one
// out, or a long name that looks like a key's prefix, is ordinary text.
func TestShowHTMLShowsTextThatOnlyLooksRisky(t *testing.T) {
	shown := []string{
		`printf '\x1b[31mred\033[0m'`,
		"see task-management-system-design-notes and risk-assessment-framework-for-teams",
		"KEY=[REDACTED:secret] was masked",
	}
	var msgs []htmlMsg
	for _, text := range shown {
		msgs = append(msgs, htmlMsg{"main-session", "assistant", text})
	}
	out := showHTML(t, seedHTML(t, "t", "/p/proj", "Explore", msgs...))
	for _, text := range shown {
		if !strings.Contains(out, template.HTMLEscapeString(text)) {
			t.Errorf("%q is not in the page:\n%s", text, out)
		}
	}
	if strings.Contains(out, "Not shown") {
		t.Errorf("a message was left out:\n%s", out)
	}
}

// Ingest cuts a tool call's summary to 200 bytes, which can halve a character.
func TestShowHTMLKeepsAToolCallCutInsideACharacter(t *testing.T) {
	for pad := 0; pad < 3; pad++ {
		summary := strings.Repeat("x", pad) + strings.Repeat("查詢資料", 40)
		out := showHTML(t, seedHTML(t, "t", "/p/proj", "Explore", htmlMsg{"main-session", "tool_use", "Bash " + summary[:200]}))
		if strings.Contains(out, "Not shown") || !strings.Contains(out, "查詢資料查詢資料") || strings.Contains(out, "\uFFFD") {
			t.Errorf("pad %d:\n%s", pad, out)
		}
	}
	if out := showHTML(t, seedHTML(t, "t", "/p/proj", "Explore", htmlMsg{"main-session", "user", "bad \xff byte"})); !strings.Contains(out, "bad \uFFFD byte") {
		t.Errorf("an invalid byte inside the text is replaced:\n%s", out)
	}
}

func TestShowHTMLHidesAProjectNamedAfterTheAccount(t *testing.T) {
	t.Setenv("HOME", "/Users/Zoe.Q")
	t.Setenv("USERPROFILE", "/Users/Zoe.Q")
	for project, want := range map[string]string{
		"/work/-Users-zoe.q-proj":         "",
		"/Users/zoe.q/zoe.q":              "",
		"/homes/alice":                    "~",
		`C:\Documents and Settings\alice`: "~",
		"/p/id\x1b[32mproj":               "",
		"/work/-Users-Zoe-Q-proj":         "",
		"/work/clio":                      "clio",
	} {
		if got := htmlProject(project, true); got != want {
			t.Errorf("htmlProject(%q) = %q, want %q", project, got, want)
		}
	}
	// The account can differ from the home folder's name.
	if u, err := user.Current(); err == nil && len(u.Username) > 1 {
		name := u.Username[strings.LastIndexByte(u.Username, '\\')+1:]
		if got := htmlProject("/work/notes-of-"+name, true); got != "" {
			t.Errorf("a folder named after the account %q is shown: %q", name, got)
		}
	}
}

func TestShowHTMLSaysWhenLimitCutsASubagent(t *testing.T) {
	out := showHTML(t, seedHTML(t, "t", "/p/proj", "Explore",
		htmlMsg{"main-session", "user", "hi"}, htmlMsg{"agent-one", "user", "one"}, htmlMsg{"agent-one", "assistant", "two"}),
		"--include-subagents", "--limit", "1")
	if strings.Count(out, "Only the first 1 messages are included") != 1 || strings.Contains(out, "two") {
		t.Errorf("the cut subagent has no note:\n%s", out)
	}
}

func TestShowOutputKeepsTheOldFileOnFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.out")
	if err := os.WriteFile(path, []byte("OLD"), 0o600); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("read failed")
	if err := finishOutput(path, bytes.NewBufferString("half a page"), failed); err != failed {
		t.Errorf("err = %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "OLD" {
		t.Errorf("file = %q", data)
	}
	if err := finishOutput(filepath.Join(path, "under-a-file"), bytes.NewBufferString("x"), nil); err == nil {
		t.Error("a file that cannot be written is not an error")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".clio-show-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// The command itself must pass a failure on to finishOutput: here a subagent's
// message cannot be read after the main transcript was already built.
func TestShowOutputKeepsTheOldFileWhenTheCommandFails(t *testing.T) {
	seed := func(d *db.DB) {
		seedHTML(t, "t", "/p/proj", "Explore", htmlMsg{"main-session", "user", "hi"})(d)
		if _, err := d.Exec(`INSERT INTO messages(session_uuid, seq, role, content, ts, raw_json) VALUES ('agent-one', 0, 'user', 'x', 'not a time', '{}')`); err != nil {
			t.Fatal(err)
		}
	}
	for _, format := range []string{"html", "markdown", "json", "raw"} {
		path := filepath.Join(t.TempDir(), "chat.out")
		if err := os.WriteFile(path, []byte("OLD"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := runSeeded(t, newShowCmd(), seed, "main-session", "--format", format, "--include-subagents", "--output", path); err == nil {
			t.Fatalf("%s: the unreadable message is not an error", format)
		}
		if data, _ := os.ReadFile(path); string(data) != "OLD" {
			t.Errorf("%s: file = %q", format, data)
		}
	}
}

func TestShowOutputReportsAFileItCannotReplace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "taken")
	if err := os.MkdirAll(filepath.Join(dir, "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := finishOutput(dir, bytes.NewBufferString("page"), nil); err == nil {
		t.Error("replacing a folder that holds files is not an error")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(dir), ".clio-show-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}
