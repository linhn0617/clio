package tui

import (
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/linhn0617/clio/internal/termsafe"
)

// The palette is the terminal's own: one accent, one colour for matched words, and
// dimmed text for what is secondary. Only the selected row has a background.
var (
	plainStyle  = lipgloss.NewStyle()
	accentStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true)
	matchStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Bold(true)
	errorStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	dimStyle    = lipgloss.NewStyle().Faint(true)
	cursorStyle = lipgloss.NewStyle().Reverse(true)
	selectedBg  = lipgloss.AdaptiveColor{Light: "254", Dark: "236"}
)

// noColor reports a terminal without styling, where text alone has to tell things apart.
func noColor() bool { return accentStyle.Render("x") == "x" }

// selectionMarker starts the selected list row and every row of the matched message,
// so both stand out even on terminals without color.
const selectionMarker = "▌ "

// cellWidth is the width of text on screen. Every width in this package comes from the
// ansi package, as in lipgloss and the renderer: go-runewidth counts box-drawing
// characters as two cells under a CJK locale, and symbols such as ⚠️ as one.
func cellWidth(s string) int { return lipgloss.Width(s) }

// cluster is the length in bytes and the width of the first character s shows, which
// can be several runes long.
func cluster(s string) (size, width int) {
	if s[0] < utf8.RuneSelf && (len(s) == 1 || s[1] < utf8.RuneSelf) {
		return 1, 1
	}
	c, width := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
	return len(c), width
}

// cut shortens unstyled text to w cells, with an ellipsis where text was dropped.
func cut(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(s, w, "…")
}

// cutLeft is cut at the other end, for text whose end tells more: a path, or a query
// being typed.
func cutLeft(s string, w int) string {
	if w <= 0 {
		return ""
	}
	width := cellWidth(s)
	if width <= w {
		return s
	}
	for s != "" && width > w-1 {
		size, cw := cluster(s)
		s, width = s[size:], width-cw
	}
	return "…" + s
}

// span is a piece of a row with its style.
type span struct {
	text  string
	style lipgloss.Style
}

func plain(s string) span { return span{s, plainStyle} }
func dim(s string) span   { return span{s, dimStyle} }

// listRow renders spans as one list row of exactly w cells.
func listRow(w int, selected bool, spans ...span) string {
	marker := span{strings.Repeat(" ", cellWidth(selectionMarker)), plainStyle}
	if selected {
		marker = span{selectionMarker, accentStyle}
	}
	var b strings.Builder
	left := w
	put := func(sp span) {
		text := cut(sp.text, left)
		if text == "" {
			return
		}
		left -= cellWidth(text)
		if selected {
			sp.style = sp.style.Background(selectedBg)
		}
		b.WriteString(sp.style.Render(text))
	}
	put(marker)
	for _, sp := range spans {
		put(sp)
	}
	put(plain(strings.Repeat(" ", max(left, 0))))
	return b.String()
}

// oneLine collapses text onto a single line for list rows.
func oneLine(s string) string {
	return strings.NewReplacer("\n", " ", "\t", " ").Replace(cleanText(s))
}

// cleanText makes text safe to print, with every line break as a newline. The breaks
// come first: Strip drops a carriage return, which would join the words around it.
func cleanText(s string) string {
	return termsafe.Strip(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s))
}

// shortID abbreviates a session UUID.
func shortID(uuid string) string {
	uuid = termsafe.Strip(uuid)
	if r := []rune(uuid); len(r) > 8 {
		return string(r[:8])
	}
	return uuid
}

// projectName is the project's folder name.
func projectName(path string) string {
	if path == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && path == home {
		return "~"
	}
	return oneLine(filepath.Base(path))
}

// shortDate is a list row's date: the time for today, else the day, with the year
// when it is another one.
func shortDate(ts int64, now time.Time) string {
	if ts <= 0 {
		return ""
	}
	t := time.Unix(ts, 0).In(now.Location())
	switch {
	case t.Year() != now.Year():
		return t.Format("2006-01-02")
	case t.YearDay() == now.YearDay():
		return t.Format("15:04")
	}
	return t.Format("01-02")
}

func fullDate(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).Format("2006-01-02 15:04")
}

// facts joins the parts that are there, for a dimmed line of details.
func facts(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "  ")
}
