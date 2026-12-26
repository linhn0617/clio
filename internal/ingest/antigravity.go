package ingest

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linhn0617/clio/internal/model"
	"github.com/linhn0617/clio/internal/registry"
)

// antigravitySource ingests Google Antigravity CLI (agy) transcripts:
// <brain>/<conversation_id>/.system_generated/logs/transcript_full.jsonl. It is a
// whole-file-replay source, because that agy only ever appends has been seen but not
// established.
type antigravitySource struct {
	root string
	// summaries is the current pass's view of the summaries database (startPass).
	summaries *agySummaries
	afterCopy func() // test hook, handed to summaries
}

var (
	_ Source            = antigravitySource{}
	_ watchLimiter      = antigravitySource{}
	_ passSource        = antigravitySource{}
	_ projectBackfiller = antigravitySource{}
)

func (antigravitySource) Name() string { return model.SourceAntigravity }

// Owns matches exactly a conversation's main transcript below the brain root.
func (s antigravitySource) Owns(path string) bool {
	return registry.IsAntigravityTranscript(s.root, path)
}

// SessionIDFromPath returns the conversation directory name.
func (s antigravitySource) SessionIDFromPath(path string) string {
	rel, err := filepath.Rel(s.root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	id, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	return id
}

func (s antigravitySource) Roots() ([]string, error) {
	if s.root == "" {
		return nil, nil
	}
	return []string{s.root}, nil
}

func (antigravitySource) WholeFileReplay() bool { return true }

// WatchDir implements watchLimiter: agy's per-step directories are not watched.
func (antigravitySource) WatchDir(root, dir string) bool {
	return registry.AntigravityWatchDir(root, dir)
}

// startPass implements passSource: one copy of the summaries database serves the pass.
func (s antigravitySource) startPass(ing *Ingester) (Source, func()) {
	s.summaries = newAgySummaries(s.root, ing.log)
	s.summaries.afterCopy = s.afterCopy
	return s, s.summaries.close
}

// sweepLeftovers implements passSweeper.
func (s antigravitySource) sweepLeftovers() { s.summaries.sweep() }

// backfillProjects implements projectBackfiller. agy may write a conversation's
// summary row after its last step, and an unchanged transcript is not read again.
func (s antigravitySource) backfillProjects(ing *Ingester) error {
	rows, err := ing.db.Query(`SELECT uuid FROM sessions
		WHERE source = ? AND COALESCE(project_path, '') = ''`, model.SourceAntigravity)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	// A session may never get a path. Asking again is pointless until the database
	// changes or another session needs one.
	now, err := statAgySummaries(s.summaries.src)
	if err != nil {
		return nil // nothing to ask; nothing remembered, so the next pass tries again
	}
	if ing.agyBackfill.covers(s.summaries.src, now, ids) {
		return nil
	}
	answered := true
	var lacking []string
	for _, id := range ids {
		row, err := s.summaries.find(id)
		if errors.Is(err, errAgyUnavailable) {
			answered = false
		}
		if row.projectPath == "" {
			lacking = append(lacking, id)
			continue
		}
		if _, err := ing.db.Exec(`UPDATE sessions SET project_path = ?
			WHERE uuid = ? AND source = ? AND COALESCE(project_path, '') = ''`,
			row.projectPath, id, model.SourceAntigravity); err != nil {
			return err
		}
	}
	if answered {
		ing.agyBackfill.remember(s.summaries.src, s.summaries.copied, lacking)
	}
	return nil
}

// agyBackfillMemory is what the last answered backfill looked at.
type agyBackfillMemory struct {
	mu    sync.Mutex
	src   string
	state agyFiles
	ids   map[string]bool
}

func (m *agyBackfillMemory) covers(src string, state agyFiles, ids []string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.src != src || m.state != state {
		return false
	}
	for _, id := range ids {
		if !m.ids[id] {
			return false
		}
	}
	return true
}

func (m *agyBackfillMemory) remember(src string, state agyFiles, ids []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.src, m.state, m.ids = src, state, make(map[string]bool, len(ids))
	for _, id := range ids {
		m.ids[id] = true
	}
}

// describeSession fills the session's project path and title from the summaries
// database. sess.Title arrives derived from the private-stripped first message.
//
// noDBTitle is set when a user step carried a <private> element, or part of the
// transcript was not read (a skipped line, an unfinished last one, a lost
// beginning) and may have carried one: a generated title may paraphrase it. A
// stored title is not used then either, as it may be an earlier database one.
// Otherwise a database that is there but cannot be read leaves the stored title;
// with no database at all the title follows the transcript.
//
// Without a path, the stored one is kept, because a replay overwrites the row.
func (s antigravitySource) describeSession(ing *Ingester, sess *model.Session, noDBTitle bool) error {
	summaries := s.summaries
	if summaries == nil { // ParseFile outside a pass
		summaries = newAgySummaries(s.root, ing.log)
		summaries.afterCopy = s.afterCopy
		defer summaries.close()
	}
	var storedPath, storedTitle string
	err := ing.db.QueryRow(`SELECT COALESCE(project_path, ''), COALESCE(title, '') FROM sessions
		WHERE uuid = ? AND source = ?`, sess.UUID, model.SourceAntigravity).Scan(&storedPath, &storedTitle)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	row, err := summaries.find(sess.UUID)
	sess.ProjectPath = row.projectPath
	if sess.ProjectPath == "" {
		sess.ProjectPath = storedPath
	}
	if noDBTitle {
		return nil
	}
	switch {
	case err == nil:
		if title := titleFrom(strings.TrimSpace(redactString(row.title))); title != "" {
			sess.Title = title
		}
	case errors.Is(err, errAgyUnavailable):
		// Redacted again: the rules may have grown since it was stored.
		if title := titleFrom(strings.TrimSpace(redactString(storedTitle))); title != "" {
			sess.Title = title
		}
	}
	return nil
}

// Step types of a transcript line.
const (
	agyUserInput       = "USER_INPUT"
	agyUserExplicit    = "USER_EXPLICIT"
	agyPlannerResponse = "PLANNER_RESPONSE"
	agyGeneric         = "GENERIC"
	agySystemMessage   = "SYSTEM_MESSAGE"
)

const (
	agyMCPTool = "call_mcp_tool"
	// agyClioServer is the name clio's README registers its MCP server under; agy
	// records only the name the user chose.
	agyClioServer = "clio"
)

// agyStep is one transcript line. Token counts are read separately (agyUsage).
type agyStep struct {
	StepIndex  *int            `json:"step_index"` // nil when the line has none
	Source     string          `json:"source"`
	Type       string          `json:"type"`
	CreatedAt  string          `json:"created_at"`
	Content    string          `json:"content"`
	Thinking   string          `json:"thinking"`
	Error      json.RawMessage `json:"error"`
	Model      string          `json:"model"`
	ResponseID string          `json:"response_id"`
	ToolCalls  []agyToolCall   `json:"tool_calls"`
}

type agyToolCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// agyUsage is one model response's token counts.
type agyUsage struct {
	model  string
	tokens map[string]json.RawMessage
}

// antigravityUsageCanon maps agy's token keys to canonical columns. input_tokens
// does not include cache reads.
var antigravityUsageCanon = map[string]func(*model.SessionUsage, int64){
	"input_tokens":      func(r *model.SessionUsage, n int64) { r.InputTokens += n },
	"output_tokens":     func(r *model.SessionUsage, n int64) { r.OutputTokens += n },
	"cache_read_tokens": func(r *model.SessionUsage, n int64) { r.CacheRead += n },
}

// ParseFile replays a whole transcript. startOffset and startSeq are zero, as for
// every whole-file-replay source.
func (s antigravitySource) ParseFile(ing *Ingester, f *os.File, startOffset int64, startSeq int, path string) (parseResult, error) {
	if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
		return parseResult{}, err
	}
	sess := model.Session{UUID: s.SessionIDFromPath(path), SourceFile: path, Source: model.SourceAntigravity}
	var msgs []model.Message
	var consumed, unparsed int64
	seq := startSeq
	var firstStep *int             // inferred step_index of the file's first line
	var firstSeen int              // the first step_index read
	var above int                  // lines before the first one carrying a step_index
	dropResults := false           // the results that follow may be clio's own
	clioTasks := map[string]bool{} // background tasks started by dropped results
	ownTasks := map[string]bool{}  // background tasks seen starting in kept results
	clioDrop := false              // the dropped results are those of a clio call
	lostClioTask := false          // such a result could not be read
	// unreadable is called for a line that is skipped: it may have been a call to
	// clio, or the line telling which background task a clio call became.
	unreadable := func() {
		unparsed++
		if clioDrop {
			lostClioTask = true
		}
		dropResults = true
	}
	seenSteps := map[int]bool{}        // step_index values, to report repeats
	usageByID := map[string]agyUsage{} // by response_id, later wins
	var usageOrder []string
	var usageSkipped int64
	private := false    // a user step carried a <private> element
	unfinished := false // the file ends in a line still being written

	// Every message of one line shares its timestamp and redacted raw_json.
	var ts int64
	var raw string
	add := func(role, content string, tcs []model.ToolCall, targets []model.ToolTarget) {
		if content == "" {
			return
		}
		msgs = append(msgs, model.Message{
			SessionUUID: sess.UUID,
			Seq:         seq,
			TS:          ts,
			Role:        role,
			Content:     truncateForFTS(content),
			RawJSON:     raw,
			ToolCalls:   tcs,
			Targets:     targets,
		})
		seq++
	}

	r := bufio.NewReaderSize(f, readBufBytes)
	for {
		data, n, terminated, overCap, err := readCappedLine(r, maxLineBytes)
		if err != nil && err != io.EOF {
			return parseResult{}, err
		}
		if !terminated {
			unfinished = n > 0
			break
		}
		consumed += int64(n)
		if overCap {
			ing.log.Warn("skip over-cap line", "file", path, "bytes", n)
			unreadable()
			if firstStep == nil {
				above++
			}
			continue
		}
		line := bytes.TrimSuffix(data, []byte("\n"))
		if len(line) == 0 {
			continue
		}
		var step agyStep
		if err := json.Unmarshal(line, &step); err != nil {
			ing.log.Warn("skip malformed antigravity line", "file", path, "err", err)
			unreadable()
			if firstStep == nil {
				above++
			}
			continue
		}
		if step.StepIndex == nil {
			if firstStep == nil {
				above++
			}
		} else {
			if firstStep == nil {
				// Each line above could account for one step_index.
				start := max(*step.StepIndex-above, 0)
				firstStep, firstSeen = &start, *step.StepIndex
			}
			if seenSteps[*step.StepIndex] {
				ing.log.Warn("repeated step_index; keeping both", "file", path, "step_index", *step.StepIndex)
			}
			seenSteps[*step.StepIndex] = true
		}

		if step.Type == agyUserInput && strings.Contains(strings.ToLower(step.Content), "<private") {
			private = true
		}

		ts = parseTS(step.CreatedAt)
		if ts != 0 {
			if sess.StartedAt == 0 || ts < sess.StartedAt {
				sess.StartedAt = ts
			}
			if ts > sess.EndedAt {
				sess.EndedAt = ts
			}
		}
		raw = string(redactJSON(line))

		switch {
		case step.Type == agyUserInput && step.Source == agyUserExplicit:
			dropResults, clioDrop = false, false
			// <private> goes first so nothing inside it shapes the unwrapping, and
			// redaction last: after a trailing "token:" it would eat the closing tag
			// and pull agy's metadata into the request.
			text := agyText(agyUserText(stripPrivate(step.Content)))
			add(model.RoleUser, text, nil, nil)
			if sess.Title == "" && text != "" {
				sess.Title = titleFrom(text)
			}

		case step.Type == agyPlannerResponse:
			dropResults, clioDrop = false, false
			add(model.RoleThinking, agyText(step.Thinking), nil, nil)
			add(model.RoleAssistant, agyText(step.Content), nil, nil)
			for _, call := range step.ToolCalls {
				if call.Name == "" {
					continue
				}
				var args map[string]json.RawMessage
				_ = json.Unmarshal(call.Args, &args) // not an object: name only
				if call.Name == agyMCPTool && agyArg(args, "ServerName") == agyClioServer {
					dropResults, clioDrop = true, true
					continue
				}
				summary, targets := agyCall(call.Name, args)
				add(model.RoleToolUse, agyText(call.Name+" "+summary),
					[]model.ToolCall{{ToolName: call.Name, ParamsSummary: summary}}, targets)
			}
			tokens := agyTokens(line)
			if step.ResponseID == "" || tokens == nil {
				usageSkipped++
				continue
			}
			if _, seen := usageByID[step.ResponseID]; !seen {
				usageOrder = append(usageOrder, step.ResponseID)
			}
			usageByID[step.ResponseID] = agyUsage{model: step.Model, tokens: tokens}

		case step.Type == agyGeneric:
			// Results name no call, so every result of a step that called clio goes.
			task, started := agyStartedTask(step.Content, sess.UUID)
			if dropResults {
				if started {
					clioTasks[task] = true
				}
				continue
			}
			if started {
				ownTasks[task] = true
			}
			text := step.Content
			if text == "" {
				text = toolResultText(step.Error)
			}
			add(model.RoleToolResult, strings.TrimSpace(stripAgyTimeLines(agyText(text))), nil, nil)

		case step.Type == agySystemMessage:
			if report, task, ok := agyTaskReport(step.Content, sess.UUID); ok && !clioTasks[task] && (!lostClioTask || ownTasks[task]) {
				add(model.RoleToolResult, agyText(report), nil, nil)
			}

		default:
			// Includes USER_INPUT from another source.
			if step.Type == agyUserInput {
				dropResults, clioDrop = false, false
			}
			unparsed++
			if clioDrop {
				lostClioTask = true
			}
		}
	}

	if err := ing.refuseLostBeginning(sess.UUID, path, firstStep, firstSeen); err != nil {
		return parseResult{}, err
	}

	acc := newUsageAcc(model.SourceAntigravity)
	usage := &usageResult{}
	for _, id := range usageOrder {
		u := usageByID[id]
		usage.Unmapped += acc.addCategories(u.model, u.tokens, antigravityUsageCanon, "")
	}
	usage.Skipped = usageSkipped
	usage.Rows = acc.finish(sess.UUID, true)
	usage.Outcome = usageReplace
	if len(usage.Rows) == 0 {
		usage.Outcome = usageDelete
	}
	if err := s.describeSession(ing, &sess, private || unparsed > 0 || unfinished || firstStep == nil || firstSeen != 0); err != nil {
		return parseResult{}, err
	}
	res := parseResult{Session: sess, Messages: msgs, Consumed: consumed, Unparsed: unparsed, Usage: usage}
	if firstStep != nil {
		res.HeadMark = agyStartMark + strconv.Itoa(*firstStep)
	}
	return res, nil
}

// agyStartMark prefixes the step a file started at, kept in ingest_state's
// head_fingerprint. That column only serves incremental resume, which a
// whole-file-replay source never does.
const agyStartMark = "step:"

// refuseLostBeginning fails the pass when a transcript starts later than the one
// the session was indexed from, or holds no step at all: replacing the indexed
// rows with what is left would erase history. first is the inferred step_index of
// the file's first line, nil when no line has one, and seen the first one read. With nothing indexed yet, what
// is there gets indexed.
func (ing *Ingester) refuseLostBeginning(uuid, path string, first *int, seen int) error {
	if first != nil && *first == 0 {
		return nil
	}
	var indexed bool
	if err := ing.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE session_uuid = ?)`, uuid).Scan(&indexed); err != nil {
		return err
	}
	if !indexed {
		if first != nil {
			ing.log.Warn("antigravity transcript does not start at step 0", "file", path, "step_index", *first)
		}
		return nil
	}
	if first == nil {
		return errors.New("transcript holds no step: keeping the indexed messages")
	}
	var mark string
	err := ing.db.QueryRow(`SELECT head_fingerprint FROM ingest_state WHERE source_file = ?`, path).Scan(&mark)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// No mark (or a row for another path) means the index started at step 0.
	stored := 0
	if text, ok := strings.CutPrefix(mark, agyStartMark); ok {
		stored, _ = strconv.Atoi(text)
	}
	if *first > stored {
		return fmt.Errorf("transcript now begins at step_index %d, past step %d it was indexed from: keeping the indexed messages", seen, stored)
	}
	return nil
}

// agyText redacts and trims text bound for the index.
func agyText(s string) string {
	return strings.TrimSpace(redactString(strings.TrimSpace(s)))
}

const (
	agyRequestOpen  = "<USER_REQUEST>"
	agyRequestClose = "</USER_REQUEST>"
)

// agyWrapperless are the elements agy appends around a request, removed one by one
// when the request wrapper is missing.
var agyWrapperless = []string{"ADDITIONAL_METADATA", "USER_SETTINGS_CHANGE"}

// agyUserText returns what the user typed. With the wrapper it is everything up to the
// last closing tag, so a request that mentions the tags survives and unknown trailing
// elements go. Without it only complete known elements are removed: indexing some
// metadata is a smaller error than losing what the user wrote.
func agyUserText(s string) string {
	if _, rest, found := strings.Cut(s, agyRequestOpen); found {
		if i := strings.LastIndex(rest, agyRequestClose); i >= 0 {
			return rest[:i]
		}
		return rest
	}
	for _, tag := range agyWrapperless {
		s = agyRemoveElements(s, "<"+tag+">", "</"+tag+">")
	}
	return s
}

// agyRemoveElements drops every complete open…close span, in linear time.
func agyRemoveElements(s, open, closing string) string {
	var out strings.Builder
	for {
		before, rest, found := strings.Cut(s, open)
		if !found {
			break
		}
		_, after, closed := strings.Cut(rest, closing)
		if !closed {
			break
		}
		out.WriteString(before)
		s = after
	}
	out.WriteString(s)
	return out.String()
}

// stripAgyTimeLines removes the "Created At" and "Completed At" lines that open a tool
// result. They repeat the step's timestamp and would fill search snippets. Anything
// else is returned unchanged.
func stripAgyTimeLines(s string) string {
	created, rest, found := strings.Cut(s, "\n")
	if !found || !agyTimeLine(created, "Created At: ") {
		return s
	}
	completed, rest, _ := strings.Cut(rest, "\n")
	if !agyTimeLine(completed, "Completed At: ") {
		return s
	}
	return rest
}

func agyTimeLine(line, prefix string) bool {
	value, found := strings.CutPrefix(strings.TrimSuffix(line, "\r"), prefix)
	if !found {
		return false
	}
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

// agyBackgroundTaskRe is the sentence agy's result opens with when a command moves
// to the background.
var agyBackgroundTaskRe = regexp.MustCompile(`^Tool is running as a background task with task id: ([^/\s]+)/task-([0-9]+)(?:\s|$)`)

// agyStartedTask returns the task a result says its call became. Only the opening
// sentence, after the time lines, counts: a result may quote one.
func agyStartedTask(content, conversation string) (string, bool) {
	rest := strings.TrimSpace(content)
	for _, prefix := range []string{"Created At: ", "Completed At: "} {
		if line, after, found := strings.Cut(rest, "\n"); found && agyTimeLine(line, prefix) {
			rest = after
		}
	}
	m := agyBackgroundTaskRe.FindStringSubmatch(rest)
	if m == nil || m[1] != conversation {
		return "", false
	}
	return m[2], true
}

// agyTaskReport returns the output in the report of a finished background command,
// the only SYSTEM_MESSAGE that is indexed. This is not a documented format: when it
// stops matching, the output goes missing rather than noise being indexed.
func agyTaskReport(content, conversation string) (report, task string, ok bool) {
	if conversation == "" {
		return "", "", false
	}
	// The element opens on its own line; the preamble above also names the tag.
	_, body, found := strings.Cut(content, "\n<SYSTEM_MESSAGE>\n")
	if !found {
		return "", "", false
	}
	end := strings.LastIndex(body, "</SYSTEM_MESSAGE>")
	if end < 0 {
		return "", "", false
	}
	body = body[:end]
	line, _, _ := strings.Cut(body, "\n")
	const marker = " content="
	header, result, found := strings.Cut(line, marker)
	if !found || !strings.HasPrefix(header, "[Message] ") || !strings.Contains(result, "finished with result:") {
		return "", "", false
	}
	for _, field := range strings.Fields(header) {
		task, found := strings.CutPrefix(field, "sender="+conversation+"/task-")
		if found && task != "" && strings.Trim(task, "0123456789") == "" {
			return body[len(header)+len(marker):], task, true
		}
	}
	return "", "", false
}

// agyArg returns a string argument, or "" when it is missing or not a string.
func agyArg(args map[string]json.RawMessage, key string) string {
	var v string
	if json.Unmarshal(args[key], &v) != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// agyTargetArg maps a tool to the argument naming what it acted on.
var agyTargetArg = map[string]struct{ arg, kind string }{
	"write_file":  {"Path", model.TargetFile},
	"edit_file":   {"Path", model.TargetFile},
	"read_file":   {"Path", model.TargetFile},
	"run_command": {"CommandLine", model.TargetCommand},
}

// agyCall returns a tool call's short summary and its activity facts. File contents,
// replacement text and MCP arguments are never part of either. Values are redacted
// in full before they are cut.
func agyCall(name string, args map[string]json.RawMessage) (string, []model.ToolTarget) {
	targets := []model.ToolTarget{{Kind: model.TargetTool, Value: name}}
	var value string
	if name == agyMCPTool {
		value = strings.TrimSpace(agyArg(args, "ServerName") + " " + agyArg(args, "ToolName"))
	}
	spec, known := agyTargetArg[name]
	if known {
		value = agyArg(args, spec.arg)
	}
	if value == "" {
		return "", targets
	}
	redacted := redactString(value)
	if known && strings.TrimSpace(redacted) != "" {
		targets = append(targets, model.ToolTarget{Kind: spec.kind, Value: capValue(redacted)})
	}
	return trimToValidUTF8(firstLine(redacted, 200)), targets
}

// agyTokens returns a line's numeric *_tokens fields, or nil when it has none. Other
// numbers on the line (step_index, …) are not usage.
func agyTokens(line []byte) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(line, &fields) != nil {
		return nil
	}
	var out map[string]json.RawMessage
	for k, v := range fields {
		var n *int64
		if !strings.HasSuffix(k, "_tokens") || json.Unmarshal(v, &n) != nil || n == nil {
			continue
		}
		if out == nil {
			out = map[string]json.RawMessage{}
		}
		out[k] = v
	}
	return out
}
