package ask

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

// askExcerpts seeds one session with contents (seq = index) and returns the
// bundle's excerpts by seq.
func askExcerpts(t *testing.T, opt Options, contents ...string) map[int]Excerpt {
	t.Helper()
	d := testDB(t)
	addSession(t, d, "s1", "/p", "t")
	for i, c := range contents {
		addMsg(t, d, "s1", i, "user", c)
	}
	ans, err := Ask(context.Background(), d, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(ans.Groups) != 1 {
		t.Fatalf("want 1 group, got %+v", ans.Groups)
	}
	out := map[int]Excerpt{}
	for _, e := range ans.Groups[0].Excerpts {
		out[e.Seq] = e
	}
	return out
}

// checkCut asserts e is a hit showing every want, with an ellipsis exactly on
// the cut sides, no more than n runes of content, and no broken runes.
func checkCut(t *testing.T, e Excerpt, n int, left, right bool, want ...string) {
	t.Helper()
	if !e.IsHit {
		t.Fatalf("not marked as hit: %+v", e)
	}
	for _, w := range want {
		if !strings.Contains(e.Text, w) {
			t.Fatalf("excerpt does not contain the hit term %q: %q", w, e.Text)
		}
	}
	if got := strings.HasPrefix(e.Text, "…"); got != left {
		t.Fatalf("leading ellipsis = %v, want %v: %q", got, left, e.Text)
	}
	if got := strings.HasSuffix(e.Text, "…"); got != right {
		t.Fatalf("trailing ellipsis = %v, want %v: %q", got, right, e.Text)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(e.Text, "…"), "…")
	if got := utf8.RuneCountInString(body); got != n {
		t.Fatalf("excerpt has %d runes, want %d: %q", got, n, e.Text)
	}
	if !utf8.ValidString(e.Text) || strings.ContainsRune(e.Text, utf8.RuneError) {
		t.Fatalf("broken rune in %q", e.Text)
	}
}

var (
	enPad  = strings.Repeat("lorem ", 300)   // 1800 runes
	cjkPad = strings.Repeat("天地玄黃宇宙洪荒", 200) // 1600 runes
)

func TestAskHitExcerptIsCentredOnTheMatch(t *testing.T) {
	for _, tc := range []struct {
		name, question, term, content string
		left, right                   bool
	}{
		{"en start", "kubernetes", "Kubernetes", "Kubernetes " + enPad, false, true},
		{"en middle", "kubernetes", "Kubernetes", enPad + "Kubernetes " + enPad, true, true},
		{"en end", "kubernetes", "Kubernetes", enPad + "Kubernetes", true, false},
		{"cjk start", "資料庫", "資料庫", "資料庫" + cjkPad, false, true},
		{"cjk middle", "資料庫", "資料庫", cjkPad + "資料庫" + cjkPad, true, true},
		{"cjk end", "資料庫", "資料庫", cjkPad + "資料庫", true, false},
		{"cjk bigram only", "部署", "部署", cjkPad + "部署" + cjkPad, true, true},
		{"mixed", "golang 部署", "golang部署", cjkPad + "golang部署" + enPad, true, true},
		{"non-ascii case", "überlauf", "ÜBERLAUF", enPad + "ÜBERLAUF " + enPad, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ex := askExcerpts(t, Options{Question: tc.question}, tc.content)
			checkCut(t, ex[0], defaultMaxExcerptLen, tc.left, tc.right, tc.term)
		})
	}
}

// The window goes where the most different terms are, not to the first match.
func TestAskHitExcerptCoversMostTerms(t *testing.T) {
	content := enPad + "kubernetes " + enPad + "kubernetes ingress timeout " + enPad
	ex := askExcerpts(t, Options{Question: "kubernetes ingress timeout"}, content)
	checkCut(t, ex[0], defaultMaxExcerptLen, true, true, "kubernetes ingress timeout")
}

// Repeats of one term do not outweigh two different ones.
func TestAskHitExcerptCountsDistinctTerms(t *testing.T) {
	content := enPad + strings.Repeat("kubernetes ", 10) + enPad + "kubernetes ingress " + enPad
	ex := askExcerpts(t, Options{Question: "kubernetes ingress"}, content)
	checkCut(t, ex[0], defaultMaxExcerptLen, true, true, "ingress")
}

// A term longer than the window can never fit; show where it starts.
func TestAskHitExcerptTermLongerThanWindow(t *testing.T) {
	term := "x" + strings.Repeat("abcdefgh", 6)
	ex := askExcerpts(t, Options{Question: term, MaxExcerptLen: 20}, enPad+term+enPad)
	checkCut(t, ex[0], 20, true, true, term[:20])
}

func TestAskShortAndContextExcerptsUnchanged(t *testing.T) {
	exact := strings.Repeat("界", defaultMaxExcerptLen-len("kubernetes")) + "kubernetes"
	before := "before " + enPad + "tail-marker"
	ex := askExcerpts(t, Options{Question: "kubernetes"}, before, exact)
	if ex[1].Text != exact {
		t.Fatalf("message within the cap changed: %q", ex[1].Text)
	}
	if want := string([]rune(before)[:defaultMaxExcerptLen]) + "…"; ex[0].IsHit || ex[0].Text != want {
		t.Fatalf("context excerpt should be the leading %d runes: %+v", defaultMaxExcerptLen, ex[0])
	}
}

// The budget-floor form re-cuts from the whole message, still around the match.
func TestAskFloorExcerptIsCentredOnTheMatch(t *testing.T) {
	for _, tc := range []struct {
		name, question, content string
		left, right             bool
	}{
		{"en middle", "kubernetes", enPad + "kubernetes " + enPad, true, true},
		{"en end", "kubernetes", enPad + "kubernetes", true, false},
		{"cjk middle", "部署", cjkPad + "部署" + cjkPad, true, true},
		{"cjk start", "部署", "部署" + cjkPad, false, true},
		// The match sits at the edge of the 600-rune window's own cut.
		{"near the end", "kubernetes", enPad + "kubernetes ok", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ex := askExcerpts(t, Options{Question: tc.question, MaxTokens: minMaxTokens},
				tc.content, strings.Repeat("天", 600))
			if _, ok := ex[1]; ok {
				t.Fatalf("setup: expected the floor form (hits only), got %+v", ex)
			}
			checkCut(t, ex[0], minExcerptRunes, tc.left, tc.right, tc.question)
		})
	}
}
