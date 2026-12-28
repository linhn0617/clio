package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/sessions"
)

func TestCtrlRResume(t *testing.T) {
	const live, gone = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	dir := t.TempDir()
	d, err := db.Open(filepath.Join(dir, "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	file := filepath.Join(dir, "s.jsonl")
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for id, f := range map[string]string{live: file, gone: file + ".deleted"} {
		if _, err := d.Exec(`INSERT INTO sessions(uuid, source_file, turn_count, source) VALUES (?,?,1,'claude-code')`, id, f); err != nil {
			t.Fatal(err)
		}
	}
	model := func(active tab, id string) Model {
		m := step(t, newTest(d), tea.WindowSizeMsg{Width: 200, Height: 20})
		m.active = active
		m.search.results = []searchHit{{sessionUUID: id}}
		m.browse.sessions = []sessions.Session{{UUID: id}}
		return m
	}
	// press sends Ctrl-R, which must not quit or read inline, and returns the answer.
	press := func(m Model) (Model, tea.Msg) {
		t.Helper()
		next, cmd := m.Update(key(tea.KeyCtrlR))
		if cmd == nil {
			t.Fatal("ctrl-r on a session must start a lookup")
		}
		return next.(Model), cmd()
	}
	for _, active := range []tab{tabSearch, tabBrowse} {
		m, msg := press(model(active, live))
		next, cmd := m.Update(msg)
		if got := next.(Model).Resume(); !isQuit(cmd) || got != "claude --resume "+live {
			t.Errorf("tab %d: quit=%v resume=%q", active, isQuit(cmd), got)
		}

		// Any key before the answer arrives cancels it.
		next, cmd = step(t, m, key(tea.KeyDown)).Update(msg)
		if cmd != nil || next.(Model).Resume() != "" {
			t.Errorf("tab %d: a superseded lookup must be dropped", active)
		}

		for id, want := range map[string]string{
			gone:     noResumeNotice,
			"no-row": "can't resume: " + sessions.ErrNotFound.Error(),
		} {
			m, msg := press(model(active, id))
			next, cmd := m.Update(msg)
			m = next.(Model)
			if cmd != nil || m.Resume() != "" || !strings.Contains(m.View(), want) {
				t.Errorf("tab %d, %s: want to stay open with %q:\n%s", active, id, want, m.View())
			}
			if m = step(t, m, key(tea.KeyDown)); strings.Contains(m.View(), "can't resume") {
				t.Errorf("tab %d: the notice must clear on the next key", active)
			}
		}
	}
	// New results can move the selection to another session without a key press.
	m, msg := press(model(tabBrowse, live))
	m.browse.sessions = []sessions.Session{{UUID: gone}}
	if next, cmd := m.Update(msg); cmd != nil || next.(Model).Resume() != "" {
		t.Error("an answer for a session no longer selected must be dropped")
	}
	for _, active := range []tab{tabActivity, tabAsk} {
		next, cmd := model(active, live).Update(key(tea.KeyCtrlR))
		if cmd != nil || next.(Model).Resume() != "" {
			t.Errorf("tab %d has no session selection to resume", active)
		}
	}
	// Quitting any other way prints nothing.
	if next, _ := model(tabBrowse, live).Update(key(tea.KeyEsc)); next.(Model).Resume() != "" {
		t.Error("esc must not choose a session")
	}
}

// With the only connection busy, Ctrl-R must return at once and Esc must still quit.
func TestCtrlRDoesNotBlockOnABusyIndex(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tx, err := d.Begin() // holds the single connection
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	m := newTest(d)
	m.active = tabBrowse
	m.browse.sessions = []sessions.Session{{UUID: "x"}}
	done := make(chan bool, 1)
	go func() {
		next, _ := m.Update(key(tea.KeyCtrlR))
		_, cmd := next.Update(key(tea.KeyEsc))
		done <- isQuit(cmd)
	}()
	select {
	case quit := <-done:
		if !quit {
			t.Error("esc must quit")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ctrl-r waited for the busy connection")
	}
}
