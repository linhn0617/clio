package ingest

import (
	"encoding/json"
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
// queued message a person typed.
func humanQueuedCommand(attachment json.RawMessage) (queuedCommand, bool) {
	var q queuedCommand
	if err := json.Unmarshal(attachment, &q); err != nil {
		return queuedCommand{}, false // some other attachment's shape
	}
	ok := q.Type == "queued_command" && q.CommandMode == "prompt" && q.Origin.Kind == "human" &&
		!q.IsMeta && len(q.Prompt) > 0
	return q, ok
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
	if q, ok := humanQueuedCommand(ev.Attachment); ok {
		p.noteQueued(content, q)
	}
}
