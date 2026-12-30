package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/linhn0617/clio/internal/sessions"
)

// space is what the terminal reader sends for the space bar: a type of its own, not KeyRunes.
func space() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")} }

func TestSpaceIsQueryText(t *testing.T) {
	for _, active := range []tab{tabSearch, tabAsk} {
		m := newTest(nil)
		m.active = active
		for _, k := range []tea.KeyMsg{runes("docker"), space(), runes("compose")} {
			m = step(t, m, k)
		}
		if got := m.search.query + m.ask.query; got != "docker compose" {
			t.Errorf("tab %d: query = %q, want %q", active, got, "docker compose")
		}
	}
}

// Text that spells the name of a key is still text: an input method commits a word at once.
func TestWordsThatNameKeysAreText(t *testing.T) {
	for _, word := range []string{"up", "down", "tab", "esc", "enter", "home", "end"} {
		m := newTest(nil)
		next, cmd := m.Update(runes(word))
		if m = next.(Model); m.search.query != word || m.active != tabSearch {
			t.Errorf("%q: query = %q on tab %d", word, m.search.query, m.active)
		}
		_ = cmd
	}
}

func TestQueryEditing(t *testing.T) {
	v := searchView{query: "docker compose  "}
	v, _ = v.Update(tea.KeyMsg{Type: tea.KeyCtrlW})
	if v.query != "docker " {
		t.Fatalf("Ctrl-W left %q", v.query)
	}
	v, _ = v.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if v.query != "" {
		t.Fatalf("Ctrl-U left %q", v.query)
	}
	v, _ = v.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a\nb"), Paste: true})
	if v.query != "a b" {
		t.Fatalf("a pasted line break should become a space, got %q", v.query)
	}
}

func longPreview(hit int) []sessions.Message {
	var ms []sessions.Message
	for i := range 9 {
		ms = append(ms, sessions.Message{Seq: i, Role: "user", Content: strings.Repeat(fmt.Sprintf("filler%d ", i), 200)})
	}
	ms[hit].Content = "the NEEDLE sits here"
	return ms
}

func loadedSearch(ms []sessions.Message, hit int) searchView {
	v := searchView{width: 100, height: 20, query: "needle", results: []searchHit{{sessionUUID: "s1", seq: hit}}}
	v, _ = v.Update(previewLoadedMsg{owner: tabSearch, gen: v.previewGen, msgs: ms})
	return v
}

func TestPreviewOpensAtTheHit(t *testing.T) {
	if out := loadedSearch(longPreview(3), 3).View(); !strings.Contains(out, "NEEDLE") {
		t.Fatalf("the hit is off screen:\n%s", out)
	}
	// The match can also be deep inside one long message.
	deep := []sessions.Message{{Seq: 0, Role: "assistant", Content: strings.Repeat("filler ", 2000) + "NEEDLE" + strings.Repeat(" filler", 2000)}}
	if out := loadedSearch(deep, 0).View(); !strings.Contains(out, "NEEDLE") {
		t.Fatalf("the match inside a long message is off screen:\n%s", out)
	}
}

// Every row of a long preview can be reached, and the ends hold.
func TestPreviewScrolls(t *testing.T) {
	v := loadedSearch(longPreview(0), 0)
	if strings.Contains(v.View(), "filler8") {
		t.Fatal("the last message should start off screen")
	}
	for range 200 {
		v, _ = v.Update(key(tea.KeyPgDown))
	}
	if !strings.Contains(v.View(), "filler8") {
		t.Fatalf("PgDn never reached the last message:\n%s", v.View())
	}
	for range 200 {
		v, _ = v.Update(key(tea.KeyPgUp))
	}
	if !strings.Contains(v.View(), "NEEDLE") {
		t.Fatalf("PgUp never came back to the first message:\n%s", v.View())
	}
	if v.selected != 0 || v.query != "needle" {
		t.Fatal("scrolling must not touch the selection or the query")
	}
}

// A result row shows the words that matched, however late they come in the snippet.
func TestResultRowShowsTheMatch(t *testing.T) {
	v := searchView{query: "needle", results: []searchHit{{
		sessionUUID: "s1", project: "/home/dev/shop", ts: 1700000000,
		snippet: "…" + strings.Repeat("filler ", 20) + "the needle is late",
	}}}
	out := v.renderList(40, 10)
	if !strings.Contains(out, "the [needle]") { // in brackets: the test terminal has no color
		t.Fatalf("row should show the match: %q", out)
	}
	if !strings.Contains(out, "shop") || !strings.Contains(out, "2023-11-1") {
		t.Fatalf("row should show the project and the date: %q", out)
	}
}

// No rendered line may be wider than the terminal, and no view taller.
func TestViewsFitTheTerminal(t *testing.T) {
	was := lipgloss.ColorProfile()
	defer lipgloss.SetColorProfile(was)
	viewsFit(t)
	lipgloss.SetColorProfile(1) // termenv.ANSI256: styled rows must fit too
	if noColor() {
		t.Fatal("the second pass should be styled")
	}
	viewsFit(t)
}

func viewsFit(t *testing.T) {
	t.Helper()
	texts := []string{"plain words here", "驗證資料庫遷移流程設計", "a\tb\tc", "👩‍👩‍👧 emoji · … │", strings.Repeat("x", 300), ""}
	for _, w := range []int{1, 2, 10, 26, 40, 80, 121} {
		for _, h := range []int{4, 5, 12, 30} {
			m := newTest(nil)
			m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
			var hits []searchHit
			var ms []sessions.Message
			var ss []sessions.Session
			for i, s := range texts {
				hits = append(hits, searchHit{sessionUUID: "s", seq: i, project: "/p/" + s, snippet: s})
				ms = append(ms, sessions.Message{Seq: i, Role: "user", Content: s + "\n" + s})
				ss = append(ss, sessions.Session{UUID: s, Title: s, ProjectPath: "/p/" + s, SubagentCount: i})
			}
			m.search.query, m.search.results = "words 遷移", hits
			m = step(t, m, previewLoadedMsg{owner: tabSearch, gen: m.search.previewGen, msgs: ms})
			m = step(t, m, browseLoadedMsg{sessions: ss})
			m = step(t, m, previewLoadedMsg{owner: tabBrowse, gen: m.browse.previewGen, msgs: ms})
			for m.active = 0; m.active < tabCount; m.active++ {
				lines := strings.Split(m.View(), "\n")
				if len(lines) != h {
					t.Errorf("%dx%d tab %d: %d lines", w, h, m.active, len(lines))
				}
				for _, l := range lines {
					if got := lipgloss.Width(l); got > w {
						t.Errorf("%dx%d tab %d: line is %d wide: %q", w, h, m.active, got, l)
					}
				}
			}
		}
	}
}

// Wrapping drops nothing but the spaces it breaks at.
func TestWrapKeepsText(t *testing.T) {
	squeeze := func(s string) string { return strings.ReplaceAll(s, " ", "") }
	for _, s := range []string{"", "a", "one two three four", "驗證 資料庫遷移流程設計 ok", strings.Repeat("x", 50), "  indented code here", "👩‍👩‍👧 family"} {
		for w := 1; w < 14; w++ {
			var got string
			for _, seg := range wrapLine(s, w) {
				part := s[seg[0]:seg[1]]
				if w > 1 && cellWidth(part) > w && !strings.Contains(part, "👩") {
					t.Errorf("width %d: %q is too wide", w, part)
				}
				got += part
			}
			if squeeze(got) != squeeze(s) {
				t.Errorf("width %d: %q became %q", w, s, got)
			}
		}
	}
}

// Typing on cancels the query it replaces: the index has one connection, so the new
// query would otherwise wait for the old one.
func TestTypingCancelsTheRunningQuery(t *testing.T) {
	v := searchView{db: testDB(t), ctx: context.Background(), query: "old", gen: 1}
	v, cmd := v.Update(searchDebounceMsg{gen: 1})
	v, _ = v.Update(runes("x"))
	msg := cmd().(searchResultsMsg)
	if !errors.Is(msg.err, context.Canceled) {
		t.Fatalf("the replaced query should be cancelled, got err %v", msg.err)
	}
	if v, _ = v.Update(msg); v.err != nil {
		t.Fatal("a cancelled query must not show as an error")
	}
}

func TestHomeAndEndMoveTheSelection(t *testing.T) {
	v := browseView{sessions: make([]sessions.Session, 9)}
	if v, _ = v.Update(key(tea.KeyEnd)); v.selected != 8 {
		t.Fatalf("End selected %d", v.selected)
	}
	if v, _ = v.Update(key(tea.KeyHome)); v.selected != 0 {
		t.Fatalf("Home selected %d", v.selected)
	}
}

// Two files in one deep folder must not look the same in a narrow list.
func TestActivityKeepsTheFileName(t *testing.T) {
	v := activityView{entries: []sessions.ActivityCount{{Value: "/home/dev/some/very/deep/project/folder/internal/tui/browse_view.go", Count: 12}}}
	if out := v.renderList(36, 5); !strings.Contains(out, "browse_view.go") || !strings.Contains(out, "12") {
		t.Fatalf("the file name should survive the cut: %q", out)
	}
}

// Terminals send the line breaks of a paste as carriage returns.
func TestCarriageReturnsSeparateWords(t *testing.T) {
	for _, brk := range []string{"\r", "\r\n", "\n"} {
		q, _ := editQuery("", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("docker" + brk + "compose"), Paste: true})
		if q != "docker compose" {
			t.Errorf("pasting with %q gave %q", brk, q)
		}
		p := newPane([]block{{text: "docker" + brk + "compose"}}, nil, 40, 5)
		if len(p.rows) != 2 {
			t.Errorf("a preview with %q has %d rows, want 2", brk, len(p.rows))
		}
	}
}

// clio show finds a shortened id only when it is unique within one source, and
// subagent ids all start the same.
func TestCutPreviewNamesTheFullID(t *testing.T) {
	const id = "agent-a1b2c3d4e5f60718"
	v := browseView{width: 120, height: 20, sessions: []sessions.Session{{UUID: id}}}
	v, _ = v.Update(previewLoadedMsg{owner: tabBrowse, gen: v.previewGen, msgs: make([]sessions.Message, previewMessageLimit)})
	for range 200 {
		v, _ = v.Update(key(tea.KeyPgDown))
	}
	if out := v.View(); !strings.Contains(out, "clio show "+id) {
		t.Fatalf("the end of a cut preview should name the full id:\n%s", out)
	}
}

func TestCutLeft(t *testing.T) {
	for _, c := range []struct {
		in   string
		w    int
		want string
	}{{"abcdef", 6, "abcdef"}, {"abcdef", 4, "…def"}, {"遷移流程", 5, "…流程"}, {"遷移流程", 4, "…程"}, {"abc", 1, "…"}, {"abc", 0, ""}} {
		if got := cutLeft(c.in, c.w); got != c.want {
			t.Errorf("cutLeft(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
	}
}

// The prompt is drawn on every frame, so a pasted log must not make it slow. The bound
// is far above the linear cost and far below the quadratic one it guards against.
func TestLongQueryDrawsQuickly(t *testing.T) {
	start := time.Now()
	promptRow(">", strings.Repeat("x", 100_000), 120)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("drawing a 100,000 character query took %v", d)
	}
}

func TestAskCancelsTheReplacedQuestion(t *testing.T) {
	for name, next := range map[string]tea.KeyMsg{"edit": runes("x"), "resubmit": key(tea.KeyEnter)} {
		v := askView{db: testDB(t), ctx: context.Background(), query: "why flaky"}
		v, cmd := v.Update(key(tea.KeyEnter))
		v, _ = v.Update(next)
		msg := cmd().(askAnswerMsg)
		if !errors.Is(msg.err, context.Canceled) {
			t.Errorf("%s: the replaced question should be cancelled, got err %v", name, msg.err)
		}
		if v, _ = v.Update(msg); v.err != nil {
			t.Errorf("%s: a cancelled question must not show as an error", name)
		}
	}
}

// Symbols drawn as emoji by a variation selector take two cells, as the renderer
// counts them; counting one lost the end of the row.
func TestEmojiRowsKeepTheirEnd(t *testing.T) {
	text := strings.Repeat("⚠️ ✔️ ", 9) + "END more"
	for w := 10; w < 60; w++ {
		var got string
		for _, seg := range wrapLine(text, w) {
			part := text[seg[0]:seg[1]]
			if cellWidth(part) > w {
				t.Fatalf("width %d: %q is %d wide", w, part, cellWidth(part))
			}
			got += part
		}
		if !strings.Contains(strings.ReplaceAll(got, " ", ""), "ENDmore") {
			t.Fatalf("width %d lost text: %q", w, got)
		}
		if s := cut(text, w); cellWidth(s) > w {
			t.Fatalf("cut to %d gave %d cells", w, cellWidth(s))
		}
		if s := cutLeft(text, w); cellWidth(s) > w || !strings.HasSuffix(s, "more") {
			t.Fatalf("cutLeft to %d gave %q", w, s)
		}
	}
}

func rowText(spans []span) (s string) {
	for _, sp := range spans {
		s += sp.text
	}
	return s
}

func searchRow(t *testing.T, content, query string) string {
	t.Helper()
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	addMsg(t, d, "s1", 0, "user", content)
	v := searchView{db: d, query: query, gen: 1}
	v, _ = v.Update(v.runSearch(1)())
	if len(v.results) != 1 {
		t.Fatalf("query %q: %d results, err %v", query, len(v.results), v.err)
	}
	return rowText(matchedSpans(v.results[0].snippet, matcher(query), 60))
}

// A row shows the message's own brackets and none of the index's.
func TestResultRowKeepsTheTextsBrackets(t *testing.T) {
	was := lipgloss.ColorProfile()
	defer lipgloss.SetColorProfile(was)
	lipgloss.SetColorProfile(1) // styled: the match is marked by color, not by text
	for _, c := range []struct{ content, query string }{
		{"use array[id] here", "id"},             // too short for the index
		{"use array[index] here", "index"},       // marked by the index
		{"the foobarbaz thing", "foobar barbaz"}, // two matches the index merges
		{"use array[index] here", "index OR nothing"},
	} {
		if got := searchRow(t, c.content, c.query); got != c.content {
			t.Errorf("query %q: row %q, want %q", c.query, got, c.content)
		}
	}
}

func TestMatchesAreMarkedWithoutColor(t *testing.T) {
	if !noColor() {
		t.Skip("the test terminal has color")
	}
	if got := searchRow(t, "run docker now", "docker"); got != "run [docker] now" {
		t.Errorf("row = %q", got)
	}
	p := newPane([]block{{text: "run docker now", hit: true}}, matcher("docker"), 40, 5)
	if out := p.view("", 5); !strings.Contains(out, "run [docker] now") {
		t.Errorf("preview = %q", out)
	}
}

// Overlapping words are one match, coloured to its end.
func TestOverlappingWords(t *testing.T) {
	if got := matcher("foobar barbaz").find("a foobarbaz b"); len(got) != 1 || got[0] != [2]int{2, 11} {
		t.Fatalf("find = %v, want one match at 2-11", got)
	}
}

// One endless line full of matches: the cost must grow with the line, not with its
// length times its matches. Under the race detector, as in CI, this takes about a second
// and the slow way over ten; without it both are quick, and this test shows nothing.
func TestLongLineWrapsQuickly(t *testing.T) {
	line := strings.Repeat("e ", 50_000)
	start := time.Now()
	newPane([]block{{text: line, hit: true}}, matcher("e"), 60, 20)
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("wrapping took %v", d)
	}
}
