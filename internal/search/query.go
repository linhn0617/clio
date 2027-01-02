// Package search builds and ranks queries over the message index.
package search

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Options controls a search.
type Options struct {
	Query             string
	Since             int64 // unix seconds; 0 = no lower bound
	ProjectPrefix     string
	Role              string // "" = any
	Limit             int
	IncludeToolOutput bool
	Touched           string // restrict to sessions whose tool calls touched this path prefix
	Tool              string // restrict to sessions that used this tool (exact name)
	Ran               string // restrict to sessions that ran a command containing this substring
	MaxPerSession     int    // cap candidates per session in Retrieve (0 = no cap)
	Source            string // "" / "claude-code" (default) | "codex" | "antigravity" | "all"
	PlainSnippets     bool   // leave out the brackets around matches, which read like the text's own
}

// hitMarks is what a snippet puts around a match.
func (o Options) hitMarks() (open, end string) {
	if o.PlainSnippets {
		return "", ""
	}
	return "[", "]"
}

// Result is one matched message.
type Result struct {
	MessageID     int64
	Seq           int
	SessionUUID   string
	ProjectPath   string
	Role          string
	TS            int64
	Snippet       string
	Score         float64
	ParentSession string // the hit session's parent, when it is a subagent transcript
	AgentType     string // the hit session's subagent type, when it is a subagent
	Source        string // the hit session's originating tool: "claude-code" | "codex" | "antigravity"
}

// orOperator, standing alone, unquoted and upper case, asks for any-term
// matching. Lower-case "or" is too common in prose to carry that meaning.
const orOperator = "OR"

// token is one word or phrase of a query as typed.
type token struct {
	text   string
	quoted bool // any part of it was in double quotes
}

// tokenize splits a query on spaces, honoring double-quoted phrases.
func tokenize(q string) []token {
	var out []token
	var cur strings.Builder
	inQuote, quoted := false, false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, token{cur.String(), quoted})
			cur.Reset()
		}
		quoted = false
	}
	for _, r := range q {
		switch {
		case r == '"':
			inQuote = !inQuote
			quoted = true
		case r == ' ' && !inQuote:
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// parseQuery splits a query into terms and reports whether an OR operator was
// present (the operator is not a term).
func parseQuery(q string) (terms []string, anyTerm bool) {
	for _, t := range tokenize(q) {
		if t.text == orOperator && !t.quoted {
			anyTerm = true
		} else {
			terms = append(terms, t.text)
		}
	}
	return terms, anyTerm
}

// ProsePunct is the punctuation trimmed from the ends of a word. It leaves out
// characters that carry meaning in a search, like the # of an issue number.
const ProsePunct = ".,?!;:\"'()[]{}…？。，！；：、「」『』（）"

// chinesePieces splits the Chinese in a query for a last retry. Chinese is written
// without spaces, so a sentence is one term that only a verbatim copy matches. Each
// unquoted term holding Chinese is cut where it meets another script, a line break
// or punctuation, and a Chinese run longer than three characters becomes its
// overlapping trigrams, which is what the index stores. Terms without Chinese are
// left out: by then they are known to match nothing.
//
// Pairs are not used: they match far more messages, and ranked the wanted
// conversation lower when tried on real questions.
func chinesePieces(q string) []string {
	var whole, grams []string
	for _, t := range tokenize(q) {
		if t.quoted || !strings.ContainsFunc(t.text, IsCJK) {
			continue
		}
		for _, part := range strings.FieldsFunc(t.text, isBreak) {
			runs := scriptRuns(part)
			if len(runs) == 0 {
				// Only lone characters, as in 第3章: keep it together.
				if part = strings.Trim(part, ProsePunct); utf8.RuneCountInString(part) > 1 {
					whole = append(whole, part)
				}
			}
			for _, run := range runs {
				r := []rune(run)
				if len(r) <= 3 || !IsCJK(r[0]) {
					whole = append(whole, run)
					continue
				}
				for k := range len(r) - 2 {
					grams = append(grams, string(r[k:k+3]))
				}
			}
		}
	}
	// A long paste has more trigrams than an any-term search takes. Use ones from
	// the whole text rather than from its beginning only.
	whole, grams = distinctTerms(whole), distinctTerms(grams)
	long, _ := capTerms(whole)
	if room := MaxLongTerms - len(long); len(grams) > room {
		for i := range room {
			grams[i] = grams[i*len(grams)/room]
		}
		grams = grams[:room]
	}
	return distinctTerms(append(whole, grams...))
}

// isBreak reports whether r separates words inside Chinese text. ASCII punctuation
// does not: it can be part of a word (max_conns, #139).
func isBreak(r rune) bool {
	return unicode.IsSpace(r) || r > unicode.MaxASCII && (unicode.IsPunct(r) || unicode.IsSymbol(r))
}

// scriptRuns cuts text into its Chinese and non-Chinese runs, leaving out
// punctuation, markup around a word, and lone characters, which match almost anything.
// debt: a lone character inside a sentence is lost even when it matters (第3章講什麼
// searches only 講什麼); revisit if such questions turn out to be common.
func scriptRuns(s string) []string {
	var out []string
	runes := []rune(s)
	for i := 0; i < len(runes); {
		cjk, j := IsCJK(runes[i]), i+1
		for j < len(runes) && IsCJK(runes[j]) == cjk {
			j++
		}
		run := strings.Trim(string(runes[i:j]), ProsePunct+"`*<>=|~")
		i = j
		if utf8.RuneCountInString(run) > 1 && strings.ContainsFunc(run, func(r rune) bool {
			return unicode.IsLetter(r) || unicode.IsNumber(r)
		}) {
			out = append(out, run)
		}
	}
	return out
}

// IsCJK reports whether r is a CJK ideograph (Unified + Extension A), the scripts
// clio's index is exercised with. Kana and Hangul are out of scope.
func IsCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF)
}

// terms returns a query's terms, without the OR operator.
func terms(q string) []string {
	ts, _ := parseQuery(q)
	return ts
}

// distinctTerms drops case-insensitive repeats, so typing a word twice neither
// counts as two matched terms nor makes a one-word query look like two.
func distinctTerms(ts []string) []string {
	seen := make(map[string]bool, len(ts))
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		if k := strings.ToLower(t); !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out
}

// partitionTerms splits terms into long (>=3 runes) and short (<3 runes) groups.
func partitionTerms(ts []string) (long, short []string) {
	for _, t := range ts {
		if utf8.RuneCountInString(t) >= 3 {
			long = append(long, t)
		} else {
			short = append(short, t)
		}
	}
	return
}

// quotedTerms wraps each term as an operator-safe FTS5 phrase (embedded " doubled),
// neutralizing FTS operators. Shared by the AND (buildMatchQuery) and OR
// (buildAnyMatchQuery) builders so the escaping can't drift between them.
func quotedTerms(terms []string) []string {
	parts := make([]string, 0, len(terms))
	for _, t := range terms {
		parts = append(parts, `"`+strings.ReplaceAll(t, `"`, `""`)+`"`)
	}
	return parts
}

// buildMatchQuery turns terms into an operator-safe FTS5 MATCH expression: each
// term is a quoted phrase, joined by spaces (AND).
func buildMatchQuery(terms []string) string {
	return strings.Join(quotedTerms(terms), " ")
}

// likeSnippetWindow is the total rune length of a LIKE-fallback snippet.
const likeSnippetWindow = 160

// likeSnippetBefore is how many runes of context windowSnippet keeps before
// the first matched term, when there is enough content on both sides.
const likeSnippetBefore = 60

// windowSnippet returns a roughly likeSnippetWindow-rune slice of content,
// centered on the first occurrence of any term, with an ellipsis marking
// either edge when the window doesn't start/end at the content's edge. If no
// term position is found (shouldn't happen given the caller's AND'd LIKE
// predicate, but kept safe to call standalone), it falls back to a leading
// window, matching the previous substr(1,160) behavior. Operates on runes
// throughout so multi-byte UTF-8 (e.g. CJK) is never split mid-character.
func windowSnippet(content string, terms []string) string {
	runes := []rune(content)
	if len(runes) <= likeSnippetWindow {
		return content
	}

	start := 0
	if pos := firstTermRunePos(content, terms); pos >= 0 {
		start = pos - likeSnippetBefore
		if start < 0 {
			start = 0
		}
	}
	end := start + likeSnippetWindow
	if end > len(runes) {
		end = len(runes)
		start = end - likeSnippetWindow
		if start < 0 {
			start = 0
		}
	}

	snippet := string(runes[start:end])
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(runes) {
		snippet = snippet + "…"
	}
	return snippet
}

// firstTermRunePos returns the rune index of the earliest occurrence of any
// term in content (the minimum over all terms that occur at all), or -1 if
// none occurs. Case-folding is ASCII-only via asciiLower, matching SQLite's
// own default LIKE case-insensitivity (which likeQuery relies on and is
// itself ASCII-only) rather than full Unicode case-folding.
func firstTermRunePos(content string, terms []string) int {
	lc := asciiLower(content)
	best := -1
	for _, t := range terms {
		if t == "" {
			continue
		}
		idx := strings.Index(lc, asciiLower(t))
		if idx < 0 {
			continue
		}
		if best < 0 || idx < best {
			best = idx
		}
	}
	if best < 0 {
		return -1
	}
	return utf8.RuneCountInString(content[:best])
}

// asciiLower lowercases only ASCII letters (A-Z), leaving every other byte
// untouched. Safe on arbitrary UTF-8: continuation and lead bytes of
// multi-byte sequences are always >= 0x80 so this never rewrites or
// misaligns them, and because ASCII bytes map 1:1 to ASCII bytes, byte
// offsets into the result line up exactly with byte offsets into the input
// (needed by firstTermRunePos's content[:best] slice).
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// Terms returns the words and quoted phrases a query looks for, for a caller that
// marks them in the text it shows.
func Terms(q string) []string { return terms(q) }
