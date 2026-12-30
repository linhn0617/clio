package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// itemHeight is how many rows a list entry takes: what it says, then where and when.
const itemHeight = 2

// visibleWindow returns the [start,end) range of list entries to render in a pane that
// holds h of them so the selected one stays on screen. It centers the selection where
// it can and clamps to the ends; an empty list or non-positive height yields (0,0).
// Stateless — derived only from the selection, item count, and height.
func visibleWindow(selected, count, h int) (int, int) {
	if h <= 0 || count <= 0 {
		return 0, 0
	}
	if count <= h {
		return 0, count
	}
	start := selected - h/2
	start = max(start, 0)
	start = min(start, count-h)
	return start, start + h
}

// geometry splits a view into its panes: the list width, the detail width, and the
// height both share above the status line.
func geometry(width, height int) (w, leftW, rightW, bodyH int) {
	w = width
	if w <= 0 {
		w = 80
	}
	h := height
	if h <= 0 {
		h = 24
	}
	bodyH = max(h-1, 1) // reserve the status line
	leftW = max(w*2/5, 24)
	leftW = min(leftW, w-5) // leave the divider and room for a width-2 glyph
	leftW = max(leftW, 1)
	return w, leftW, max(w-leftW-2, 1), bodyH
}

// detailSize is the size of a detail pane's scrolling part, below its title.
func detailSize(width, height int) (w, h int) {
	_, _, rightW, bodyH := geometry(width, height)
	return rightW, max(bodyH-1, 1)
}

// masterDetail composes the shared two-pane dashboard layout used by every tab: a
// left list, a right detail/preview pane, and a status line beneath. renderList is
// given the exact width and height of the left pane; preview and status are
// already-rendered strings. Every row is cut to the terminal width.
func masterDetail(width, height int, renderList func(w, h int) string, preview, status string) string {
	w, leftW, _, bodyH := geometry(width, height)
	left := strings.Split(renderList(leftW, bodyH), "\n")
	right := strings.Split(preview, "\n")
	at := func(rows []string, i int) string {
		if i < len(rows) {
			return rows[i]
		}
		return ""
	}
	divider := dimStyle.Render("│") + " "
	out := make([]string, 0, bodyH+1)
	for i := range bodyH {
		l := clampRow(at(left, i), leftW)
		l += strings.Repeat(" ", max(leftW-cellWidth(l), 0))
		out = append(out, clampRow(l+divider+at(right, i), w))
	}
	return strings.Join(append(out, clampRow(status, w)), "\n")
}

// clampRow cuts one rendered row, styled or not, to width cells; width ≤ 0 means
// unsized and falls back to the default 80.
func clampRow(row string, width int) string {
	if width <= 0 {
		width = 80
	}
	if cellWidth(row) <= width {
		return row
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(row)
}

// hint is one key in the status line and what it does.
type hint struct{ key, does string }

var (
	hintSelect = hint{"↑↓", "select"}
	hintScroll = hint{"PgUp/PgDn", "scroll"}
	hintResume = hint{"^R", "resume"}
	hintTab    = hint{"Tab", "next view"}
	hintQuit   = hint{"Esc", "quit"}
	hintBack   = hint{"Esc", "back"}
)

// statusRow is the selection's place in the list, then the keys that work here.
func statusRow(place string, hints ...hint) string {
	parts := make([]string, 0, len(hints)+1)
	if place != "" {
		parts = append(parts, place)
	}
	for _, h := range hints {
		parts = append(parts, h.key+" "+dimStyle.Render(h.does))
	}
	return strings.Join(parts, "  ")
}

// place is "3/50", with a plus when the list was cut at its limit.
func place(selected, count, limit int) string {
	if count == 0 {
		return ""
	}
	more := ""
	if limit > 0 && count >= limit {
		more = "+"
	}
	return fmt.Sprintf("%d/%d%s", selected+1, count, more)
}

func errorRow(what string) string { return errorStyle.Render("error: " + oneLine(what)) }

// moveSelection applies the arrow, Home and End keys to a selection.
func moveSelection(msg tea.KeyMsg, selected, count int) (int, bool) {
	to := selected
	switch msg.Type {
	case tea.KeyUp:
		to--
	case tea.KeyDown:
		to++
	case tea.KeyHome:
		to = 0
	case tea.KeyEnd:
		to = count - 1
	}
	to = max(min(to, count-1), 0)
	return to, to != selected
}

// vimKey reads j and k as arrows, for the views without a text input.
func vimKey(msg tea.KeyMsg) tea.KeyMsg {
	switch msg.String() {
	case "j":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "k":
		return tea.KeyMsg{Type: tea.KeyUp}
	}
	return msg
}
