package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	for _, active := range []tab{tabSearch, tabBrowse} {
		next, cmd := model(active, live).Update(key(tea.KeyCtrlR))
		if got := next.(Model).Resume(); !isQuit(cmd) || got != "claude --resume "+live {
			t.Errorf("tab %d: quit=%v resume=%q", active, isQuit(cmd), got)
		}

		next, cmd = model(active, gone).Update(key(tea.KeyCtrlR))
		m := next.(Model)
		if cmd != nil || m.Resume() != "" || !strings.Contains(m.View(), noResumeNotice) {
			t.Errorf("tab %d: a session without a transcript must stay open with a notice:\n%s", active, m.View())
		}
		if m = step(t, m, key(tea.KeyDown)); strings.Contains(m.View(), noResumeNotice) {
			t.Errorf("tab %d: the notice must clear on the next key", active)
		}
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
