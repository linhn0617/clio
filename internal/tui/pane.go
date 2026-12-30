package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/linhn0617/clio/internal/search"
)

// block is one message, or one entry, of a detail pane.
type block struct {
	head string
	text string
	hit  bool // the message the selection points at
}

// paneRow is one wrapped row; marks are the byte ranges of matched words in text.
type paneRow struct {
	text  string
	marks [][2]int
	head  bool
	hit   bool
}

// pane is the scrollable detail pane. Wrapping a long conversation is too slow to do
// on every frame, so the rows are built once per load and per width.
type pane struct {
	rows  []paneRow
	width int // the width rows were wrapped for; zero means not built
	top   int
}

func newPane(blocks []block, match words, w, h int) pane {
	p := pane{width: max(w, 1)}
	inner := max(p.width-cellWidth(selectionMarker), 1)
	hitTop, matchRow := -1, -1
	for i, b := range blocks {
		if i > 0 {
			p.rows = append(p.rows, paneRow{})
		}
		if b.hit && hitTop < 0 {
			hitTop = len(p.rows)
		}
		if b.head != "" {
			p.rows = append(p.rows, paneRow{text: b.head, head: true, hit: b.hit})
		}
		if b.text == "" {
			continue
		}
		text := strings.ReplaceAll(cleanText(b.text), "\t", "    ")
		for line := range strings.SplitSeq(strings.TrimRight(text, "\n"), "\n") {
			line, found := match.mark(line)
			for _, seg := range wrapLine(line, inner) {
				row := paneRow{text: line[seg[0]:seg[1]], hit: b.hit}
				for len(found) > 0 && found[0][1] <= seg[0] {
					found = found[1:] // both lists are in order: done with this one
				}
				for _, f := range found {
					if f[0] >= seg[1] {
						break
					}
					if from, to := max(f[0], seg[0]), min(f[1], seg[1]); from < to {
						row.marks = append(row.marks, [2]int{from - seg[0], to - seg[0]})
					}
				}
				if b.hit && matchRow < 0 && len(row.marks) > 0 {
					matchRow = len(p.rows)
				}
				p.rows = append(p.rows, row)
			}
		}
	}
	// Open at the hit, with a little of what came before it. In a long message the
	// matched words can be further down than the pane reaches; then open at them.
	if hitTop >= 0 {
		p.top = hitTop - 2
		if matchRow >= p.top+h {
			p.top = matchRow - h/3
		}
	}
	return p.scrolled(0, h)
}

// scrolled moves the pane by n rows and holds it at the ends.
func (p pane) scrolled(n, h int) pane {
	p.top = max(min(p.top+n, len(p.rows)-h), 0)
	return p
}

// view renders the h rows on screen under a title line that ends in the position.
func (p pane) view(title string, h int) string {
	pos := ""
	if len(p.rows) > h {
		pos = fmt.Sprintf("%d%%", 100*min(p.top+h, len(p.rows))/len(p.rows))
	}
	title = cut(title, p.width-len(pos)-1)
	gap := max(p.width-cellWidth(title)-len(pos), 0)
	out := []string{dimStyle.Render(title + strings.Repeat(" ", gap) + pos)}
	for i := p.top; i < min(p.top+h, len(p.rows)); i++ {
		r := p.rows[i]
		line := strings.Repeat(" ", cellWidth(selectionMarker))
		if r.hit {
			line = accentStyle.Render(selectionMarker)
		}
		if r.head {
			out = append(out, line+accentStyle.Render(r.text))
			continue
		}
		at := 0
		for _, m := range r.marks {
			line += r.text[at:m[0]] + matchStyle.Render(r.text[m[0]:m[1]])
			at = m[1]
		}
		out = append(out, line+r.text[at:])
	}
	return strings.Join(out, "\n")
}

// scrollKey is how far a key scrolls the detail pane, or 0.
func scrollKey(msg tea.KeyMsg, h int) int {
	switch msg.Type {
	case tea.KeyPgDown:
		return max(h-2, 1)
	case tea.KeyPgUp:
		return -max(h-2, 1)
	case tea.KeyShiftDown:
		return 1
	case tea.KeyShiftUp:
		return -1
	}
	return 0
}

// wrapLine splits a line into byte ranges of at most w cells. It breaks at spaces and
// next to wide characters (CJK text has no spaces), and inside a word only when the
// word alone is wider than w. The spaces at a break are left out.
func wrapLine(s string, w int) [][2]int {
	if s == "" {
		return [][2]int{{0, 0}}
	}
	w = max(w, 1)
	var out [][2]int
	start := 0
	for start < len(s) {
		width, brk, end := 0, -1, len(s)
		text := false // something other than leading spaces came before
		for at := start; at < len(s); {
			size, cw := cluster(s[at:])
			if at > start && cw > 1 {
				brk = at
			}
			if width+cw > w && at > start {
				end = at
				if s[at] != ' ' && brk > start {
					end = brk
				}
				break
			}
			width += cw
			if s[at] != ' ' {
				text = true
			}
			at += size
			if s[at-size] == ' ' && text || cw > 1 {
				brk = at
			}
		}
		out = append(out, [2]int{start, end})
		start = end
		for start < len(s) && s[start] == ' ' {
			start++
		}
	}
	return out
}

// words finds a query's words in text.
type words []*regexp.Regexp

func matcher(query string) words { return matchTerms(search.Terms(query)) }

func matchTerms(terms []string) words {
	var out words
	for _, t := range terms {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		if re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(t)); err == nil { // not valid UTF-8 otherwise
			out = append(out, re)
		}
	}
	return out
}

// find returns the byte ranges of the words in s, in order, overlapping ones merged.
func (ws words) find(s string) [][2]int {
	var all [][2]int
	for _, re := range ws {
		for _, f := range re.FindAllStringIndex(s, -1) {
			all = append(all, [2]int{f[0], f[1]})
		}
	}
	slices.SortFunc(all, func(a, b [2]int) int { return a[0] - b[0] })
	var out [][2]int
	for _, f := range all {
		if n := len(out); n > 0 && f[0] < out[n-1][1] {
			out[n-1][1] = max(out[n-1][1], f[1])
		} else {
			out = append(out, f)
		}
	}
	return out
}

// mark finds the words in s. Without color it also puts them in brackets, and the
// ranges returned include those.
func (ws words) mark(s string) (string, [][2]int) {
	found := ws.find(s)
	if len(found) == 0 || !noColor() {
		return s, found
	}
	var b strings.Builder
	at := 0
	for i, f := range found {
		b.WriteString(s[at:f[0]])
		found[i][0] = b.Len()
		b.WriteString("[" + s[f[0]:f[1]] + "]")
		found[i][1] = b.Len()
		at = f[1]
	}
	b.WriteString(s[at:])
	return b.String(), found
}

// matchedSpans cuts a snippet to w cells around its first match and splits it at the
// matched words.
func matchedSpans(snippet string, match words, w int) []span {
	s, found := match.mark(oneLine(snippet))
	if len(found) > 0 && cellWidth(s[:found[0][1]]) > w-1 {
		from := found[0][0]
		before := "…" + strings.TrimPrefix(cutLeft(s[:from], max(w/4, 1)), "…")
		s = before + s[from:]
		for i := range found {
			found[i][0] += len(before) - from
			found[i][1] += len(before) - from
		}
	}
	whole := len(s)
	s = cut(s, w)
	keep := len(s)
	if keep < whole {
		keep = len(strings.TrimSuffix(s, "…"))
	}
	var out []span
	at := 0
	for _, f := range found {
		if f[0] >= keep {
			break
		}
		to := min(f[1], keep)
		out = append(out, plain(s[at:f[0]]), span{s[f[0]:to], matchStyle})
		at = to
	}
	return append(out, plain(s[at:]))
}

// editQuery applies a key to a query being typed; ok is false for a key that is not
// an edit. Keys are told apart by type: an input method can commit a word such as
// "up" as text.
func editQuery(q string, msg tea.KeyMsg) (edited string, ok bool) {
	switch msg.Type {
	case tea.KeyRunes, tea.KeySpace:
		if msg.Alt {
			return q, false
		}
		return q + oneLine(string(msg.Runes)), true
	case tea.KeyBackspace:
		if r := []rune(q); len(r) > 0 {
			return string(r[:len(r)-1]), true
		}
	case tea.KeyCtrlU:
		return "", q != ""
	case tea.KeyCtrlW:
		t := strings.TrimRight(q, " ")
		return t[:strings.LastIndex(t, " ")+1], q != ""
	}
	return q, false
}

// promptRow renders the query being typed, its end in view, with a cursor.
func promptRow(sign, query string, width int) string { return inputRow(sign, query, width, true) }

// inputRow is promptRow with the cursor only while the text is being typed.
func inputRow(sign, query string, width int, typing bool) string {
	if width <= 0 {
		width = 80
	}
	line := accentStyle.Render(cut(sign, width))
	left := width - cellWidth(sign) - 2
	if left < 1 {
		return line
	}
	line += " " + cutLeft(oneLine(query), left)
	if typing {
		line += cursorStyle.Render(" ")
	}
	return line
}
