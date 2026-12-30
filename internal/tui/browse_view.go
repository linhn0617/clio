package tui

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/registry"
	"github.com/linhn0617/clio/internal/sessions"
)

// everySession lists without a limit. The listing query reads every session before it
// cuts, so asking for fewer is not faster.
const everySession = math.MaxInt32

// browseView lists sessions, all or those of the projects the filter matches, with a
// preview of the selected session's messages. The Activity view opens one too, over the
// sessions behind an entry.
type browseView struct {
	db            *db.DB
	ctx           context.Context
	width, height int
	owner         tab    // whose async messages are ours: 0 is the Browse tab
	title         string // what the list is about, shown above it; "" on the Browse tab
	filter        string // project filter: every word must be in the project's path
	filtering     bool   // the filter is being typed
	source        string // source filter: "" / "claude-code" | "codex" | "antigravity" | "all"
	sessions      []sessions.Session
	expanded      map[string]bool               // parent uuid -> expanded in the list
	kids          map[string][]sessions.Session // parent uuid -> its subagents (lazy)
	selected      int                           // index into the flattened rows()
	loaded        bool
	err           error
	previewGen    int // bumps on each preview load; stale preview responses are dropped
	previewMsgs   []sessions.Message
	previewErr    error
	pane          pane             // previewMsgs, wrapped for the current width
	tokens        map[string]int64 // session uuid -> total tokens (absent = no usage data)
	staleUsage    map[string]bool  // session uuid -> values not current (see sessions.UsageSessionRow)
}

// browseLoadedMsg carries the recent sessions loaded for the list.
type browseLoadedMsg struct {
	sessions []sessions.Session
	tokens   map[string]int64
	stale    map[string]bool
	err      error
}

// browseRow is one flattened display row: a top-level session, or an indented
// subagent child shown under its expanded parent.
type browseRow struct {
	sess  sessions.Session
	child bool
}

// browseChildrenLoadedMsg carries a parent's subagents, fetched lazily on expand.
type browseChildrenLoadedMsg struct {
	owner    tab // the asking view's owner field
	parent   string
	children []sessions.Session
	tokens   map[string]int64
	stale    map[string]bool
	err      error
}

// rows flattens the top-level sessions, inserting the children of any expanded
// parent immediately beneath it. Navigation and rendering operate over these rows.
func (v browseView) rows() []browseRow {
	out := make([]browseRow, 0, len(v.sessions))
	match := projectMatcher(v.filter)
	for _, s := range v.sessions {
		if !match(s.ProjectPath) {
			continue
		}
		out = append(out, browseRow{sess: s})
		if v.expanded[s.UUID] {
			for _, c := range v.kids[s.UUID] {
				out = append(out, browseRow{sess: c, child: true})
			}
		}
	}
	return out
}

// parentRowIndex returns the flattened-row index of a top-level parent, or -1.
func (v browseView) parentRowIndex(uuid string) int {
	for i, r := range v.rows() {
		if !r.child && r.sess.UUID == uuid {
			return i
		}
	}
	return -1
}

// projectMatcher reports whether a project's path has every word of the filter, in any
// letter case. The home directory is left out: it is in nearly every path.
func projectMatcher(filter string) func(path string) bool {
	want := strings.Fields(strings.ToLower(filter))
	if len(want) == 0 {
		return func(string) bool { return true }
	}
	home, _ := os.UserHomeDir()
	return func(path string) bool {
		if rest, ok := strings.CutPrefix(path, home); ok && home != "" && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
			path = "~" + rest
		}
		path = strings.ToLower(path)
		for _, w := range want {
			if !strings.Contains(path, w) {
				return false
			}
		}
		return true
	}
}

// setFilter changes the project filter. The selection stays on its session while that
// is still listed, and goes to the first one otherwise.
func (v browseView) setFilter(filter string) (browseView, tea.Cmd) {
	was := v.selectedSession()
	v.filter, v.selected = filter, 0
	for i, r := range v.rows() {
		if r.sess.UUID == was {
			v.selected = i
			break
		}
	}
	if v.selectedSession() == was {
		return v, nil
	}
	return v.selectPreview()
}

// back drops the project filter; ok is false when there is none to drop.
func (v browseView) back() (_ browseView, cmd tea.Cmd, ok bool) {
	if !v.filtering && v.filter == "" {
		return v, nil, false
	}
	v.filtering = false
	v, cmd = v.setFilter("")
	return v.resized(), cmd, true
}

// ownerTab is the owner tag on this view's async messages.
func (v browseView) ownerTab() tab {
	if v.owner == 0 {
		return tabBrowse
	}
	return v.owner
}

// header is the rows above the panes: what the list is about, and the project filter. A
// tiny terminal keeps the rows for the list, then the filter.
func (v browseView) header() []string {
	var out []string
	if v.title != "" {
		w := v.width
		if w <= 0 {
			w = 80
		}
		out = append(out, dimStyle.Render(cutLeft(v.title, w)))
	}
	if v.filtering || v.filter != "" {
		out = append(out, inputRow("project:", v.filter, v.width, v.filtering))
	}
	if h := v.height; h > 0 {
		out = out[len(out)-min(len(out), max(h-2, 0)):]
	}
	return out
}

// bodyHeight is the height left under the header.
func (v browseView) bodyHeight() int { return max(v.height-len(v.header()), 1) }

// resized holds the preview at its ends after the pane's height changed.
func (v browseView) resized() browseView {
	_, h := detailSize(v.width, v.bodyHeight())
	v.pane = v.pane.scrolled(0, h)
	return v
}

// load fetches the sessions for the list.
func (v browseView) load() tea.Cmd {
	database, source, ctx := v.db, v.source, orBackground(v.ctx)
	if database == nil {
		return nil
	}
	return func() tea.Msg {
		ss, err := sessions.ListSessions(ctx, database,
			sessions.ListFilter{Source: source, Limit: everySession})
		msg := browseLoadedMsg{sessions: ss, err: err}
		if err == nil && len(ss) > 0 {
			uuids := make([]string, len(ss))
			for i, s := range ss {
				uuids[i] = s.UUID
			}
			// Best-effort: the listing renders without the token column on error.
			if totals, stale, terr := sessions.SessionTotalTokens(ctx, database, uuids); terr == nil {
				msg.tokens, msg.stale = totals, stale
			}
		}
		return msg
	}
}

// loadChildren fetches a parent's subagents so they can nest under it on expand.
func (v browseView) loadChildren(parent string) tea.Cmd {
	database, ctx, owner := v.db, orBackground(v.ctx), v.owner
	if database == nil {
		return nil
	}
	return func() tea.Msg {
		cs, err := sessions.ListSessions(ctx, database,
			sessions.ListFilter{ParentSession: parent})
		msg := browseChildrenLoadedMsg{owner: owner, parent: parent, children: cs, err: err}
		if err == nil && len(cs) > 0 {
			uuids := make([]string, len(cs))
			for i, c := range cs {
				uuids[i] = c.UUID
			}
			if totals, stale, terr := sessions.SessionTotalTokens(ctx, database, uuids); terr == nil {
				msg.tokens, msg.stale = totals, stale
			}
		}
		return msg
	}
}

func (v browseView) Update(msg tea.Msg) (browseView, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
		v.pane = pane{} // wrapped for another width
		v.pane = v.preview()
	case browseLoadedMsg:
		if v.ownerTab() != tabBrowse {
			return v, nil
		}
		v.sessions, v.err, v.selected, v.loaded = msg.sessions, msg.err, 0, true
		v.tokens, v.staleUsage = msg.tokens, msg.stale
		v.expanded, v.kids = nil, nil
		v.previewMsgs, v.previewErr, v.pane = nil, nil, pane{}
		return v.loadPreview()
	case browseChildrenLoadedMsg:
		if msg.err == nil && msg.owner == v.owner {
			_, already := v.kids[msg.parent]
			// On the FIRST arrival, keep the selection on the same session: if the
			// parent is expanded and the selection sits below it, the children inserted
			// above shift it down. A duplicate reply (re-expanded before the first load
			// returned) inserts no new rows, so it must not shift again.
			if !already && v.expanded[msg.parent] {
				if pIdx := v.parentRowIndex(msg.parent); pIdx >= 0 && v.selected > pIdx {
					v.selected += len(msg.children)
				}
			}
			if v.kids == nil {
				v.kids = map[string][]sessions.Session{}
			}
			v.kids[msg.parent] = msg.children
			for uuid, t := range msg.tokens {
				if v.tokens == nil {
					v.tokens = map[string]int64{}
				}
				v.tokens[uuid] = t
			}
			for uuid, st := range msg.stale {
				if v.staleUsage == nil {
					v.staleUsage = map[string]bool{}
				}
				v.staleUsage[uuid] = st
			}
		}
	case previewLoadedMsg:
		if msg.owner == v.ownerTab() && msg.gen == v.previewGen { // ours, and not superseded
			v.previewMsgs, v.previewErr = msg.msgs, msg.err
			v.pane = pane{}
			v.pane = v.preview()
		}
	case detailTickMsg:
		if msg.owner == v.ownerTab() && msg.gen == v.previewGen { // debounce settled, still current
			return v, v.previewCmd()
		}
	case tea.KeyMsg:
		// Unless the filter is being typed, j/k also navigate the flattened list, and
		// Enter expands or collapses the selected parent's subagents.
		if v.filtering {
			if msg.Type == tea.KeyEnter {
				v.filtering = false
				return v.resized(), nil
			}
			if filter, ok := editQuery(v.filter, msg); ok {
				return v.setFilter(filter)
			}
		} else if s := msg.String(); s == "/" || s == "／" { // full width: what a Chinese input method types
			v.filtering = true
			return v.resized(), nil
		} else {
			msg = vimKey(msg)
		}
		_, h := detailSize(v.width, v.bodyHeight())
		if n := scrollKey(msg, h); n != 0 {
			v.pane = v.preview().scrolled(n, h)
			return v, nil
		}
		if msg.Type == tea.KeyEnter {
			return v.toggleExpand()
		}
		if to, moved := moveSelection(msg, v.selected, len(v.rows())); moved {
			v.selected = to
			return v.selectPreview()
		}
	}
	return v, nil
}

// selectedSession is the UUID of the current selection, or "" when there is none.
func (v browseView) selectedSession() string {
	rows := v.rows()
	if v.selected >= 0 && v.selected < len(rows) {
		return rows[v.selected].sess.UUID
	}
	return ""
}

// toggleExpand expands or collapses the selected parent's subagents, fetching them
// on first expand. A no-op on a child row or a parent with no subagents.
func (v browseView) toggleExpand() (browseView, tea.Cmd) {
	rows := v.rows()
	if v.selected < 0 || v.selected >= len(rows) {
		return v, nil
	}
	r := rows[v.selected]
	if r.child || r.sess.SubagentCount == 0 {
		return v, nil
	}
	if v.expanded == nil {
		v.expanded = map[string]bool{}
	}
	if v.expanded[r.sess.UUID] {
		v.expanded[r.sess.UUID] = false
		return v, nil
	}
	v.expanded[r.sess.UUID] = true
	if _, ok := v.kids[r.sess.UUID]; ok {
		return v, nil // children already loaded
	}
	return v, v.loadChildren(r.sess.UUID)
}

// loadPreview bumps the preview generation and starts the debounce timer; the
// matching detailTickMsg fires the query, so holding j/k coalesces into one load.
func (v browseView) loadPreview() (browseView, tea.Cmd) {
	v.previewGen++
	return v, scheduleDetail(v.ownerTab(), v.previewGen)
}

// previewCmd reads the selected session's messages, tagged with the current
// preview generation so a slower response for an earlier selection is dropped.
func (v browseView) previewCmd() tea.Cmd {
	return loadSessionPreview(v.ctx, v.db, v.selectedSession(), v.ownerTab(), v.previewGen)
}

// selectPreview drops the previous session's preview before loading the new
// selection's, so the preview pane never shows the wrong conversation.
func (v browseView) selectPreview() (browseView, tea.Cmd) {
	v.previewMsgs, v.previewErr, v.pane = nil, nil, pane{}
	return v.loadPreview()
}

// preview is the wrapped preview, built when it is not there yet.
func (v browseView) preview() pane {
	if v.pane.width > 0 || len(v.previewMsgs) == 0 {
		return v.pane
	}
	w, h := detailSize(v.width, v.bodyHeight())
	blocks := messageBlocks(v.previewMsgs, -1)
	if len(v.previewMsgs) >= previewMessageLimit {
		blocks = append(blocks, moreBlock(v.selectedSession()))
	}
	return newPane(blocks, nil, w, h)
}

// View renders the master-detail layout: the session list on the left, the
// selected session's preview on the right, and a status line beneath.
func (v browseView) View() string {
	return strings.Join(append(v.header(),
		masterDetail(v.width, v.bodyHeight(), v.renderList, v.renderPreview(), v.statusLine())), "\n")
}

func (v browseView) renderPreview() string {
	rows := v.rows()
	switch {
	case v.previewErr != nil:
		return errorRow("preview: " + v.previewErr.Error())
	case len(v.previewMsgs) == 0 || v.selected >= len(rows):
		return ""
	}
	s := rows[v.selected].sess
	_, h := detailSize(v.width, v.bodyHeight())
	return v.preview().view(facts(projectName(s.ProjectPath), fullDate(s.EndedAt), shortID(s.UUID)), h)
}

func (v browseView) renderList(w, h int) string {
	rows := v.rows()
	if len(rows) == 0 {
		if len(v.sessions) > 0 {
			return dimStyle.Render("No project matches.")
		}
		if v.loaded {
			return dimStyle.Render("No sessions.")
		}
		return dimStyle.Render("Loading…")
	}
	var lines []string
	now := time.Now()
	start, end := visibleWindow(v.selected, len(rows), max(h/itemHeight, 1))
	for i := start; i < end; i++ {
		r := rows[i]
		var lead, indent, subagents string
		if r.child {
			typ := oneLine(r.sess.AgentType)
			if typ == "" {
				typ = "subagent"
			}
			lead, indent = "  ↳ ("+typ+") ", "    "
		} else if r.sess.SubagentCount > 0 {
			caret := "▸"
			if v.expanded[r.sess.UUID] {
				caret = "▾"
			}
			subagents = fmt.Sprintf("%s+%d", caret, r.sess.SubagentCount)
		}
		if lbl := registry.Label(r.sess.Source); lbl != "" {
			lead += lbl + " "
		}
		lines = append(lines,
			listRow(w, i == v.selected, dim(lead), plain(sessionTitle(r.sess))),
			listRow(w, i == v.selected, dim(indent+facts(shortDate(r.sess.EndedAt, now), subagents,
				projectName(r.sess.ProjectPath), tokenCount(v.tokens, v.staleUsage, r.sess.UUID)))))
	}
	return strings.Join(lines, "\n")
}

// sessionTitle is a session's title, or its id when it has none.
func sessionTitle(s sessions.Session) string {
	if t := oneLine(s.Title); t != "" {
		return t
	}
	return shortID(s.UUID)
}

// tokenCount is a session's "1.2M tok", or "" without usage data.
func tokenCount(tokens map[string]int64, stale map[string]bool, uuid string) string {
	t, ok := tokens[uuid]
	if !ok {
		return ""
	}
	if stale[uuid] {
		return humanTokens(t) + " tok, stale"
	}
	return humanTokens(t) + " tok"
}

func (v browseView) statusLine() string {
	if v.err != nil {
		return errorRow(v.err.Error())
	}
	esc := hintQuit
	if v.filtering || v.filter != "" {
		esc = hint{"Esc", "all projects"}
	} else if v.title != "" {
		esc = hintBack
	}
	rows := v.rows()
	if v.selected >= len(rows) {
		return statusRow("", hintTab, esc)
	}
	hints := []hint{hintSelect, hintScroll}
	if r := rows[v.selected]; v.filtering {
		hints = append(hints, hint{"Enter", "done"})
	} else {
		if !r.child && r.sess.SubagentCount > 0 {
			hints = append(hints, hint{"Enter", "subagents"})
		}
		if v.filter == "" {
			hints = append(hints, hint{"/", "project"})
		}
	}
	return statusRow(place(v.selected, len(rows), 0), append(hints, hintResume, esc)...)
}

// humanTokens compacts a token count for the list row ("1.2M", "34k").
func humanTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d", n)
	}
}
