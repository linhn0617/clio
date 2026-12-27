package cli

// After a compaction the model holds a summary of its own conversation and has
// lost the user's exact words. This file quotes them back from the transcript
// the hook names: the index may not have caught up with it, and messages typed
// while Claude was working are not indexed at all.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/ingest"
	"github.com/linhn0617/clio/internal/sessions"
	"github.com/linhn0617/clio/internal/termsafe"
)

const (
	// compactMaxChars caps the whole section, in runes: it arrives when context
	// has just run short, so it is a few times the closing excerpt (600), not a
	// replay. The digest keeps its own room; see recallOutput.
	compactMaxChars = 3000
	// compactMinChars is the least room worth using: less cannot hold the header
	// and a full first request.
	compactMinChars   = 1000
	compactFirstRunes = 700 // the first request states the task, so it gets more
	compactLaterRunes = 300
	compactLaterMax   = 8
	// compactTimeout is well inside the hook's 10 s: past it the section is left out.
	compactTimeout = 3 * time.Second
	// compactMaxLine skips a transcript line too large to be worth decoding
	// (a typed message with pasted images still fits).
	compactMaxLine = 16 << 20
	truncatedMark  = " … [truncated]"
)

// recallOutput is everything the hook prints: the project digest, preceded
// after a compaction by the user's own words from this conversation. The digest
// is never shrunk for them; they take what room is left under recallMaxChars.
func recallOutput(hook recallHook, project, since string, limit, tailRunes int, noCommands bool) string {
	digest := recallDigest(hook, project, since, limit, tailRunes, noCommands)
	if hook.Source != "compact" {
		return digest
	}
	section := compactSection(hook, min(compactMaxChars, recallMaxChars-len([]rune(digest))-1))
	switch {
	case section == "":
		return digest
	case digest == "":
		return section
	}
	return section + "\n" + digest
}

// ownLine is a transcript line that may be something the user typed.
type ownLine struct {
	ts    string
	texts []string
}

// ownMessage is one the user did type, as clio would index it.
type ownMessage struct {
	at     time.Time
	text   string
	stored string // the indexed content of its first block, to find its seq
}

// compactSection renders the quotes within maxChars runes, or "" on any problem.
func compactSection(hook recallHook, maxChars int) string {
	if maxChars < compactMinChars || hook.SessionID == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), compactTimeout)
	defer cancel()
	lines, err := readOwnLines(ctx, hook.TranscriptPath)
	if err != nil {
		return ""
	}

	// Redacting is the costly step, so only the lines that may be shown get it:
	// forward to the first request, then backward for the later ones.
	var first ownMessage
	start := 0
	for ; start < len(lines) && first.text == "" && ctx.Err() == nil; start++ {
		first, _ = readOwnMessage(lines[start])
	}
	if first.text == "" {
		return ""
	}

	var database *db.DB // nil without an index: the quotes then carry no seq
	if path, err := config.DBPath(); err == nil {
		if _, err := os.Stat(path); err == nil {
			if database, err = db.OpenReadOnly(path); err == nil {
				defer database.Close()
			}
		}
	}
	quote := func(m ownMessage, max int) string {
		text := strings.Join(strings.Fields(m.text), " ")
		if rs := []rune(text); len(rs) > max {
			text = string(rs[:max]) + truncatedMark
		}
		at := ""
		if !m.at.IsZero() {
			at = formatTS(m.at.Unix())
		}
		if seq, ok := indexedSeq(ctx, database, hook.SessionID, m); ok {
			at += fmt.Sprintf(" seq %d", seq)
		}
		return "  - " + strings.TrimSpace(at) + ": " + text + "\n"
	}

	head := fmt.Sprintf("clio — what the user typed in this conversation (%s), quoted verbatim; "+
		"read around any of them with the clio MCP read_session tool (uuid, around_sequence = seq)\n"+
		"First request:\n%s", oneLine(shortID(hook.SessionID), 8), quote(first, compactFirstRunes))
	const laterHead, omitted = "Later messages, oldest first:\n", "  (earlier ones not shown)\n"
	room := maxChars - len([]rune(head)) - len([]rune(laterHead)) - len([]rune(omitted))

	var later []string
	seen := map[string]bool{first.text: true} // a queued message can be written twice
	more := false
	for i := len(lines) - 1; i >= start && !more; i-- {
		if ctx.Err() != nil {
			return "" // a list missing its newest entries would mislead
		}
		m, ok := readOwnMessage(lines[i])
		if !ok || seen[m.text] {
			continue
		}
		seen[m.text] = true
		q := quote(m, compactLaterRunes)
		if n := len([]rune(q)); len(later) < compactLaterMax && n <= room {
			later = append(later, q)
			room -= n
		} else {
			more = true
		}
	}
	out := head
	if len(later) > 0 {
		slices.Reverse(later)
		out += laterHead
		if more {
			out += omitted
		}
		out += strings.Join(later, "")
	}
	if len([]rune(out)) > maxChars {
		return ""
	}
	return out
}

// readOwnLines collects, in file order, the transcript lines that may be user
// input. Tool results are most of a long transcript and are skipped undecoded.
func readOwnLines(ctx context.Context, path string) ([]ownLine, error) {
	// Only a regular file: opening a pipe or a device could block the hook.
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return nil, errors.New("no transcript")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256<<10)
	var out []ownLine
	var line []byte
	over := false
	for {
		chunk, err := r.ReadSlice('\n')
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if over = over || len(line)+len(chunk) > compactMaxLine; !over {
			line = append(line, chunk...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if !over {
			if l, ok := parseOwnLine(line); ok {
				out = append(out, l)
			}
		}
		if err != nil {
			return out, nil
		}
		line, over = line[:0], false
	}
}

// parseOwnLine keeps a user turn, or a prompt queued while Claude was working,
// unless the transcript says something other than the user wrote it.
func parseOwnLine(line []byte) (ownLine, bool) {
	queued := bytes.Contains(line, []byte(`"queued_command"`))
	if !queued && (!bytes.Contains(line, []byte(`"type":"user"`)) || bytes.Contains(line, []byte(`"type":"tool_result"`))) {
		return ownLine{}, false
	}
	type origin struct {
		Kind string `json:"kind"`
	}
	var ev struct {
		Type             string  `json:"type"`
		Timestamp        string  `json:"timestamp"`
		IsMeta           bool    `json:"isMeta"`
		IsSidechain      bool    `json:"isSidechain"`
		IsCompactSummary bool    `json:"isCompactSummary"`
		TranscriptOnly   bool    `json:"isVisibleInTranscriptOnly"`
		PromptSource     string  `json:"promptSource"`
		Origin           *origin `json:"origin"`
		Message          *struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Attachment *struct {
			Type   string          `json:"type"`
			IsMeta bool            `json:"isMeta"`
			Origin *origin         `json:"origin"`
			Prompt json.RawMessage `json:"prompt"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &ev) != nil || ev.IsMeta || ev.IsSidechain || ev.IsCompactSummary || ev.TranscriptOnly {
		return ownLine{}, false
	}
	var content json.RawMessage
	switch a := ev.Attachment; {
	case ev.Type == "attachment" && a != nil && a.Type == "queued_command":
		// Agents and background tasks queue too; only a marked human counts.
		if a.IsMeta || a.Origin == nil || a.Origin.Kind != "human" {
			return ownLine{}, false
		}
		content = a.Prompt
	case ev.Type == "user" && ev.Message != nil:
		// Older transcripts carry neither field; their text is judged later.
		if ev.PromptSource == "system" || (ev.Origin != nil && ev.Origin.Kind != "human") {
			return ownLine{}, false
		}
		content = ev.Message.Content
	default:
		return ownLine{}, false
	}
	l := ownLine{ts: ev.Timestamp}
	var s string
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &s) == nil {
		l.texts = []string{s}
	} else if json.Unmarshal(content, &blocks) == nil {
		for _, b := range blocks {
			if b.Type == "text" {
				l.texts = append(l.texts, b.Text)
			}
		}
	}
	return l, len(l.texts) > 0
}

// writtenForUser open user turns that Claude Code wrote, beyond those
// sessions.IsPrompt already knows.
var writtenForUser = []string{"Caveat:", "This session is being continued", "Another Claude session sent a message"}

// readOwnMessage reports whether anything the user said remains of a line. The
// texts go through the ingest parser as they were typed, so they are redacted and
// stripped of private and harness blocks exactly as indexed text is; that form
// finds the message in the index, and printable makes what is shown from it.
func readOwnMessage(l ownLine) (ownMessage, bool) {
	var m ownMessage
	var shown []string
	for _, stored := range parsedContent("user", l.ts, l.texts) {
		text := printable("user", stored)
		if !sessions.IsPrompt(text) || slices.ContainsFunc(writtenForUser, func(p string) bool { return strings.HasPrefix(text, p) }) {
			continue
		}
		if len(shown) == 0 {
			m.stored = stored
		}
		shown = append(shown, text)
	}
	m.text = strings.Join(shown, " ")
	m.at, _ = time.Parse(time.RFC3339, l.ts)
	return m, m.text != ""
}

// parsedContent is the content ingest would store for these text blocks.
func parsedContent(role, ts string, texts []string) []string {
	blocks := make([]map[string]string, len(texts))
	for i, t := range texts {
		blocks[i] = map[string]string{"type": "text", "text": t}
	}
	event, err := json.Marshal(map[string]any{"type": role, "timestamp": ts, "message": map[string]any{"content": blocks}})
	if err != nil {
		return nil
	}
	msgs, _, err := ingest.NewParser(0).ParseLine(event)
	if err != nil {
		return nil
	}
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.Content
	}
	return out
}

// printable returns redacted text, as ingest stores it, without its terminal
// sequences. Removing them can reveal a secret they hid from the redaction, so
// the result is parsed again, which can in turn decode an escaped control out of
// embedded JSON; hence the loop. Text that does not settle is not shown at all.
// Text without sequences is returned as it is.
func printable(role, text string) string {
	for range 4 {
		clean := stripControls(text)
		if clean == text {
			return text
		}
		text = strings.Join(parsedContent(role, "", []string{clean}), " ")
	}
	return ""
}

var (
	endsRedacted = regexp.MustCompile(`\[REDACTED:[a-z-]+\]$`)
	tokenChars   = regexp.MustCompile(`^[A-Za-z0-9_\-+/=.]+`)
)

// stripControls removes terminal sequences from redacted text, redacting tokens
// across each gap while it is still known where the gaps were: afterwards a token
// glued to the word before it no longer starts at a word boundary, and the rest of
// one whose head was already redacted no longer looks like a token.
//
// It works on pieces that each start at a control character, last one first, so
// every token is tried from the gap it follows with all its later parts joined.
// A control string (such as a window title) thus ends at the next control
// character, never swallowing the text beyond it.
func stripControls(text string) string {
	if termsafe.Strip(text) == text {
		return text
	}
	var done []string // finished text, last first
	word := ""        // the text after the gap, up to its first white space
	for end := len(text); end > 0; {
		start := max(0, strings.LastIndexFunc(text[:end], func(r rune) bool {
			return unicode.IsControl(r) && r != '\n' && r != '\t'
		}))
		piece := ingest.Redact(termsafe.Strip(text[start:end]))
		end = start
		if piece == "" {
			continue
		}
		if endsRedacted.MatchString(piece) {
			word = tokenChars.ReplaceAllString(word, "")
		}
		// Only the words that touch can form a token, so only they are redacted again.
		last := strings.LastIndexAny(piece, " \t\n") + 1
		word = ingest.Redact(piece[last:] + word)
		if last > 0 {
			first := strings.IndexAny(piece, " \t\n")
			done = append(done, word, piece[first:last])
			word = piece[:first]
		}
	}
	done = append(done, word)
	slices.Reverse(done)
	return strings.Join(done, "")
}

// indexedSeq finds the message in the index; false when it is not there yet.
func indexedSeq(ctx context.Context, database *db.DB, session string, m ownMessage) (int, bool) {
	if database == nil {
		return 0, false
	}
	var ts int64
	if !m.at.IsZero() {
		ts = m.at.Unix()
	}
	seq, err := sessions.UserSeq(ctx, database, session, ts, m.stored)
	return seq, err == nil
}
