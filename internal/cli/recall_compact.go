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
	// compactMinChars is the least room worth using: less cannot hold the header,
	// a full first request and the notices.
	compactMinChars   = 1200
	compactFirstRunes = 700 // the first request states the task, so it gets more
	compactLaterRunes = 300
	compactLaterMax   = 8
	// compactTimeout is well inside the hook's 10 s: past it the section is left out.
	compactTimeout = 3 * time.Second
	// compactMaxLine skips a transcript line too large to be worth decoding
	// (a typed message with pasted images still fits).
	compactMaxLine = 16 << 20
	// compactMaxText hides a message whose text is larger, in bytes: redacting it
	// could outlast the hook, and then nothing at all would be printed.
	compactMaxText = 1 << 20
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
	text   string // what to quote; empty when hidden
	stored string // the indexed content of its first block, to find its seq
	key    string // the indexed content of all its blocks, to spot repeats
	hidden bool   // it has control codes or is over compactMaxText: not to be quoted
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
	found := false
	start := 0
	for ; start < len(lines) && !found && ctx.Err() == nil; start++ {
		first, found = readOwnMessage(lines[start])
	}
	if !found {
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

	// A first request that cannot be quoted keeps its place, so that the next
	// message is not taken for it.
	hidden, firstQuote := 0, "  (not shown)\n"
	if first.hidden {
		hidden++
	} else {
		firstQuote = quote(first, compactFirstRunes)
	}
	head := fmt.Sprintf("clio — what the user typed in this conversation (%s), quoted verbatim; "+
		"read around any of them with the clio MCP read_session tool (uuid, around_sequence = seq)\n"+
		"First request:\n%s", oneLine(shortID(hook.SessionID), 8), firstQuote)
	const (
		laterHead = "Later messages, oldest first:\n"
		omitted   = "  (earlier ones not shown)\n"
		noneFit   = "  (later messages not shown: no room)\n"
	)
	hiddenNote := func(n int) string {
		return fmt.Sprintf("  (messages not shown because they contain terminal control codes or exceed 1 MB: %d)\n", n)
	}
	room := maxChars - len([]rune(head)) - len(laterHead) - max(len(omitted), len(noneFit)) - len(hiddenNote(len(lines)))

	var later []string
	seen := map[string]bool{first.key: true} // a queued message can be written twice
	more := false
	for i := len(lines) - 1; i >= start && !more; i-- {
		if ctx.Err() != nil {
			return "" // a list missing its newest entries would mislead
		}
		m, ok := readOwnMessage(lines[i])
		if !ok || seen[m.key] {
			continue
		}
		seen[m.key] = true
		if m.hidden {
			hidden++
			continue
		}
		q := quote(m, compactLaterRunes)
		if n := len([]rune(q)); len(later) < compactLaterMax && n <= room {
			later = append(later, q)
			room -= n
		} else {
			more = true
		}
	}
	out := head
	switch {
	case len(later) > 0:
		slices.Reverse(later)
		out += laterHead
		if more {
			out += omitted
		}
		out += strings.Join(later, "")
	case more:
		out += noneFit
	}
	if hidden > 0 {
		out += hiddenNote(hidden)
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
// stripped of private and harness blocks exactly as indexed text is. A message
// with control codes, before or after that, is hidden whole; see hasControls. So
// is one over compactMaxText, which skips the parser: its raw text says whose it is.
func readOwnMessage(l ownLine) (ownMessage, bool) {
	var m ownMessage
	var kept []string
	size := 0
	for _, typed := range l.texts {
		size += len(typed)
	}
	m.hidden = size > compactMaxText
	for _, typed := range l.texts {
		stored := typed
		if size <= compactMaxText {
			stored = parsedContent(l.ts, typed)
		}
		if !sessions.IsPrompt(stored) || slices.ContainsFunc(writtenForUser, func(p string) bool { return strings.HasPrefix(stored, p) }) {
			continue
		}
		if len(kept) == 0 {
			m.stored = stored
		}
		kept = append(kept, stored)
		m.hidden = m.hidden || hasControls(typed) || hasControls(stored)
	}
	m.key = strings.Join(kept, " ")
	if !m.hidden {
		m.text = m.key
	}
	m.at, _ = time.Parse(time.RFC3339, l.ts)
	return m, m.key != ""
}

// parsedContent is the content ingest would store for a user text block, or "".
func parsedContent(ts, text string) string {
	event, err := json.Marshal(map[string]any{"type": "user", "timestamp": ts,
		"message": map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}})
	if err != nil {
		return ""
	}
	msgs, _, err := ingest.NewParser(0).ParseLine(event)
	if err != nil || len(msgs) == 0 {
		return ""
	}
	return msgs[0].Content
}

// escapedControl matches a control character spelled out: \u001b, \u{1b}, \x1b,
// \033, \33, \233, \e[ and the like, or ^[[31m and ^[(B as cat -v shows them. Tab
// and newline do not count, nor do the one-letter escapes (\n, \t, \r, \b, \f),
// which are common in code and regular expressions. The list is not complete, on
// purpose: \a, \v, \e before a letter, \0 before a letter or digit other than the
// octal forms, and ^G also start ordinary paths, names and patterns (D:\apps,
// \examples, ^Go). \200 to \207 before another digit read as a year (\2024).
var escapedControl = regexp.MustCompile(`(?i)` +
	`\\(?:u(?:0000)?00|x)(?:0[0-8b-f]|1[0-9a-f]|7f|[89][0-9a-f])` +
	`|\\[ux]\{(?:0+|0*(?:[1-8b-f]|1[0-9a-f]|7f|[89][0-9a-f]))\}` +
	`|\\0(?:0[0-7]|1[03-7]|[23][0-7])|\\33(?:[^0-7]|$)|\\177` +
	`|\\2(?:0[0-7](?:[^0-9]|$)|[1-3][0-7])` +
	`|\\e(?:[^a-z]|$)` +
	// A colon cannot come first: ^[[:alpha:]] is a regular expression.
	`|\^\[\[(?:[0-9;<=>?][0-9:;<=>?]*)?[a-z]|(?-i:\^\[\(B)`)

// hasControls reports whether text contains a terminal control code, as the
// character itself or spelled out. Such text is never quoted. The redaction rules
// look at word boundaries and contiguous tokens, which a sequence breaks, and
// taking it out first joins up words that were apart: either way a secret can get
// through, so there is no safe way to clean the text. A CRLF is a line ending; any
// other carriage return counts.
func hasControls(text string) bool {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return termsafe.Strip(text) != text || escapedControl.MatchString(text)
}

// besideRedacted matches what is left when redaction took a control code for the
// value of a key, as in KEY=<colour>"value": the code is gone from the indexed
// text, and the real value stands right after the marker. A ? or ! there is taken
// for the end of a sentence.
// debt: an unquoted value after a space (KEY=<colour> value) looks like prose after
// a redacted value and is not caught; ingest would have to record the control code.
var besideRedacted = regexp.MustCompile(`\[REDACTED:[a-z-]+\][0-9A-Za-z@#$%^+~]|\[REDACTED:secret\][ \t]+["']`)

// indexedHasControls is hasControls for text known only as indexed, where it also
// has to go by what redaction left behind.
func indexedHasControls(text string) bool {
	return hasControls(text) || besideRedacted.MatchString(text)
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
