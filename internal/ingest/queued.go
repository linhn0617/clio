package ingest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"
)

// queuedCommand is the payload of an "attachment" event. A message typed while
// Claude Code is busy is delivered mid-turn and recorded this way, with no user
// event of its own. The same attachment type also carries task notifications,
// messages from other agents and coordinator notes, so only the one a person
// typed is read: origin.kind "human", commandMode "prompt", not isMeta.
// Anything else, including one with no origin, is skipped.
//
// The message keeps its place in the file (where Claude received it) as its seq,
// and its own timestamp (when it was typed) as its ts, so ts can be earlier
// than that of the row before it.
type queuedCommand struct {
	Type        string `json:"type"`
	CommandMode string `json:"commandMode"`
	Origin      struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	IsMeta     bool            `json:"isMeta"`
	Prompt     json.RawMessage `json:"prompt"` // a string or content blocks
	SourceUUID string          `json:"source_uuid"`
	Timestamp  string          `json:"timestamp"`
}

// humanQueuedCommand decodes an attachment payload, reporting whether it is a
// queued message a person typed. It returns an error for a queued command that
// may be one but has a field of an unexpected type: such a message is not
// indexed, and the caller reports it instead of dropping it silently.
func humanQueuedCommand(attachment json.RawMessage) (queuedCommand, bool, error) {
	var q queuedCommand
	if err := json.Unmarshal(attachment, &q); err != nil {
		// Unmarshal still fills the fields that fit, enough to stay quiet about
		// other attachments and other origins.
		if q.Type == "queued_command" && (q.Origin.Kind == "" || q.Origin.Kind == "human") {
			return queuedCommand{}, false, fmt.Errorf("queued_command attachment: %w", err)
		}
		return queuedCommand{}, false, nil
	}
	ok := q.Type == "queued_command" && q.CommandMode == "prompt" && q.Origin.Kind == "human" &&
		!q.IsMeta && len(q.Prompt) > 0
	return q, ok, nil
}

// queuedPrompt is an indexed queued message that a later user event might repeat.
type queuedPrompt struct {
	content    string // as stored
	sourceUUID string
	typedAtMs  int64
}

// sentAtSlackMs is how far a user event's sentAtMs may sit from a queued
// message's timestamp and still be that message: two clock readings of one send
// differ by a few milliseconds, two separate messages by far more.
const sentAtSlackMs = 100

// takeQueued reports whether a user event repeats a queued message. It does only
// if the stored text is identical AND the event carries that message's identity:
// its uuid is the queued source_uuid, or its sentAtMs is the queued message's
// timestamp. Text alone never merges two rows, because "continue" typed twice is
// two messages. Each queued message absorbs at most one user event. In doubt (no
// matching id or send time, a queued row whose raw_json was pruned before a
// later pass, a user event written before the attachment) both rows are kept.
func (p *Parser) takeQueued(content, uuid string, sentAtMs int64) bool {
	for i, q := range p.queued {
		sameID := uuid != "" && uuid == q.sourceUUID
		sameSend := sentAtMs != 0 && q.typedAtMs != 0 &&
			max(sentAtMs-q.typedAtMs, q.typedAtMs-sentAtMs) <= sentAtSlackMs
		if q.content == content && (sameID || sameSend) {
			p.queued = slices.Delete(p.queued, i, i+1)
			return true
		}
	}
	return false
}

func (p *Parser) noteQueued(content string, q queuedCommand) {
	var ms int64
	if t, err := time.Parse(time.RFC3339, q.Timestamp); err == nil {
		ms = t.UnixMilli()
	}
	p.queued = append(p.queued, queuedPrompt{content: content, sourceUUID: q.SourceUUID, typedAtMs: ms})
}

// SeedQueued preloads a queued message indexed by an earlier pass, from its
// stored content and raw_json, so its user event arriving later is recognised.
// Rows that are not queued messages are ignored.
func (p *Parser) SeedQueued(content, rawJSON string) {
	var ev struct {
		Type       string          `json:"type"`
		Attachment json.RawMessage `json:"attachment"`
	}
	if json.Unmarshal([]byte(rawJSON), &ev) != nil || ev.Type != "attachment" {
		return
	}
	if q, ok, _ := humanQueuedCommand(ev.Attachment); ok {
		p.noteQueued(content, q)
	}
}

// settleQueued drops the seeded queued messages whose user event an earlier pass
// already absorbed. That event was not stored, so only the file records it:
// prefix is the part of the file earlier passes read, replayed in file order.
func (p *Parser) settleQueued(prefix io.Reader) error {
	if len(p.queued) == 0 {
		return nil
	}
	replay := NewParser(0)
	r := bufio.NewReaderSize(prefix, readBufBytes)
	for {
		data, _, terminated, overCap, err := readCappedLine(r, maxLineBytes)
		if err != nil && err != io.EOF {
			return err
		}
		if !terminated {
			break
		}
		if line := bytes.TrimSuffix(data, []byte("\n")); !overCap && replay.mayTouchQueued(line) {
			// A line that does not parse was skipped and reported when first read.
			_, _, _ = replay.ParseLine(line)
		}
	}
	// Keep what is both seeded and still unrepeated: a pruned row stays unknown.
	left := replay.queued
	p.queued = slices.DeleteFunc(p.queued, func(q queuedPrompt) bool {
		i := slices.Index(left, q)
		if i < 0 {
			return true
		}
		left = slices.Delete(left, i, i+1)
		return false
	})
	return nil
}

// mayTouchQueued is a cheap test, ahead of a full parse, for a line that can add
// a queued message or repeat one: the latter needs a send time or a queued id.
func (p *Parser) mayTouchQueued(line []byte) bool {
	if bytes.Contains(line, []byte(`"queued_command"`)) {
		return true
	}
	return len(p.queued) > 0 && (bytes.Contains(line, []byte(`"sentAtMs"`)) ||
		slices.ContainsFunc(p.queued, func(q queuedPrompt) bool {
			return q.sourceUUID != "" && bytes.Contains(line, []byte(q.sourceUUID))
		}))
}
