package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/sessions"
)

// hookDB is a throwaway index seeded with the statements each test needs.
type hookDB struct {
	t    testing.TB
	path string
	d    *db.DB
	n    int
}

func newHookDB(t testing.TB, path string) *hookDB {
	t.Helper()
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return &hookDB{t: t, path: path, d: d}
}

// newRecallDB places the index where recallDigest looks for it.
func newRecallDB(t *testing.T) *hookDB {
	t.Helper()
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	if err := os.MkdirAll(filepath.Join(xdg, "clio"), 0o700); err != nil {
		t.Fatal(err)
	}
	return newHookDB(t, filepath.Join(xdg, "clio", "db.sqlite"))
}

func (h *hookDB) exec(q string, args ...any) {
	h.t.Helper()
	if _, err := h.d.Exec(q, args...); err != nil {
		h.t.Fatalf("%s: %v", q, err)
	}
}

func (h *hookDB) session(uuid, project, parent, title string, ended int64) {
	h.t.Helper()
	h.exec(`INSERT INTO sessions(uuid, project_path, source_file, ended_at, turn_count, title, parent_session) VALUES (?,?,?,?,2,?,NULLIF(?,''))`,
		uuid, project, uuid+".jsonl", ended, title, parent)
}

// message appends a message and returns its id.
func (h *hookDB) message(session, role, content, raw string) int {
	h.t.Helper()
	h.n++
	h.exec(`INSERT INTO messages(id, session_uuid, seq, ts, role, content, raw_json) VALUES (?,?,?,?,?,?,?)`,
		h.n, session, h.n, time.Now().Unix(), role, content, raw)
	return h.n
}

func (h *hookDB) touch(session, file string, ts int64) {
	h.t.Helper()
	id := h.message(session, "tool_use", "Read x", "{}")
	h.exec(`INSERT INTO tool_calls(message_id, tool_name, params_summary) VALUES (?,'Read','x')`, id)
	h.exec(`INSERT INTO tool_targets(message_id, session_uuid, ts, kind, value) VALUES (?,?,?,'file',?)`, id, session, ts, file)
}

func (h *hookDB) command(session, cmd string) {
	h.t.Helper()
	id := h.message(session, "tool_use", "Bash x", "{}")
	h.exec(`INSERT INTO tool_targets(message_id, session_uuid, ts, kind, value) VALUES (?,?,?,'command',?)`, id, session, time.Now().Unix(), cmd)
}

const clearWrapper = "<command-name>/clear</command-name>\n<command-message>clear</command-message>\n<command-args></command-args>"

func TestRecallOmitsSubagents(t *testing.T) {
	h := newRecallDB(t)
	now := time.Now().Unix()
	h.session("parent-00", "/home", "", "Parent outside", now)
	h.session("agent-child", "/p", "parent-00", "Child task", now-10)
	h.session("agent-orphan", "/p", "never-indexed", "Orphan task", now-20)
	h.session("main-0000", "/p", "", "Main work", now-100)
	h.message("parent-00", "assistant", "parent closing", "{}")
	h.message("agent-child", "assistant", "child closing", "{}")
	h.message("agent-orphan", "assistant", "orphan closing", "{}")
	h.message("main-0000", "assistant", "main closing", "{}")

	got := recallDigest(recallHook{}, "/p", "14d", 5, 600, false)
	for _, bad := range []string{"Child task", "child closing", "Orphan task", "orphan closing"} {
		if strings.Contains(got, bad) {
			t.Errorf("subagent text %q in digest\n%s", bad, got)
		}
	}
	// The subagent's work is listed as its parent conversation.
	for _, want := range []string{"Parent outside (2 turns, started in /home)", "parent closing", "Main work (2 turns)\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("digest missing %q\n%s", want, got)
		}
	}
	// `clio list` keeps promoting the same children.
	listed, err := sessions.ListSessions(context.Background(), h.d, sessions.ListFilter{ProjectPrefix: "/p"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range listed {
		ids = append(ids, s.UUID)
	}
	if got := strings.Join(ids, ","); got != "agent-child,agent-orphan,main-0000" {
		t.Errorf("list changed: %s", got)
	}
}

func TestRecallSlashCommandTitles(t *testing.T) {
	h := newRecallDB(t)
	now := time.Now().Unix()
	h.session("only-slash", "/p", "", "/model", now)
	h.message("only-slash", "user", "<command-name>/model</command-name>", "{}")
	h.message("only-slash", "user", "<local-command-stdout>Set model</local-command-stdout>", "{}")
	h.session("clear-real", "/p", "", "/clear", now-10)
	h.message("clear-real", "user", clearWrapper, "{}")
	h.message("clear-real", "user", "Base directory for this skill: /x", `{"isMeta":true}`)
	h.message("clear-real", "user", "/compact", "{}")
	h.message("clear-real", "user", "[Request interrupted by user]", "{}")
	h.message("clear-real", "user", "fix the ranking bug", "{}")
	h.message("clear-real", "assistant", "real closing", "{}")
	h.session("path-title", "/p", "", "/Users/x/foo.go 這個檔怎麼了", now-20)
	h.session("plain-titl", "/p", "", "Plain title", now-30)

	got := recallDigest(recallHook{}, "/p", "14d", 3, 600, false)
	for _, want := range []string{"fix the ranking bug", "real closing", "/Users/x/foo.go 這個檔怎麼了", "Plain title"} {
		if !strings.Contains(got, want) {
			t.Errorf("digest missing %q\n%s", want, got)
		}
	}
	for _, bad := range []string{"/model", "/clear"} {
		if strings.Contains(got, bad) {
			t.Errorf("digest carries %q\n%s", bad, got)
		}
	}
}

func commandWrapper(name, args string) string {
	return "<command-message>" + name[1:] + "</command-message>\n<command-name>" + name + "</command-name>\n<command-args>" + args + "</command-args>"
}

// A conversation driven only by a slash command did real work: it is listed
// under the command and its arguments.
func TestRecallKeepsCommandOnlyWork(t *testing.T) {
	h := newRecallDB(t)
	now := time.Now().Unix()
	// Opened outside the project; its subagent worked inside it.
	h.session("codex-000", "/home", "", "/codex", now)
	h.message("codex-000", "user", commandWrapper("/codex", "修好排序 bug"), "{}")
	h.message("codex-000", "user", "Base directory for this skill: /x", `{"isMeta":true}`)
	h.message("codex-000", "assistant", "排序修好了", "{}")
	h.message("codex-000", "tool_use", "Bash x", "{}")
	h.session("agent-one", "/p", "codex-000", "Task one", now-5)
	h.session("skill-000", "/p", "", "/review", now-100)
	h.message("skill-000", "user", commandWrapper("/review", ""), "{}")
	h.message("skill-000", "assistant", "review done", "{}")
	h.session("model-000", "/p", "", "/model", now-10)
	h.message("model-000", "user", commandWrapper("/model", "opus"), "{}")
	h.message("model-000", "assistant", "  ", "{}")

	got := recallDigest(recallHook{}, "/p", "14d", 5, 600, false)
	for _, want := range []string{
		"  /codex 修好排序 bug (2 turns, started in /home)",
		"  /review (2 turns)\n",
		", codex-00, started in /home):\n  排序修好了",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("digest missing %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "/model") {
		t.Errorf("session without assistant text listed\n%s", got)
	}

	h.touch("codex-000", "/p/a.go", now)
	h.touch("model-000", "/p/a.go", now-10)
	hist := fileHistoryDigest(h.path, "/p/a.go", "", 0, 10)
	for _, want := range []string{"/codex 修好排序 bug (codex-00)", "/model opus (model-00)"} {
		if !strings.Contains(hist, want) {
			t.Errorf("file history missing %q\n%s", want, hist)
		}
	}
}

func TestFileHistorySlashCommandTitles(t *testing.T) {
	h := newHookDB(t, filepath.Join(t.TempDir(), "db.sqlite"))
	now := time.Now().Unix()
	h.session("only-slash", "/p", "", "/model", now)
	h.message("only-slash", "user", "<command-name>/model</command-name>", "{}")
	h.touch("only-slash", "/p/gone.go", now)
	h.session("clear-real", "/p", "", "/clear", now-10)
	h.message("clear-real", "user", clearWrapper, "{}")
	h.message("clear-real", "user", "fix the ranking bug", "")
	h.touch("clear-real", "/p/gone.go", now-10)
	h.session("path-title", "/p", "", "/Users/x/foo.go broke", now-20)
	h.message("path-title", "user", "other text", "{}")
	h.touch("path-title", "/p/gone.go", now-20)

	got := fileHistoryDigest(h.path, "/p/gone.go", "", 0, 10)
	for _, want := range []string{"/model (only-sla", "fix the ranking bug", "/Users/x/foo.go broke"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "/clear") {
		t.Errorf("/clear title not replaced\n%s", got)
	}
}

func TestRecallFiltersNoise(t *testing.T) {
	h := newRecallDB(t)
	h.session("main-0000", "/p", "", "Main", time.Now().Unix())
	noise := []string{
		"sleep 30", "  sleep 5; cat /tmp/out", "FOO=1 sleep 2", "/bin/sleep 9",
		"cd /p", "ls -la", "  pwd", "cat go.mod", `echo "hi"`, "/bin/ls x", `A="b c" B=2 cat x`,
		"go run /tmp/x.go", "python3 /private/tmp/claude/s.py", "bash scratchpad/run.sh", "D=/tmp/x; python3 $D/a.py",
	}
	keep := []string{"cd x && go test ./...", "cat a | wc -l", "ls; make build", "FOO=1 go vet ./...", "catalog sync"}
	for _, c := range noise {
		// Repeated, so noise would outrank the real commands.
		h.command("main-0000", c)
		h.command("main-0000", c)
	}
	for _, c := range keep {
		h.command("main-0000", c)
	}
	h.touch("main-0000", "/p/scratchpad/notes.md", time.Now().Unix())
	h.touch("main-0000", "/p/real.go", time.Now().Unix())

	got := recallDigest(recallHook{}, "/p", "14d", 5, 600, false)
	for _, c := range keep {
		if !strings.Contains(got, c+" (1x)") {
			t.Errorf("real command %q missing\n%s", c, got)
		}
	}
	if strings.Contains(got, "(2x)") || strings.Contains(got, "scratchpad/notes.md") {
		t.Errorf("noise survived\n%s", got)
	}
	if !strings.Contains(got, "/p/real.go") {
		t.Errorf("real file missing\n%s", got)
	}
}

func TestRecallTempFiles(t *testing.T) {
	h := newRecallDB(t)
	now := time.Now().Unix()
	h.session("main-0000", "/p", "", "Main", now)
	keep := []string{"/p/storage/tmp/x.go", "/p/tmp/y.go", "/p/scratchpad_test.go", "/p/docs/my-scratchpad.md"}
	drop := []string{"/p/scratchpad/notes.md", "/p/a/scratchpad/b.go"}
	for _, f := range append(append([]string{}, keep...), drop...) {
		h.touch("main-0000", f, now)
	}
	got := recallDigest(recallHook{}, "/p", "14d", 20, 600, false)
	for _, f := range keep {
		if !strings.Contains(got, f+" (1x)") {
			t.Errorf("project file %q dropped\n%s", f, got)
		}
	}
	for _, f := range drop {
		if strings.Contains(got, f) {
			t.Errorf("scratch file %q listed\n%s", f, got)
		}
	}
}

func TestRecallOmitsEmptyCommandSection(t *testing.T) {
	h := newRecallDB(t)
	h.session("main-0000", "/p", "", "Main", time.Now().Unix())
	h.command("main-0000", "sleep 30")
	got := recallDigest(recallHook{}, "/p", "14d", 5, 600, false)
	if strings.Contains(got, "Recently run commands") {
		t.Errorf("empty section printed\n%s", got)
	}
}

// A project that itself lives in a temp directory keeps its own files.
func TestRecallProjectUnderTmp(t *testing.T) {
	h := newRecallDB(t)
	h.session("main-0000", "/private/tmp/proj", "", "Main", time.Now().Unix())
	h.touch("main-0000", "/private/tmp/proj/a.go", time.Now().Unix())
	got := recallDigest(recallHook{}, "/private/tmp/proj", "14d", 5, 600, false)
	if !strings.Contains(got, "/private/tmp/proj/a.go") {
		t.Errorf("project file dropped\n%s", got)
	}
}

func hookReadPayload(path, session, agent string) []byte {
	return []byte(fmt.Sprintf(`{"tool_name":"Read","tool_input":{"file_path":%q},"session_id":%q,"agent_id":%q,"cwd":"/p"}`, path, session, agent))
}

func twoFileDB(t *testing.T) *hookDB {
	h := newHookDB(t, filepath.Join(t.TempDir(), "db.sqlite"))
	now := time.Now().Unix()
	h.session("past-1111", "/p", "", "Past work", now)
	h.touch("past-1111", "/p/a.go", now)
	h.touch("past-1111", "/p/b.go", now)
	return h
}

func TestFileHistoryHookOncePerConversation(t *testing.T) {
	h := twoFileDB(t)
	run := func(path, session, agent string) string {
		return fileHistoryHook(hookReadPayload(path, session, agent), h.path, 10)
	}
	if run("/p/a.go", "s1", "") == "" {
		t.Fatal("first read must inject")
	}
	if out := run("/p/a.go", "s1", ""); out != "" {
		t.Errorf("second read injected again: %s", out)
	}
	if run("/p/b.go", "s1", "") == "" {
		t.Error("another file must still inject")
	}
	if run("/p/a.go", "s2", "") == "" {
		t.Error("another conversation must still inject")
	}
	// A subagent shares the session id but has its own context.
	if run("/p/a.go", "s1", "agent-x") == "" {
		t.Error("a subagent's first read must inject")
	}
	if run("/p/a.go", "s1", "agent-x") != "" {
		t.Error("a subagent's second read injected again")
	}
	if run("/p/a.go", "", "") == "" || run("/p/a.go", "", "") == "" {
		t.Error("without a session id nothing is remembered")
	}
	marks, _ := filepath.Glob(filepath.Join(filepath.Dir(h.path), "hook-seen", "*", "*"))
	if len(marks) != 4 {
		t.Fatalf("want 4 markers, got %q", marks)
	}
	fi, err := os.Stat(marks[0])
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("marker mode: %v %v", fi.Mode(), err)
	}
}

// A file the hook stayed silent about must not count as injected.
func TestFileHistoryHookSilentReadLeavesNoMark(t *testing.T) {
	h := twoFileDB(t)
	if out := fileHistoryHook(hookReadPayload("/p/none.go", "s1", ""), h.path, 10); out != "" {
		t.Fatal(out)
	}
	h.touch("past-1111", "/p/none.go", time.Now().Unix())
	if fileHistoryHook(hookReadPayload("/p/none.go", "s1", ""), h.path, 10) == "" {
		t.Error("history that appeared later must be injected")
	}
}

func TestFileHistoryHookUnwritableMarkerStillInjects(t *testing.T) {
	h := twoFileDB(t)
	// A regular file where the marker directory belongs fails every write.
	if err := os.WriteFile(filepath.Join(filepath.Dir(h.path), "hook-seen"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if fileHistoryHook(hookReadPayload("/p/a.go", "s1", ""), h.path, 10) == "" {
			t.Fatalf("read %d: marker failure must not silence the hook", i)
		}
	}
}

func TestFileHistoryHookExpiresOldMarkers(t *testing.T) {
	h := twoFileDB(t)
	root := filepath.Join(filepath.Dir(h.path), "hook-seen")
	stale := filepath.Join(root, "stale")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	// Unexpired: another conversation's, and this one's from an earlier call.
	other := filepath.Join(root, "other")
	own := newSeenMarks(filepath.Dir(h.path), "s1", "").dir
	recent := time.Now().Add(-seenTTL + time.Hour)
	for _, dir := range []string{other, filepath.Join(root, "recent-other")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(root, "recent-other"), recent, recent); err != nil {
		t.Fatal(err)
	}
	fileHistoryHook(hookReadPayload("/p/a.go", "s1", ""), h.path, 10)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale markers kept: %v", err)
	}
	for _, dir := range []string{other, filepath.Join(root, "recent-other"), own} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("unexpired markers swept: %v", err)
		}
	}
}

// Read hit path: ten slash-titled sessions touched the file, each call from a
// new conversation (the path that also creates a marker).
func BenchmarkFileHistoryHookRead(b *testing.B) {
	h := newHookDB(b, filepath.Join(b.TempDir(), "db.sqlite"))
	now := time.Now().Unix()
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("past-%04d", i)
		h.session(id, "/p", "", "/clear", now)
		h.message(id, "user", clearWrapper, "{}")
		h.message(id, "user", "do the thing "+strings.Repeat("x", 2000), "{}")
		for j := 0; j < 200; j++ {
			h.message(id, "assistant", strings.Repeat("y", 500), "{}")
		}
		h.touch(id, "/p/a.go", now)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if fileHistoryHook(hookReadPayload("/p/a.go", fmt.Sprint("s", i), ""), h.path, 10) == "" {
			b.Fatal("silent")
		}
	}
}

// Work done by subagents is listed as the conversation that sent them, placed
// by when it last worked in this project.
func TestRecallListsParentConversation(t *testing.T) {
	h := newRecallDB(t)
	now := time.Now().Unix()
	// The parent moved on elsewhere after its work here.
	h.session("boss-0000", "/home", "", "/clear", now)
	h.message("boss-0000", "user", clearWrapper, "{}")
	h.message("boss-0000", "user", "coordinate the fix", "{}")
	h.message("boss-0000", "assistant", "boss closing", "{}")
	h.session("agent-one", "/p", "boss-0000", "Task one", now-500)
	h.session("agent-two", "/p/sub", "boss-0000", "Task two", now-200)
	h.message("agent-two", "assistant", "two closing", "{}")
	h.session("newer-000", "/p", "", "Newer work", now-100)
	h.session("older-000", "/p", "", "Older work", now-300)
	// A grandchild leads to the top ancestor, through parents outside the project.
	h.session("grand-000", "/home", "", "Grand boss", now)
	h.session("agent-mid", "/elsewhere", "grand-000", "Mid task", now-50)
	h.session("agent-leaf", "/p", "agent-mid", "Leaf task", now-400)
	h.session("agent-lost", "/p", "never-indexed", "Lost task", now)

	got := recallDigest(recallHook{}, "/p", "14d", 5, 600, false)
	var at []int
	for _, row := range []string{"Newer work (2 turns)\n", "coordinate the fix (2 turns, started in /home)", "Older work", "Grand boss (2 turns, started in /home)"} {
		at = append(at, strings.LastIndex(got, row))
	}
	if !(at[0] >= 0 && at[0] < at[1] && at[1] < at[2] && at[2] < at[3]) {
		t.Errorf("rows missing or misordered %v\n%s", at, got)
	}
	if n := strings.Count(got, "coordinate the fix"); n != 1 {
		t.Errorf("parent listed %d times\n%s", n, got)
	}
	if !strings.Contains(got, formatTS(now-200)+"  coordinate the fix") {
		t.Errorf("parent must carry its latest time in this project\n%s", got)
	}
	for _, bad := range []string{"Task ", "two closing", "Mid task", "Leaf task", "Lost task"} {
		if strings.Contains(got, bad) {
			t.Errorf("subagent text %q\n%s", bad, got)
		}
	}

	// With the parent conversation newest, its own last words lead, marked.
	h.exec(`DELETE FROM sessions WHERE uuid = 'newer-000'`)
	got = recallDigest(recallHook{}, "/p", "14d", 5, 600, false)
	if !strings.Contains(got, ", boss-000, started in /home):\n  boss closing") {
		t.Errorf("excerpt must be the parent's, marked\n%s", got)
	}

	// The conversation being opened never lists itself through its subagents.
	got = recallDigest(recallHook{SessionID: "boss-0000"}, "/p", "14d", 5, 600, false)
	if strings.Contains(got, "coordinate the fix") || strings.Contains(got, "boss closing") {
		t.Errorf("current conversation listed\n%s", got)
	}

	listed, err := sessions.ListSessions(context.Background(), h.d, sessions.ListFilter{ProjectPrefix: "/p"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range listed {
		ids = append(ids, s.UUID)
	}
	if want := "agent-lost,agent-two,older-000,agent-leaf,agent-one"; strings.Join(ids, ",") != want {
		t.Errorf("list changed: %v", ids)
	}
}

// Many sessions, most subagent work under parents outside the project.
func BenchmarkRecallDigest(b *testing.B) {
	xdg := b.TempDir()
	b.Setenv("XDG_DATA_HOME", xdg)
	if err := os.MkdirAll(filepath.Join(xdg, "clio"), 0o700); err != nil {
		b.Fatal(err)
	}
	h := newHookDB(b, filepath.Join(xdg, "clio", "db.sqlite"))
	now := time.Now().Unix()
	h.exec(`BEGIN`)
	for i := 0; i < 300; i++ {
		boss := fmt.Sprintf("boss-%04d", i)
		h.session(boss, "/home", "", "Boss", now-int64(i))
		h.message(boss, "assistant", "closing", "{}")
		for j := 0; j < 8; j++ {
			h.session(fmt.Sprintf("agent-%04d-%d", i, j), "/p", boss, "Task", now-int64(i))
		}
		h.session(fmt.Sprintf("main-%04d", i), "/p", "", "Main", now-int64(i)-1)
	}
	h.exec(`COMMIT`)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if recallDigest(recallHook{}, "/p", "14d", 5, 600, false) == "" {
			b.Fatal("empty")
		}
	}
}
