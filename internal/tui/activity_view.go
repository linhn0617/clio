package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/sessions"
)

const activityListLimit = 50

// activityKinds are the activity dimensions the view cycles through. Only kinds
// with a session drill-down (Touched / Ran / Tool filters) are included.
var activityKinds = []struct{ kind, label string }{
	{"file", "files"},
	{"command", "commands"},
	{"tool", "tools"},
}

// activityView shows the most frequent files / commands / tools, and drills the
// selected entry into the sessions that touched / ran / used it.
type activityView struct {
	db            *db.DB
	ctx           context.Context
	source        string // source filter: "" / "claude-code" | "codex" | "antigravity" | "all"
	width, height int
	kindIdx       int
	entries       []sessions.ActivityCount
	selected      int
	loaded        bool
	err           error
	drillGen      int // bumps on each drill load; debounce ticks and stale results are dropped
	drill         []sessions.Session
	drillTokens   map[string]int64
	drillStale    map[string]bool
	drillErr      error
	pane          pane // drill, wrapped for the current width
	opening       bool // Enter was pressed before the drill arrived
	opened        bool // the drill's sessions are open as a list, in open
	open          browseView
}

// activityLoadedMsg carries the top values for a kind; keyed by kind so a load
// that finishes after the kind changed is dropped.
type activityLoadedMsg struct {
	kind    string
	entries []sessions.ActivityCount
	err     error
}

// activityDrillMsg carries the sessions for a selected entry; keyed by kind and
// value so a drill that finishes after the kind or selection changed is dropped.
type activityDrillMsg struct {
	kind     string
	value    string
	sessions []sessions.Session
	tokens   map[string]int64
	stale    map[string]bool
	err      error
}

func (v activityView) currentKind() string  { return activityKinds[v.kindIdx].kind }
func (v activityView) currentLabel() string { return activityKinds[v.kindIdx].label }

// selectedValue is the value of the current entry, or "" when there is none.
func (v activityView) selectedValue() string {
	if v.selected >= 0 && v.selected < len(v.entries) {
		return v.entries[v.selected].Value
	}
	return ""
}

// switchKind drops the previous kind's rows, drill, and selection so the list
// never shows stale data under the new kind's label, then reloads.
func (v activityView) switchKind() (activityView, tea.Cmd) {
	v.entries, v.drill, v.drillErr, v.pane = nil, nil, nil, pane{}
	v.selected, v.loaded = 0, false
	return v, v.load()
}

// selectDrill drops the previous entry's drill before loading the new
// selection's, so the detail pane never shows sessions for a different value.
func (v activityView) selectDrill() (activityView, tea.Cmd) {
	v.drill, v.drillErr, v.pane = nil, nil, pane{}
	return v.scheduleDrill()
}

// scheduleDrill bumps the drill generation and starts the debounce timer; the
// matching detailTickMsg fires the query, so holding j/k coalesces into one drill.
func (v activityView) scheduleDrill() (activityView, tea.Cmd) {
	v.drillGen++
	return v, scheduleDetail(tabActivity, v.drillGen)
}

// openDrill lists the drill's sessions in place of the entries, each with its preview.
func (v activityView) openDrill() (activityView, tea.Cmd) {
	v.opening = false
	if len(v.drill) == 0 {
		return v, nil
	}
	v.opened = true
	v.open = browseView{
		db: v.db, ctx: v.ctx, source: v.source, width: v.width, height: v.height,
		owner: tabActivityList, title: v.currentLabel() + ": " + oneLine(v.selectedValue()),
		sessions: v.drill, tokens: v.drillTokens, staleUsage: v.drillStale, loaded: true,
		previewGen: v.open.previewGen, // so a preview still loading for the last list is dropped
	}
	var cmd tea.Cmd
	v.open, cmd = v.open.loadPreview()
	return v, cmd
}

// back leaves the project filter, then the open list; ok is false when neither is there.
func (v activityView) back() (_ activityView, cmd tea.Cmd, ok bool) {
	switch {
	case v.opening:
		v.opening = false
	case !v.opened:
		return v, nil, false
	default:
		if v.open, cmd, ok = v.open.back(); !ok {
			v.opened = false
		}
	}
	return v, cmd, true
}

// selectedSession is the session selected in the open list, or "".
func (v activityView) selectedSession() string {
	if !v.opened {
		return ""
	}
	return v.open.selectedSession()
}

// load aggregates the top values of the current kind.
func (v activityView) load() tea.Cmd {
	database, source, ctx := v.db, v.source, orBackground(v.ctx)
	if database == nil {
		return nil
	}
	kind := v.currentKind()
	return func() tea.Msg {
		ac, err := sessions.ActivityByKind(ctx, database, kind, 0, "", source, activityListLimit)
		return activityLoadedMsg{kind: kind, entries: ac, err: err}
	}
}

// drillCmd lists the sessions behind the selected entry, filtered by the kind.
func (v activityView) drillCmd() tea.Cmd {
	database, value, ctx := v.db, v.selectedValue(), orBackground(v.ctx)
	if database == nil || value == "" {
		return nil
	}
	kind := v.currentKind()
	filter := sessions.ListFilter{Limit: everySession, TargetKind: kind, TargetValue: value, Source: v.source}
	return func() tea.Msg {
		ss, err := sessions.ListSessions(ctx, database, filter)
		msg := activityDrillMsg{kind: kind, value: value, sessions: ss, err: err}
		if err == nil && len(ss) > 0 {
			uuids := make([]string, len(ss))
			for i, sess := range ss {
				uuids[i] = sess.UUID
			}
			// Best-effort: the drill list renders without tokens on error.
			if totals, stale, terr := sessions.SessionTotalTokens(ctx, database, uuids); terr == nil {
				msg.tokens, msg.stale = totals, stale
			}
		}
		return msg
	}
}

func (v activityView) Update(msg tea.Msg) (activityView, tea.Cmd) {
	if v.opened {
		var cmd tea.Cmd
		v.open, cmd = v.open.Update(msg)
		if _, size := msg.(tea.WindowSizeMsg); !size {
			return v, cmd
		}
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
		v.pane = pane{} // wrapped for another width
		v.pane = v.detail()
	case activityLoadedMsg:
		if msg.kind == v.currentKind() {
			v.entries, v.err, v.selected, v.loaded = msg.entries, msg.err, 0, true
			v.drill, v.drillErr, v.pane = nil, nil, pane{}
			return v.scheduleDrill()
		}
	case activityDrillMsg:
		if msg.kind == v.currentKind() && msg.value == v.selectedValue() {
			v.drill, v.drillErr = msg.sessions, msg.err
			v.drillTokens, v.drillStale = msg.tokens, msg.stale
			v.pane = pane{}
			v.pane = v.detail()
			if v.opening {
				return v.openDrill()
			}
		}
	case detailTickMsg:
		if msg.owner == tabActivity && msg.gen == v.drillGen { // debounce settled, still current
			return v, v.drillCmd()
		}
	case tea.KeyMsg:
		v.opening = false
		if msg.Type == tea.KeyEnter {
			v.opening = len(v.entries) > 0 && v.drillErr == nil
			if len(v.drill) == 0 {
				return v, nil // opens when it arrives
			}
			return v.openDrill()
		}
		_, h := detailSize(v.width, v.height)
		if n := scrollKey(msg, h); n != 0 {
			v.pane = v.detail().scrolled(n, h)
			return v, nil
		}
		if to, moved := moveSelection(vimKey(msg), v.selected, len(v.entries)); moved {
			v.selected = to
			return v.selectDrill()
		}
		switch msg.String() {
		case "left", "h":
			v.kindIdx = (v.kindIdx - 1 + len(activityKinds)) % len(activityKinds)
			return v.switchKind()
		case "right", "l":
			v.kindIdx = (v.kindIdx + 1) % len(activityKinds)
			return v.switchKind()
		}
	}
	return v, nil
}

// View renders the master-detail layout: the activity entries on the left, the
// drilled sessions on the right, and a status line beneath.
func (v activityView) View() string {
	if v.opened {
		return v.open.View()
	}
	return masterDetail(v.width, v.height, v.renderList, v.renderDrill(), v.statusLine())
}

func (v activityView) renderList(w, h int) string {
	if len(v.entries) == 0 {
		if v.loaded {
			return dimStyle.Render("No activity.")
		}
		return dimStyle.Render("Loading…")
	}
	var lines []string
	start, end := visibleWindow(v.selected, len(v.entries), h)
	for i := start; i < end; i++ {
		e := v.entries[i]
		count := fmt.Sprintf(" %d", e.Count)
		room := max(w-cellWidth(selectionMarker)-len(count), 1)
		value := oneLine(e.Value)
		if v.currentKind() == "file" {
			value = cutLeft(value, room) // the end of a path tells files apart
		} else {
			value = cut(value, room)
		}
		pad := strings.Repeat(" ", max(room-cellWidth(value), 0))
		lines = append(lines, listRow(w, i == v.selected, plain(value+pad), dim(count)))
	}
	return strings.Join(lines, "\n")
}

// detail lists the sessions behind the selected entry.
func (v activityView) detail() pane {
	if v.pane.width > 0 || len(v.drill) == 0 {
		return v.pane
	}
	w, h := detailSize(v.width, v.height)
	now := time.Now()
	blocks := make([]block, len(v.drill))
	for i, s := range v.drill {
		blocks[i] = block{text: sessionTitle(s) + "\n" + facts(shortDate(s.EndedAt, now),
			projectName(s.ProjectPath), tokenCount(v.drillTokens, v.drillStale, s.UUID), shortID(s.UUID))}
	}
	return newPane(blocks, nil, w, h)
}

func (v activityView) renderDrill() string {
	if v.drillErr != nil {
		return errorRow("drill error: " + v.drillErr.Error())
	}
	if len(v.drill) == 0 {
		return ""
	}
	_, h := detailSize(v.width, v.height)
	return v.detail().view(oneLine(v.selectedValue()), h)
}

func (v activityView) statusLine() string {
	if v.err != nil {
		return errorRow(v.err.Error())
	}
	return statusRow(facts(v.currentLabel(), place(v.selected, len(v.entries), activityListLimit)),
		hint{"←→", "files/commands/tools"}, hintSelect, hint{"Enter", "open"}, hintTab, hintQuit)
}
