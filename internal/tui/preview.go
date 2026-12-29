package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/sessions"
)

// detailDebounce delays a selection-driven detail load (Search/Browse preview,
// Activity drill) so holding ↑/↓ coalesces into one query for the final row
// instead of one per intermediate row. Short enough not to feel laggy.
const detailDebounce = 80 * time.Millisecond

// detailTickMsg fires after the debounce. It is keyed by owner (the requesting
// view) and that view's detail generation, so a tick a newer selection has
// superseded — or one meant for another view — does nothing.
type detailTickMsg struct {
	owner tab
	gen   int
}

// scheduleDetail starts the debounce timer for a view's detail load.
func scheduleDetail(owner tab, gen int) tea.Cmd {
	return tea.Tick(detailDebounce, func(time.Time) tea.Msg {
		return detailTickMsg{owner: owner, gen: gen}
	})
}

// previewMessageLimit bounds how many messages the (whole-session) Browse preview
// loads — enough to fill any pane without formatting a whole long session per frame.
const previewMessageLimit = 120

// previewHitBefore/After bound the dialogue window the Search preview loads around
// a hit: a little leading context so the hit sits near the top of the pane, and a
// generous trailing window the pane truncates as needed.
const (
	previewHitBefore = 3
	previewHitAfter  = 60
)

// previewLoadedMsg carries the messages loaded for a preview pane. routeAll fans
// every message out to all views, and Search and Browse share this type, so it is
// keyed by owner (the requesting view) and gen (that view's preview generation):
// a view applies a load only if it owns it and no newer load has superseded it.
type previewLoadedMsg struct {
	owner tab
	gen   int
	msgs  []sessions.Message
	err   error
}

// loadSessionPreview reads a session's dialogue messages from the start, for the
// Browse preview (which previews a whole session, not a specific hit). It returns
// a nil command when there is nothing to load; the query runs under ctx so
// quitting cancels it in flight.
func loadSessionPreview(ctx context.Context, database *db.DB, sessionUUID string, owner tab, gen int) tea.Cmd {
	if database == nil || sessionUUID == "" {
		return nil
	}
	return func() tea.Msg {
		msgs, _, err := sessions.GetMessages(orBackground(ctx), database, sessionUUID, 0, previewMessageLimit, false, false)
		return previewLoadedMsg{owner: owner, gen: gen, msgs: msgs, err: err}
	}
}

// loadHitPreview reads a dialogue window centred on a search hit (by in-session
// seq), so the Search preview shows the selected hit in context even when it is
// deep in a long session or one of several hits in the same session.
func loadHitPreview(ctx context.Context, database *db.DB, sessionUUID string, hitSeq int, owner tab, gen int) tea.Cmd {
	if database == nil || sessionUUID == "" {
		return nil
	}
	return func() tea.Msg {
		msgs, err := sessions.GetWindow(orBackground(ctx), database, sessionUUID, hitSeq, previewHitBefore, previewHitAfter, false, false)
		return previewLoadedMsg{owner: owner, gen: gen, msgs: msgs, err: err}
	}
}

// orBackground defaults a nil context to context.Background, so views built as
// bare struct literals (in tests) keep working without an explicit context.
func orBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// messageBlocks turns messages into pane blocks, marking the one whose in-session seq
// is markSeq (the selected hit); markSeq < 0 marks none.
func messageBlocks(msgs []sessions.Message, markSeq int) []block {
	out := make([]block, len(msgs))
	for i, m := range msgs {
		out[i] = block{head: speaker(m.Role), text: m.Content, hit: m.Seq == markSeq}
	}
	return out
}

func speaker(role string) string {
	switch role {
	case "user":
		return "You"
	case "assistant":
		return "Assistant"
	}
	return oneLine(role)
}

// moreBlock ends a preview that was cut at its limit with where to read the rest. The id
// is the full one: clio show looks a shortened id up in one source only.
func moreBlock(sessionUUID string) block {
	return block{text: "The preview ends here. For all of it:\nclio show " + sessionUUID}
}
