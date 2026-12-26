package ask

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Around returns the excerpt cut for a display line of n runes: a hit longer
// than that is re-cut from the whole message around the matched terms. Any
// other excerpt is returned as is, its opening being what a line shows.
func (e Excerpt) Around(n int) string {
	// content is unset on an excerpt Ask did not build; +2 allows its ellipses.
	if !e.IsHit || e.content == "" || utf8.RuneCountInString(e.Text) <= n+2 {
		return e.Text
	}
	return excerptAround(e.content, n, e.terms)
}

// occurrence is one place a retrieval term appears, as rune offsets.
type occurrence struct {
	start, end, term int
	counted          bool
}

// excerptAround caps a hit message to n runes of content, keeping the stretch
// that shows the most distinct retrieval terms, with an ellipsis on each cut
// side. A head cut could drop the very words that made the message a hit.
//
// search's windowSnippet is not reused: its width is fixed, it centres on the
// first match only, and it folds ASCII case only, while the FTS tier also
// matches across non-ASCII case.
func excerptAround(s string, n int, terms []string) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	// Folded rune by rune, so offsets into it are offsets into runes.
	folded := make([]rune, len(runes))
	for i, r := range runes {
		folded[i] = unicode.ToLower(r)
	}
	occs := occurrences(string(folded), terms)
	if len(occs) == 0 {
		return truncate(s, n)
	}

	first, last := densestSpan(occs, len(terms), n)
	start := max(0, min(first-(n-(last-first))/2, len(runes)-n))
	if start == 0 {
		return truncate(s, n)
	}
	end := start + n
	out := "…" + string(runes[start:end])
	if end < len(runes) {
		out += "…"
	}
	return out
}

// occurrences finds every place each term appears in s, ordered by start.
func occurrences(s string, terms []string) []occurrence {
	var occs []occurrence
	for ti, t := range terms {
		if t == "" {
			continue
		}
		width := utf8.RuneCountInString(t)
		at, pos := 0, 0 // byte and rune offset of the unsearched rest
		for {
			i := strings.Index(s[at:], t)
			if i < 0 {
				break
			}
			pos += utf8.RuneCountInString(s[at : at+i])
			occs = append(occs, occurrence{start: pos, end: pos + width, term: ti})
			_, w := utf8.DecodeRuneInString(s[at+i:])
			at += i + w
			pos++
		}
	}
	slices.SortFunc(occs, func(a, b occurrence) int { return cmp.Compare(a.start, b.start) })
	return occs
}

// densestSpan returns the rune span of the occurrences in the earliest n-rune
// window holding the most distinct terms. When no term fits in n runes, the
// span starts at the first one and fills the window.
func densestSpan(occs []occurrence, terms, n int) (first, last int) {
	byEnd := make([]*occurrence, len(occs))
	for i := range occs {
		byEnd[i] = &occs[i]
	}
	slices.SortStableFunc(byEnd, func(a, b *occurrence) int { return cmp.Compare(a.end, b.end) })

	counts := make([]int, terms)
	distinct, best, in, out := 0, 0, 0, 0
	first, last = occs[0].start, occs[0].start+n
	for _, o := range occs {
		from := o.start
		for ; in < len(byEnd) && byEnd[in].end <= from+n; in++ {
			if e := byEnd[in]; e.start >= from {
				e.counted = true
				if counts[e.term]++; counts[e.term] == 1 {
					distinct++
				}
			}
		}
		for ; out < len(occs) && occs[out].start < from; out++ {
			if e := occs[out]; e.counted {
				if counts[e.term]--; counts[e.term] == 0 {
					distinct--
				}
			}
		}
		if distinct <= best {
			continue
		}
		best, first = distinct, from
		for i := in - 1; i >= 0; i-- {
			if byEnd[i].start >= from {
				last = byEnd[i].end
				break
			}
		}
	}
	return first, last
}
