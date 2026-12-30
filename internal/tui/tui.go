// Package tui is clio's interactive dashboard: a Bubble Tea presentation layer
// over the existing search / sessions / ask data layer.
package tui

import (
	"context"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/sessions"
)

// tabNames are the tab-bar labels, indexed by tab.
var tabNames = [tabCount]string{"Search", "Browse", "Activity", "Ask"}

// tab identifies a dashboard view.
type tab int

const (
	tabSearch tab = iota
	tabBrowse
	tabActivity
	tabAsk
	tabCount

	// tabActivityList is no tab: it owns the messages of the session list opened on the
	// Activity tab, whose own details load under tabActivity.
	tabActivityList
)

// Model is the root dashboard model: the active tab, shared geometry, and the
// four sub-views it routes to.
type Model struct {
	active        tab
	width, height int
	db            *db.DB
	search        searchView
	browse        browseView
	activity      activityView
	ask           askView
	ctx           context.Context
	resume        string // set by Ctrl-R: printed by the caller after the UI exits
	resumeGen     int    // see resumeMsg
	notice        string // shown in place of the tab bar until the next key
}

// noResumeNotice explains a Ctrl-R that found nothing to print.
const noResumeNotice = "can't resume: transcript deleted, or session type not supported"

// openFirstNotice answers a Ctrl-R on an Activity entry, which stands for many sessions.
const openFirstNotice = "to resume, press Enter and pick a conversation"

// Resume is the command chosen with Ctrl-R, or "".
func (m Model) Resume() string { return m.resume }

// resumeMsg carries the looked-up command. A key pressed since the Ctrl-R bumps
// resumeGen, so an answer the user has moved on from is dropped.
type resumeMsg struct {
	gen int
	id  string
	cmd string
	err error
}

// selectedSession is the session Ctrl-R acts on, or "".
func (m Model) selectedSession() string {
	switch m.active {
	case tabSearch:
		return m.search.selectedSession()
	case tabBrowse:
		return m.browse.selectedSession()
	case tabActivity:
		return m.activity.selectedSession()
	case tabAsk:
		return m.ask.selectedSession()
	}
	return ""
}

// lookupResume reads the selected session's resume command off the UI goroutine:
// the index has one connection, which a slow query may be holding.
func (m Model) lookupResume() tea.Cmd {
	id, gen, database, ctx := m.selectedSession(), m.resumeGen, m.db, orBackground(m.ctx)
	if id == "" || database == nil {
		return nil
	}
	return func() tea.Msg {
		c, err := sessions.ResumeCommand(ctx, database, id)
		return resumeMsg{gen: gen, id: id, cmd: c, err: err}
	}
}

// applyResume quits with the command, or says why there is none.
func (m Model) applyResume(msg resumeMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.gen != m.resumeGen || msg.id != m.selectedSession():
		return m, nil
	case msg.err != nil:
		m.notice = "can't resume: " + oneLine(msg.err.Error())
		return m, nil
	case msg.cmd == "":
		m.notice = noResumeNotice
		return m, nil
	}
	m.resume = msg.cmd
	return m, tea.Quit
}

// New builds the root model over an open index. ctx is threaded into every
// sub-view so their database queries are cancelled when the program exits. source
// ("" / "claude-code" | "codex" | "antigravity" | "all") scopes the data views to one tool.
func New(ctx context.Context, database *db.DB, source string) Model {
	return Model{
		db:       database,
		ctx:      ctx,
		search:   searchView{db: database, ctx: ctx, source: source},
		browse:   browseView{db: database, ctx: ctx, source: source},
		activity: activityView{db: database, ctx: ctx, source: source},
		ask:      askView{db: database, ctx: ctx, source: source},
	}
}

// Init kicks off the list loads for the tabs that show data immediately.
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.browse.load(), m.activity.load())
}

// inputFocused reports whether the active tab has a focused text input, in which
// case 'q' and the digit keys are text rather than shortcuts.
func (m Model) inputFocused() bool {
	switch m.active {
	case tabSearch, tabAsk:
		return true
	case tabBrowse:
		return m.browse.filtering
	case tabActivity:
		return m.activity.opened && m.activity.open.filtering
	}
	return false
}

// back undoes the active view's last step in: a project filter, an opened conversation.
// ok is false when there is nothing to undo, and Esc quits.
func (m Model) back() (_ Model, cmd tea.Cmd, ok bool) {
	switch m.active {
	case tabBrowse:
		m.browse, cmd, ok = m.browse.back()
	case tabActivity:
		m.activity, cmd, ok = m.activity.back()
	case tabAsk:
		m.ask, ok = m.ask.back()
	}
	return m, cmd, ok
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		// Reserve the tab-bar row when sizing the sub-views, clamped to ≥1 so a
		// tiny terminal doesn't underflow to 0 (which renders as an unsized 24).
		return m.routeAll(tea.WindowSizeMsg{Width: msg.Width, Height: max(msg.Height-1, 1)})
	case resumeMsg:
		return m.applyResume(msg)
	case tea.KeyMsg:
		m.notice = ""
		m.resumeGen++
		if m.inputFocused() && (msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace) {
			return m.routeActive(msg) // text, even when it spells the name of a key
		}
		switch msg.String() {
		case "ctrl+r":
			if m.active == tabActivity && !m.activity.opened && len(m.activity.entries) > 0 {
				m.notice = openFirstNotice
				return m, nil
			}
			return m, m.lookupResume()
		case "esc":
			if m, cmd, ok := m.back(); ok {
				return m, cmd
			}
			return m, tea.Quit
		case "ctrl+c":
			return m, tea.Quit
		case "tab":
			m.active = (m.active + 1) % tabCount
			return m, nil
		case "shift+tab":
			m.active = (m.active - 1 + tabCount) % tabCount
			return m, nil
		case "q":
			return m, tea.Quit
		case "1", "2", "3", "4":
			m.active = tab(msg.String()[0] - '1')
			return m, nil
		}
		// Any key not consumed as a shortcut goes to the focused view.
		return m.routeActive(msg)
	default:
		// Async/data messages route to every view so background results aren't lost.
		return m.routeAll(msg)
	}
}

// routeActive forwards a message to the active sub-view only.
func (m Model) routeActive(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch m.active {
	case tabSearch:
		m.search, cmd = m.search.Update(msg)
	case tabBrowse:
		m.browse, cmd = m.browse.Update(msg)
	case tabActivity:
		m.activity, cmd = m.activity.Update(msg)
	case tabAsk:
		m.ask, cmd = m.ask.Update(msg)
	}
	return m, cmd
}

// routeAll forwards a message to every sub-view, batching their commands. Each
// sub-view ignores message types it does not own.
func (m Model) routeAll(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	var c tea.Cmd
	m.search, c = m.search.Update(msg)
	cmds = append(cmds, c)
	m.browse, c = m.browse.Update(msg)
	cmds = append(cmds, c)
	m.activity, c = m.activity.Update(msg)
	cmds = append(cmds, c)
	m.ask, c = m.ask.Update(msg)
	cmds = append(cmds, c)
	return m, tea.Batch(cmds...)
}

// View renders the tab bar above the active sub-view.
func (m Model) View() string {
	return m.tabBar() + m.activeView()
}

func (m Model) tabBar() string {
	if m.notice != "" { // in place of the labels: beside them it is cut at 80 columns
		return clampRow(errorStyle.Render(m.notice), m.width) + "\n"
	}
	var b strings.Builder
	b.WriteString("clio")
	for i, n := range tabNames {
		if tab(i) == m.active {
			if noColor() {
				b.WriteString(" [" + n + "]")
			} else {
				b.WriteString("  " + accentStyle.Render(n) + " ")
			}
		} else {
			b.WriteString("  " + dimStyle.Render(n) + " ")
		}
	}
	return clampRow(b.String(), m.width) + "\n"
}

func (m Model) activeView() string {
	switch m.active {
	case tabSearch:
		return m.search.View()
	case tabBrowse:
		return m.browse.View()
	case tabActivity:
		return m.activity.View()
	case tabAsk:
		return m.ask.View()
	}
	return ""
}
