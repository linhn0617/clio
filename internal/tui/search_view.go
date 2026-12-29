package tui

import (
	"context"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/registry"
	"github.com/linhn0617/clio/internal/search"
	"github.com/linhn0617/clio/internal/sessions"
)

// searchDebounce delays the query after the last keystroke so live search doesn't
// run on every character.
const searchDebounce = 200 * time.Millisecond

// searchResultLimit caps how many ranked hits the search view requests.
const searchResultLimit = 50

// searchHit is one result row the search view renders (a thin view of search.Result).
type searchHit struct {
	sessionUUID   string
	seq           int
	project       string
	role          string
	ts            int64
	snippet       string
	parentSession string // non-empty when the hit comes from a subagent transcript
	agentType     string // the subagent's type, when it is a subagent
	source        string // originating tool: "claude-code" | "codex" | "antigravity"
}

// searchView is the live-search tab: a query, its results, the selection, and a
// preview of the selected hit's session.
type searchView struct {
	db            *db.DB
	ctx           context.Context
	source        string // source filter: "" / "claude-code" | "codex" | "antigravity" | "all"
	width, height int
	query         string
	gen           int  // bumps on each query change; stale ticks/results are dropped
	searching     bool // a debounced query is pending; the list shows "Searching…"
	results       []searchHit
	selected      int
	err           error
	previewGen    int // bumps on each preview load; stale preview responses are dropped
	previewMsgs   []sessions.Message
	previewErr    error
	pane          pane               // previewMsgs, wrapped for the current width
	cancel        context.CancelFunc // stops the query that is running
}

type searchDebounceMsg struct{ gen int }

type searchResultsMsg struct {
	gen     int
	results []searchHit
	err     error
}

// scheduleSearch bumps the generation and starts the debounce timer; only the
// matching searchDebounceMsg will fire the query, so earlier keystrokes are dropped.
func (v searchView) scheduleSearch() (searchView, tea.Cmd) {
	v.gen++
	// The query changed: drop the previous query's hits and preview now so the UI
	// never shows or navigates results that no longer match the visible query, and
	// bump previewGen so an in-flight preview from the old selection is dropped.
	v.results, v.previewMsgs, v.previewErr, v.selected = nil, nil, nil, 0
	v.previewGen++
	v.pane = pane{}
	v.searching = true
	if v.cancel != nil { // the index has one connection: free it for the new query
		v.cancel()
		v.cancel = nil
	}
	g := v.gen
	return v, tea.Tick(searchDebounce, func(time.Time) tea.Msg { return searchDebounceMsg{gen: g} })
}

func (v searchView) Update(msg tea.Msg) (searchView, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
		v.pane = pane{} // wrapped for another width
		v.pane = v.preview()
	case searchDebounceMsg:
		if msg.gen == v.gen { // no newer keystroke since this was scheduled
			run := v
			run.ctx, v.cancel = context.WithCancel(orBackground(v.ctx))
			return v, run.runSearch(v.gen)
		}
	case searchResultsMsg:
		if msg.gen == v.gen { // ignore results from a superseded query
			v.results, v.err, v.selected = msg.results, msg.err, 0
			v.previewMsgs, v.previewErr, v.pane = nil, nil, pane{}
			v.searching = false
			if v.cancel != nil {
				v.cancel()
				v.cancel = nil
			}
			return v.loadPreview()
		}
	case previewLoadedMsg:
		if msg.owner == tabSearch && msg.gen == v.previewGen { // ours, and not superseded
			v.previewMsgs, v.previewErr = msg.msgs, msg.err
			v.pane = pane{}
			v.pane = v.preview()
		}
	case detailTickMsg:
		if msg.owner == tabSearch && msg.gen == v.previewGen { // debounce settled, still current
			return v, v.previewCmd()
		}
	case tea.KeyMsg:
		// The query input is focused: printable keys (including j/k/q) are query text.
		if q, ok := editQuery(v.query, msg); ok {
			v.query = q
			return v.scheduleSearch()
		}
		_, h := v.previewSize()
		if n := scrollKey(msg, h); n != 0 {
			v.pane = v.preview().scrolled(n, h)
			return v, nil
		}
		if to, moved := moveSelection(msg, v.selected, len(v.results)); moved {
			v.selected = to
			return v.selectPreview()
		}
	}
	return v, nil
}

// runSearch queries the index for the current query and returns the hits tagged
// with generation g (so a stale result can be dropped).
func (v searchView) runSearch(g int) tea.Cmd {
	q, database, source, ctx := v.query, v.db, v.source, orBackground(v.ctx)
	return func() tea.Msg {
		if database == nil || strings.TrimSpace(q) == "" {
			return searchResultsMsg{gen: g}
		}
		res, err := search.Search(ctx, database, search.Options{Query: q, Source: source, Limit: searchResultLimit, PlainSnippets: true})
		if err != nil {
			return searchResultsMsg{gen: g, err: err}
		}
		hits := make([]searchHit, len(res))
		for i, r := range res {
			hits[i] = searchHit{
				sessionUUID:   r.SessionUUID,
				seq:           r.Seq,
				project:       r.ProjectPath,
				role:          r.Role,
				ts:            r.TS,
				snippet:       r.Snippet,
				parentSession: r.ParentSession,
				agentType:     r.AgentType,
				source:        r.Source,
			}
		}
		return searchResultsMsg{gen: g, results: hits}
	}
}

// loadPreview bumps the preview generation and starts the debounce timer; the
// matching detailTickMsg fires the actual query, so holding ↑/↓ coalesces into
// one load for the final hit instead of one per intermediate row.
func (v searchView) loadPreview() (searchView, tea.Cmd) {
	v.previewGen++
	return v, scheduleDetail(tabSearch, v.previewGen)
}

// previewCmd reads a dialogue window around the selected hit, tagged with the
// current preview generation so a slower response for an earlier hit is dropped.
func (v searchView) previewCmd() tea.Cmd {
	if v.selected < 0 || v.selected >= len(v.results) {
		return nil
	}
	h := v.results[v.selected]
	return loadHitPreview(v.ctx, v.db, h.sessionUUID, h.seq, tabSearch, v.previewGen)
}

// selectedSession is the session of the selected hit, or "" when there is none.
func (v searchView) selectedSession() string {
	if v.selected >= 0 && v.selected < len(v.results) {
		return v.results[v.selected].sessionUUID
	}
	return ""
}

// selectedHitSeq is the in-session seq of the selected hit, marked in the preview;
// -1 when there is no selection.
func (v searchView) selectedHitSeq() int {
	if v.selected >= 0 && v.selected < len(v.results) {
		return v.results[v.selected].seq
	}
	return -1
}

// selectPreview drops the previous hit's preview before loading the new
// selection's, so the preview pane never shows the wrong conversation.
func (v searchView) selectPreview() (searchView, tea.Cmd) {
	v.previewMsgs, v.previewErr, v.pane = nil, nil, pane{}
	return v.loadPreview()
}

// previewSize is the size of the preview's scrolling part, below the prompt row.
func (v searchView) previewSize() (w, h int) { return detailSize(v.width, max(v.height-1, 1)) }

// preview is the wrapped preview, built when it is not there yet.
func (v searchView) preview() pane {
	if v.pane.width > 0 || len(v.previewMsgs) == 0 {
		return v.pane
	}
	w, h := v.previewSize()
	blocks := messageBlocks(v.previewMsgs, v.selectedHitSeq())
	after := 0
	for _, m := range v.previewMsgs {
		if m.Seq > v.selectedHitSeq() {
			after++
		}
	}
	if after >= previewHitAfter {
		blocks = append(blocks, moreBlock(v.selectedSession()))
	}
	return newPane(blocks, matcher(v.query), w, h)
}

// View renders the prompt above the master-detail layout: the results list on the
// left, the session preview on the right, and a status line beneath.
func (v searchView) View() string {
	return promptRow(">", v.query, v.width) + "\n" +
		masterDetail(v.width, max(v.height-1, 1), v.renderList, v.renderPreview(), v.statusLine())
}

func (v searchView) renderPreview() string {
	switch {
	case v.previewErr != nil:
		return errorRow("preview: " + v.previewErr.Error())
	case len(v.previewMsgs) == 0 || v.selected >= len(v.results):
		return ""
	}
	r := v.results[v.selected]
	_, h := v.previewSize()
	return v.preview().view(facts(projectName(r.project), fullDate(r.ts), shortID(r.sessionUUID)), h)
}

func (v searchView) renderList(w, h int) string {
	if len(v.results) == 0 {
		switch {
		case v.searching:
			return dimStyle.Render("Searching…")
		case strings.TrimSpace(v.query) == "":
			return dimStyle.Render("Type to search…")
		default:
			return dimStyle.Render("No matches.")
		}
	}
	var lines []string
	match, now := matcher(v.query), time.Now()
	start, end := visibleWindow(v.selected, len(v.results), max(h/itemHeight, 1))
	for i := start; i < end; i++ {
		r := v.results[i]
		var lead string
		if lbl := registry.Label(r.source); lbl != "" {
			lead = lbl + " "
		}
		if r.parentSession != "" {
			typ := oneLine(r.agentType)
			if typ == "" {
				typ = "subagent"
			}
			lead += "↳(" + typ + ") "
		}
		room := w - cellWidth(selectionMarker) - cellWidth(lead)
		what := append([]span{dim(lead)}, matchedSpans(r.snippet, match, room)...)
		lines = append(lines,
			listRow(w, i == v.selected, what...),
			listRow(w, i == v.selected, dim(facts(shortDate(r.ts, now), projectName(r.project)))))
	}
	return strings.Join(lines, "\n")
}

func (v searchView) statusLine() string {
	switch {
	case v.err != nil:
		return errorRow(v.err.Error())
	case v.previewErr != nil:
		return errorRow("preview: " + v.previewErr.Error())
	case len(v.results) == 0:
		return statusRow("", hintTab, hintQuit)
	}
	return statusRow(place(v.selected, len(v.results), searchResultLimit),
		hintSelect, hintScroll, hintResume, hintTab, hintQuit)
}
