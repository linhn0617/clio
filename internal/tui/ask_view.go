package tui

import (
	"context"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/linhn0617/clio/internal/ask"
	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/registry"
	"github.com/linhn0617/clio/internal/sessions"
)

// askView is the question tab: a question input, the ask.Ask evidence bundle
// grouped by session, and the selected group's windowed excerpts in the preview.
// The answer is only shown while the live query still matches the question that
// produced it, so an edited or superseded question never displays stale evidence.
type askView struct {
	db            *db.DB
	ctx           context.Context
	source        string // source filter: "" / "claude-code" | "codex" | "antigravity" | "all"
	width, height int
	query         string
	gen           int    // bumps on each submit/edit; stale answers are dropped
	loading       bool   // an ask is in flight for the current question
	answered      string // the question that `groups` answer
	groups        []ask.EvidenceGroup
	selected      int
	err           error
	pane          pane               // what the detail pane shows, wrapped for the current width
	cancel        context.CancelFunc // stops the question that is running
	openGen       int                // bumps when a conversation is opened or left; stale loads are dropped
	opening       bool               // the selected conversation is loading
	conversation  []sessions.Message // the opened conversation, in place of the excerpts
	openErr       error
}

// askAnswerMsg carries an evidence bundle, tagged with the submit generation so a
// superseded answer is dropped and with the question it answers.
type askAnswerMsg struct {
	gen      int
	question string
	groups   []ask.EvidenceGroup
	err      error
}

// showsAnswer reports whether the loaded answer still matches the visible query.
func (v askView) showsAnswer() bool {
	return v.answered != "" && v.answered == v.query
}

// answer is the selected group while its answer is on screen, or nil.
func (v askView) answer() *ask.EvidenceGroup {
	if !v.showsAnswer() || v.selected < 0 || v.selected >= len(v.groups) {
		return nil
	}
	return &v.groups[v.selected]
}

// selectedSession is the session of the selected group, or "".
func (v askView) selectedSession() string {
	if g := v.answer(); g != nil {
		return g.SessionUUID
	}
	return ""
}

// hitSeq is where the opened conversation starts: the group's first matching message.
func hitSeq(g ask.EvidenceGroup) int {
	for _, e := range g.Excerpts {
		if e.IsHit {
			return e.Seq
		}
	}
	if len(g.Excerpts) > 0 {
		return g.Excerpts[0].Seq
	}
	return 0
}

// openConversation loads the selected conversation around its first match.
func (v askView) openConversation() (askView, tea.Cmd) {
	g := v.answer()
	if g == nil || v.opening || len(v.conversation) > 0 {
		return v, nil
	}
	cmd := loadHitPreview(v.ctx, v.db, g.SessionUUID, hitSeq(*g), tabAsk, v.openGen+1)
	v.openGen++
	v.opening, v.openErr = cmd != nil, nil
	return v, cmd
}

// closeConversation goes back to the excerpts.
func (v askView) closeConversation() askView {
	v.openGen++
	v.opening, v.conversation, v.openErr = false, nil, nil
	v.pane = pane{}
	v.pane = v.excerpts()
	return v
}

// back leaves the opened conversation; ok is false when none is open.
func (v askView) back() (_ askView, ok bool) {
	if !v.opening && len(v.conversation) == 0 {
		return v, false
	}
	return v.closeConversation(), true
}

// supersede drops the question in flight: its answer is ignored, and its query stops,
// because the index has one connection.
func (v askView) supersede() askView {
	v = v.closeConversation()
	v.gen++
	v.loading = false
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	return v
}

func (v askView) Update(msg tea.Msg) (askView, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
		v.pane = pane{} // wrapped for another width
		v.pane = v.excerpts()
	case previewLoadedMsg:
		if msg.owner == tabAsk && msg.gen == v.openGen { // ours, and not left since
			v.opening, v.conversation, v.openErr = false, msg.msgs, msg.err
			v.pane = pane{}
			v.pane = v.excerpts()
		}
	case askAnswerMsg:
		if msg.gen == v.gen { // ignore an answer the user has superseded
			v.groups, v.err, v.selected = msg.groups, msg.err, 0
			v.answered, v.loading, v.pane = msg.question, false, pane{}
			v.pane = v.excerpts()
			if v.cancel != nil {
				v.cancel()
				v.cancel = nil
			}
		}
	case tea.KeyMsg:
		// The question input is focused: printable keys are question text, Enter submits.
		if q, ok := editQuery(v.query, msg); ok {
			v.query = q
			return v.supersede(), nil
		}
		if msg.Type == tea.KeyEnter && v.answer() != nil {
			return v.openConversation()
		}
		if msg.Type == tea.KeyEnter && strings.TrimSpace(v.query) != "" {
			v = v.supersede()
			v.loading, v.groups, v.selected, v.pane = true, nil, 0, pane{}
			run := v
			run.ctx, v.cancel = context.WithCancel(orBackground(v.ctx))
			return v, run.runAsk(v.gen)
		}
		_, h := v.excerptsSize()
		if n := scrollKey(msg, h); n != 0 {
			v.pane = v.excerpts().scrolled(n, h)
			return v, nil
		}
		if to, moved := moveSelection(msg, v.selected, len(v.groups)); moved {
			v.selected = to
			v = v.closeConversation()
		}
	}
	return v, nil
}

// runAsk builds the evidence bundle for the current question, tagged with
// generation g and the question it answers so a stale answer can be dropped.
func (v askView) runAsk(g int) tea.Cmd {
	q, database, source, ctx := v.query, v.db, v.source, orBackground(v.ctx)
	return func() tea.Msg {
		if database == nil || strings.TrimSpace(q) == "" {
			return askAnswerMsg{gen: g, question: q}
		}
		ans, err := ask.Ask(ctx, database, ask.Options{Question: q, Source: source})
		return askAnswerMsg{gen: g, question: q, groups: ans.Groups, err: err}
	}
}

// excerptsSize is the size of the pane's scrolling part, below the prompt row.
func (v askView) excerptsSize() (w, h int) { return detailSize(v.width, max(v.height-1, 1)) }

// excerpts is the selected group's wrapped excerpts, or its conversation once opened,
// built when they are not there yet.
func (v askView) excerpts() pane {
	if v.pane.width > 0 || v.selected < 0 || v.selected >= len(v.groups) {
		return v.pane
	}
	w, h := v.excerptsSize()
	if len(v.conversation) > 0 {
		g := v.groups[v.selected]
		at, after := hitSeq(g), 0
		for _, m := range v.conversation {
			if m.Seq > at {
				after++
			}
		}
		blocks := messageBlocks(v.conversation, at)
		if after >= previewHitAfter {
			blocks = append(blocks, moreBlock(g.SessionUUID))
		}
		return newPane(blocks, matchTerms(ask.Terms(v.answered)), w, h)
	}
	var blocks []block
	for _, e := range v.groups[v.selected].Excerpts {
		blocks = append(blocks, block{head: speaker(e.Role), text: e.Text, hit: e.IsHit})
	}
	return newPane(blocks, nil, w, h)
}

// View renders the question prompt above the master-detail layout: the evidence
// groups on the left, the selected group's excerpts on the right.
func (v askView) View() string {
	return promptRow("?", v.query, v.width) + "\n" +
		masterDetail(v.width, max(v.height-1, 1), v.renderList, v.renderExcerpts(), v.statusLine())
}

func (v askView) renderList(w, h int) string {
	switch {
	case v.loading:
		return dimStyle.Render("Asking…")
	case !v.showsAnswer():
		return dimStyle.Render("Ask a question…")
	case len(v.groups) == 0:
		return dimStyle.Render("No evidence found.")
	}
	var lines []string
	now := time.Now()
	start, end := visibleWindow(v.selected, len(v.groups), max(h/itemHeight, 1))
	for i := start; i < end; i++ {
		g := v.groups[i]
		title := oneLine(g.Title)
		if title == "" {
			title = shortID(g.SessionUUID)
		}
		var lead string
		if lbl := registry.Label(g.Source); lbl != "" {
			lead = lbl + " "
		}
		lines = append(lines,
			listRow(w, i == v.selected, dim(lead), plain(title)),
			listRow(w, i == v.selected, dim(facts(shortDate(g.EndedAt, now), projectName(g.Project)))))
	}
	return strings.Join(lines, "\n")
}

func (v askView) renderExcerpts() string {
	if !v.showsAnswer() || v.selected < 0 || v.selected >= len(v.groups) {
		return ""
	}
	g := v.groups[v.selected]
	_, h := v.excerptsSize()
	return v.excerpts().view(facts(projectName(g.Project), fullDate(g.EndedAt), shortID(g.SessionUUID)), h)
}

func (v askView) statusLine() string {
	enter := hint{"Enter", "ask"}
	switch {
	case v.err != nil:
		return errorRow(v.err.Error())
	case v.openErr != nil:
		return errorRow("open: " + v.openErr.Error())
	case v.answer() != nil:
		if len(v.conversation) > 0 {
			return statusRow(place(v.selected, len(v.groups), 0), hintSelect, hintScroll, hintResume, hintBack)
		}
		return statusRow(place(v.selected, len(v.groups), 0), hintSelect, hintScroll, hint{"Enter", "open"}, hintResume, hintQuit)
	case v.loading:
		return statusRow("", hintTab, hintQuit)
	}
	return statusRow("", enter, hintTab, hintQuit)
}
