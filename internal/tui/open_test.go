package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/linhn0617/clio/internal/ask"
	"github.com/linhn0617/clio/internal/sessions"
)

// settle feeds a message and then what its command returns, until nothing is left.
func settle(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	next, cmd := m.Update(msg)
	m = next.(Model)
	if cmd == nil {
		return m
	}
	switch out := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range out {
			if c != nil {
				m = settle(t, m, c())
			}
		}
	default:
		m = settle(t, m, out)
	}
	return m
}

func typed(t *testing.T, m Model, s string) Model {
	t.Helper()
	for _, r := range s {
		m = settle(t, m, runes(string(r)))
	}
	return m
}

func wantView(t *testing.T, m Model, want string, not ...string) {
	t.Helper()
	got := m.View()
	if !strings.Contains(got, want) {
		t.Errorf("want %q on screen:\n%s", want, got)
	}
	for _, n := range not {
		if strings.Contains(got, n) {
			t.Errorf("want no %q on screen:\n%s", n, got)
		}
	}
}

func TestBrowseListsEverySession(t *testing.T) {
	d := testDB(t)
	for i := range 130 {
		addSession(t, d, fmt.Sprintf("s%03d", i), "/p")
	}
	msg := browseView{db: d}.load()().(browseLoadedMsg)
	if msg.err != nil || len(msg.sessions) != 130 {
		t.Fatalf("got %d sessions, err %v", len(msg.sessions), msg.err)
	}
}

func filterModel(t *testing.T) Model {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	m := step(t, newTest(nil), tea.WindowSizeMsg{Width: 100, Height: 20})
	m.active = tabBrowse
	return step(t, m, browseLoadedMsg{sessions: []sessions.Session{
		{UUID: "a", Title: "first shop talk", ProjectPath: filepath.Join(home, "work", "shop")},
		{UUID: "b", Title: "notes talk", ProjectPath: filepath.Join(home, "notes")},
		{UUID: "c", Title: "shop api talk", ProjectPath: filepath.Join(home, "work", "Shop", "api")},
		{UUID: "d", Title: "no project talk"},
	}})
}

func TestBrowseFiltersByProject(t *testing.T) {
	m := filterModel(t)
	m = typed(t, m, "/shop")
	wantView(t, m, "project: shop", "notes talk", "no project talk")
	wantView(t, m, "shop api talk") // below the project, in another letter case
	wantView(t, m, "1/2")

	m = typed(t, m, " api")
	wantView(t, m, "1/1", "first shop talk")
	if got := m.browse.selectedSession(); got != "c" {
		t.Errorf("selected %q, want the first session left", got)
	}

	// Enter ends the typing and keeps the filter: letters are keys again.
	m = step(t, m, key(tea.KeyEnter))
	if m.browse.filtering || m.browse.filter != "shop api" {
		t.Fatalf("filtering=%v filter=%q", m.browse.filtering, m.browse.filter)
	}

	// Esc drops the filter first, on the same session, and quits only after that.
	next, cmd := m.Update(key(tea.KeyEsc))
	m = next.(Model)
	if isQuit(cmd) || m.browse.filter != "" || m.browse.selectedSession() != "c" {
		t.Errorf("quit=%v filter=%q selected=%q", isQuit(cmd), m.browse.filter, m.browse.selectedSession())
	}
	wantView(t, m, "3/4")
	if _, cmd = m.Update(key(tea.KeyEsc)); !isQuit(cmd) {
		t.Error("esc without a filter must quit")
	}
}

func TestProjectFilterTakesAnyText(t *testing.T) {
	m := typed(t, filterModel(t), "／q1jk/")
	if m.active != tabBrowse || m.browse.filter != "q1jk/" {
		t.Fatalf("tab %d, filter %q", m.active, m.browse.filter)
	}
	wantView(t, m, "No project matches.")
	if m.selectedSession() != "" {
		t.Error("nothing is listed, so nothing is selected")
	}
	// The home directory is in every path, so its name must not match them all.
	home, _ := os.UserHomeDir()
	m = typed(t, filterModel(t), "/"+filepath.Base(home))
	wantView(t, m, "No project matches.")
}

func TestActivityOpensSessions(t *testing.T) {
	d := testDB(t)
	for _, id := range []string{"s1", "s2"} {
		addSession(t, d, id, "/p/"+id)
		addMsg(t, d, id, 0, "user", "hello from "+id)
		addTarget(t, d, id, "file", "/a/b.go")
	}
	m := step(t, newTest(d), tea.WindowSizeMsg{Width: 100, Height: 20})
	m.active = tabActivity
	m = step(t, m, m.activity.load()())

	// Ctrl-R on an entry has several sessions to choose from, and says what to do.
	next, cmd := m.Update(key(tea.KeyCtrlR))
	if cmd != nil {
		t.Error("ctrl-r on an entry must not look anything up")
	}
	wantView(t, next.(Model), openFirstNotice)

	// Enter before the sessions are loaded opens them once they are.
	m = step(t, m, key(tea.KeyEnter))
	if m.activity.opened {
		t.Fatal("nothing to open yet")
	}
	m = settle(t, m, m.activity.drillCmd()())
	first := m.selectedSession()
	wantView(t, m, "files: /a/b.go")
	wantView(t, m, "hello from "+first)

	m = settle(t, m, key(tea.KeyDown))
	second := m.selectedSession()
	if second == first || second == "" {
		t.Fatalf("selected %q after %q", second, first)
	}
	wantView(t, m, "hello from "+second)
	if _, cmd = m.Update(key(tea.KeyCtrlR)); cmd == nil {
		t.Error("ctrl-r must look the selected session up")
	} else if msg := cmd().(resumeMsg); msg.id != second {
		t.Errorf("ctrl-r looked up %q, want %q", msg.id, second)
	}

	// The filter works here too, and Esc goes back one step at a time.
	m = typed(t, m, "/"+second)
	wantView(t, m, "1/1")
	for _, want := range []bool{true, false} {
		next, cmd = m.Update(key(tea.KeyEsc))
		if m = next.(Model); isQuit(cmd) || m.activity.opened != want {
			t.Fatalf("quit=%v opened=%v, want %v", isQuit(cmd), m.activity.opened, want)
		}
	}
	if _, cmd = m.Update(key(tea.KeyEsc)); !isQuit(cmd) {
		t.Error("esc on the entries must quit")
	}
}

// A preview that was loading when the list closed must not land in the next one.
func TestActivityDropsThePreviewOfAClosedList(t *testing.T) {
	v := activityView{width: 80, height: 20, drill: []sessions.Session{{UUID: "a"}}}
	v, _ = v.openDrill()
	late := previewLoadedMsg{owner: tabActivityList, gen: v.open.previewGen, msgs: []sessions.Message{{Content: "late"}}}
	v, _, _ = v.back()
	v.drill = []sessions.Session{{UUID: "b"}}
	v, _ = v.openDrill()
	if v, _ = v.Update(late); len(v.open.previewMsgs) != 0 {
		t.Error("the preview of a closed list was shown")
	}
}

func askModel(t *testing.T) Model {
	d := testDB(t)
	for _, id := range []string{"s1", "s2"} {
		addSession(t, d, id, "/p")
		for i := range 40 {
			addMsg(t, d, id, i, "user", fmt.Sprintf("filler %02d of %s", i, id))
		}
		addMsg(t, d, id, 40, "user", strings.Repeat("padding\n", 60)+"the authentication module of "+id)
		addMsg(t, d, id, 41, "assistant", "reply")
		addMsg(t, d, id, 42, "user", "the far end of "+id)
	}
	m := step(t, newTest(d), tea.WindowSizeMsg{Width: 120, Height: 20})
	m.active = tabAsk
	m.ask.query = "authentication"
	m = settle(t, m, key(tea.KeyEnter))
	if len(m.ask.groups) != 2 {
		t.Fatalf("got %d groups", len(m.ask.groups))
	}
	return m
}

func TestAskOpensTheConversation(t *testing.T) {
	m := askModel(t)
	id := m.selectedSession()
	m = settle(t, m, key(tea.KeyEnter))
	if len(m.ask.conversation) == 0 {
		t.Fatal("enter on an answer must open the conversation")
	}
	wantView(t, m, "module of "+id) // far down its message
	for range 10 {
		m = step(t, m, key(tea.KeyPgDown))
	}
	wantView(t, m, "the far end of "+id)

	if _, cmd := m.Update(key(tea.KeyCtrlR)); cmd == nil {
		t.Error("ctrl-r must look the selected session up")
	} else if msg := cmd().(resumeMsg); msg.id != id {
		t.Errorf("ctrl-r looked up %q, want %q", msg.id, id)
	}

	next, cmd := m.Update(key(tea.KeyEsc))
	m = next.(Model)
	if isQuit(cmd) || len(m.ask.conversation) != 0 || m.selectedSession() != id {
		t.Errorf("esc must go back to the excerpts: quit=%v", isQuit(cmd))
	}
	if _, cmd = m.Update(key(tea.KeyEsc)); !isQuit(cmd) {
		t.Error("esc on the excerpts must quit")
	}
}

func TestAskDropsAConversationMovedAwayFrom(t *testing.T) {
	m := askModel(t)
	for name, k := range map[string]tea.KeyMsg{"move": key(tea.KeyDown), "esc": key(tea.KeyEsc), "edit": runes("x")} {
		next, cmd := m.Update(key(tea.KeyEnter))
		late := cmd()
		after := step(t, step(t, next.(Model), k), late)
		if len(after.ask.conversation) != 0 || after.ask.opening {
			t.Errorf("%s: a conversation left while loading was shown", name)
		}
	}
	// An edited question has no answer on screen, so there is nothing to resume.
	if got := step(t, m, runes("x")).selectedSession(); got != "" {
		t.Errorf("selected %q under an edited question", got)
	}
	bad := step(t, step(t, m, key(tea.KeyEnter)), previewLoadedMsg{owner: tabAsk, gen: m.ask.openGen + 1, err: errors.New("boom")})
	wantView(t, bad, "boom")
}

// Every new screen keeps to the terminal's size, tiny ones included.
func TestOpenedViewsFitTheTerminal(t *testing.T) {
	long := strings.Repeat("驗證 path/", 30)
	ms := []sessions.Message{{Content: long, Role: "user"}, {Seq: 1, Content: long}}
	for _, w := range []int{1, 2, 10, 26, 40, 80, 121} {
		for _, h := range []int{4, 5, 12, 30} {
			m := step(t, newTest(nil), tea.WindowSizeMsg{Width: w, Height: h})
			ss := []sessions.Session{{UUID: "s", Title: long, ProjectPath: long}}
			m.browse.sessions, m.browse.filter, m.browse.filtering = ss, "驗證", true
			m.activity.entries, m.activity.drill = []sessions.ActivityCount{{Value: long}}, ss
			m.activity, _ = m.activity.openDrill()
			m.activity.open.filter = "path"
			m.activity, _ = m.activity.Update(previewLoadedMsg{owner: tabActivityList, gen: m.activity.open.previewGen, msgs: ms})
			m.ask.query, m.ask.answered = "驗證", "驗證"
			m.ask.groups = []ask.EvidenceGroup{{SessionUUID: "s", Title: long}}
			m.ask, _ = m.ask.Update(previewLoadedMsg{owner: tabAsk, gen: m.ask.openGen, msgs: ms})
			for _, m.active = range []tab{tabBrowse, tabActivity, tabAsk} {
				lines := strings.Split(m.View(), "\n")
				if len(lines) != h {
					t.Errorf("%dx%d tab %d: %d lines", w, h, m.active, len(lines))
				}
				for _, l := range lines {
					if got := lipgloss.Width(l); got > w {
						t.Errorf("%dx%d tab %d: line is %d wide: %q", w, h, m.active, got, l)
					}
				}
			}
		}
	}
}

// Wrapping is too slow to repeat on every frame, so the pane is kept once its content or
// its width changes.
func TestDetailPanesAreWrappedOnce(t *testing.T) {
	m := step(t, newTest(nil), tea.WindowSizeMsg{Width: 120, Height: 20})
	m.activity.entries = []sessions.ActivityCount{{Value: "/a"}}
	m = step(t, m, activityDrillMsg{kind: "file", value: "/a", sessions: []sessions.Session{{UUID: "s"}}})
	m.ask.query, m.ask.answered = "q", "q"
	m.ask.groups = []ask.EvidenceGroup{{SessionUUID: "s"}}
	m = step(t, m, previewLoadedMsg{owner: tabAsk, gen: m.ask.openGen, msgs: []sessions.Message{{Content: "hi"}}})
	for _, width := range []int{120, 90} {
		want, _ := detailSize(width, 20)
		if m.activity.pane.width != want || m.ask.pane.width != want {
			t.Errorf("at %d columns: activity pane %d, ask pane %d, want %d", width, m.activity.pane.width, m.ask.pane.width, want)
		}
		m = step(t, m, tea.WindowSizeMsg{Width: 90, Height: 20})
	}
}
