package ingest

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/search"
	"github.com/linhn0617/clio/internal/sessions"
)

// The fixtures copy the field layout of the "attachment" events Claude Code
// writes for a message delivered while it was busy; every value is synthetic.

const (
	queuedTS     = "2026-04-26T11:00:03.000Z"
	queuedTSms   = int64(1777201203000)
	queuedSource = "00000000-0000-0000-0000-00000000q001"
)

func jsonLine(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// queuedLine builds a queued_command event; att overrides attachment fields,
// and a nil value removes one.
func queuedLine(t *testing.T, prompt any, att map[string]any) string {
	t.Helper()
	a := map[string]any{
		"type": "queued_command", "prompt": prompt, "commandMode": "prompt",
		"origin": map[string]any{"kind": "human"}, "humanTurn": true,
		"source_uuid": queuedSource, "timestamp": queuedTS,
	}
	for k, v := range att {
		if v == nil {
			delete(a, k)
		} else {
			a[k] = v
		}
	}
	return jsonLine(t, map[string]any{
		"type": "attachment", "uuid": "evt-att", "timestamp": queuedTS, "sessionId": "sess-1",
		"attachment": a, "rendered": []any{map[string]any{"text": prompt}},
	})
}

func userLine(t *testing.T, uuid, content string, sentAtMs int64) string {
	t.Helper()
	ev := map[string]any{
		"type": "user", "uuid": uuid, "timestamp": "2026-04-26T11:02:00Z", "sessionId": "sess-1",
		"message": map[string]any{"role": "user", "content": content},
	}
	if sentAtMs != 0 {
		ev["sentAtMs"] = sentAtMs
		ev["promptSource"] = "queued"
	}
	return jsonLine(t, ev)
}

// transcript returns "role: content" for every indexed message in seq order,
// read the way `clio show` reads it.
func transcript(t *testing.T, database *db.DB) []string {
	t.Helper()
	msgs, _, err := sessions.GetMessages(context.Background(), database, "sess-1", 0, 100, true, false)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range msgs {
		out = append(out, m.Role+": "+m.Content)
	}
	return out
}

func countContent(t *testing.T, database *db.DB, content string) int {
	t.Helper()
	n := 0
	for _, m := range transcript(t, database) {
		if strings.HasSuffix(m, ": "+content) {
			n++
		}
	}
	return n
}

func indexLines(t *testing.T, lines ...string) *db.DB {
	t.Helper()
	projects := t.TempDir()
	writeSession(t, projects, "-Users-lin-Herd-x", "sess-1", lines...)
	database := openTestDB(t)
	if _, err := New(database, nil).IngestAll(context.Background(), projects, false); err != nil {
		t.Fatal(err)
	}
	return database
}

func TestQueuedHumanMessageIsIndexedInPlace(t *testing.T) {
	for name, prompt := range map[string]any{
		"string": "stop, do not push the walrus branch",
		"blocks": []any{
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": "aGk="}},
			map[string]any{"type": "text", "text": "stop, do not push the walrus branch"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			database := indexLines(t, evUser1, evAsst1, queuedLine(t, prompt, nil), evUser2)
			got := transcript(t, database)
			want := "user: stop, do not push the walrus branch"
			at := slices.Index(got, want)
			if at < 1 || at != len(got)-2 || !strings.HasPrefix(got[at-1], "tool_use: ") || got[at+1] != "user: thanks, looks good" {
				t.Fatalf("queued message not between the tool call and the next prompt: %q", got)
			}
			hits, err := search.Search(context.Background(), database, search.Options{Query: "walrus", Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(hits) != 1 {
				t.Fatalf("search hits=%d want 1", len(hits))
			}
			var ts int64
			var turns int
			if err := database.QueryRow(`SELECT m.ts, s.turn_count FROM messages m JOIN sessions s ON s.uuid = m.session_uuid WHERE m.content LIKE '%walrus%'`).Scan(&ts, &turns); err != nil {
				t.Fatal(err)
			}
			if ts != queuedTSms/1000 || turns != 3 {
				t.Fatalf("ts=%d turns=%d want %d and 3", ts, turns, queuedTSms/1000)
			}
		})
	}
}

func TestQueuedMessageFollowedByItsUserEventIsStoredOnce(t *testing.T) {
	const text = "stop the walrus"
	for name, user := range map[string]string{
		"user uuid is the queued source uuid": userLine(t, queuedSource, text, 0),
		"same send time":                      userLine(t, "evt-u", text, queuedTSms+40),
	} {
		t.Run(name, func(t *testing.T) {
			database := indexLines(t, evUser1, queuedLine(t, text, nil), evAsst1, user)
			if n := countContent(t, database, text); n != 1 {
				t.Fatalf("stored %d times, want 1: %q", n, transcript(t, database))
			}
		})
	}
}

func TestSameTextTypedAgainIsKept(t *testing.T) {
	const text = "continue"
	second := queuedLine(t, text, map[string]any{"source_uuid": "00000000-0000-0000-0000-00000000q002"})
	for name, c := range map[string]struct {
		lines []string
		want  int
	}{
		"later typed prompt":         {[]string{queuedLine(t, text, nil), userLine(t, "evt-u", text, 0)}, 2},
		"sent a second later":        {[]string{queuedLine(t, text, nil), userLine(t, "evt-u", text, queuedTSms+1000)}, 2},
		"two queued messages":        {[]string{queuedLine(t, text, nil), second}, 2},
		"same id but different text": {[]string{queuedLine(t, "continue now", nil), userLine(t, queuedSource, text, 0)}, 1},
		"one queued, its user event, then a retype": {[]string{
			queuedLine(t, text, nil), userLine(t, queuedSource, text, 0), userLine(t, "evt-u2", text, 0),
		}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			database := indexLines(t, c.lines...)
			if n := countContent(t, database, text); n != c.want {
				t.Fatalf("stored %d times, want %d: %q", n, c.want, transcript(t, database))
			}
		})
	}
}

func TestQueuedCommandFromOtherSourcesIsNotIndexed(t *testing.T) {
	origin := func(kind string) map[string]any { return map[string]any{"kind": kind} }
	for name, att := range map[string]map[string]any{
		"task notification":   {"commandMode": "task-notification", "origin": origin("task-notification"), "humanTurn": nil},
		"peer agent":          {"origin": origin("peer"), "isMeta": true, "humanTurn": nil},
		"coordinator":         {"commandMode": nil, "origin": origin("coordinator"), "isMeta": true},
		"unclassified":        {"commandMode": nil, "origin": origin("unclassified"), "isMeta": true},
		"no origin":           {"origin": nil},
		"human but meta":      {"isMeta": true},
		"human, not a prompt": {"commandMode": "task-notification"},
		"other attachment":    {"type": "hook_success"},
		// Shaped like a typed message in every other field: only origin.kind
		// keeps these out.
		"prompt from a task":          {"origin": origin("task-notification"), "humanTurn": nil},
		"prompt from a peer":          {"origin": origin("peer"), "humanTurn": nil},
		"prompt from a coordinator":   {"origin": origin("coordinator"), "humanTurn": nil},
		"prompt of unclassified kind": {"origin": origin("unclassified")},
		"prompt of an unknown kind":   {"origin": origin("some-future-kind")},
		"prompt with an empty origin": {"origin": map[string]any{}},
	} {
		t.Run(name, func(t *testing.T) {
			database := indexLines(t, evUser1, queuedLine(t, "walrus from a machine", att))
			if got := transcript(t, database); len(got) != 1 {
				t.Fatalf("want only the typed prompt, got %q", got)
			}
		})
	}
}

func TestQueuedMessageGetsTheUserTextTreatment(t *testing.T) {
	token := "ghp_" + strings.Repeat("A1b2", 9)
	prompt := "use " + token + " <private>walrus secret plan</private> then\n<system-reminder>\nzebrafish reminder\n</system-reminder>"
	database := indexLines(t, queuedLine(t, prompt, nil))
	var content, raw, title string
	if err := database.QueryRow(`SELECT m.content, m.raw_json, s.title FROM messages m JOIN sessions s ON s.uuid = m.session_uuid`).Scan(&content, &raw, &title); err != nil {
		t.Fatal(err)
	}
	for field, v := range map[string]string{"content": content, "raw_json": raw, "title": title} {
		if strings.Contains(v, token) || strings.Contains(v, "secret plan") {
			t.Errorf("%s leaks the token or private text: %s", field, v)
		}
	}
	if !strings.Contains(content, "[REDACTED:") || strings.Contains(content, "zebrafish") {
		t.Errorf("content = %q, want a redaction marker and no harness element", content)
	}
}

// growingSession indexes a session that gains lines between passes. index runs
// one pass (force for a full re-index) and returns the transcript.
func growingSession(t *testing.T, lines ...string) (database *db.DB, appendLine func(string), index func(force bool) []string) {
	t.Helper()
	projects := t.TempDir()
	path := writeSession(t, projects, "-Users-lin-Herd-x", "sess-1", lines...)
	database = openTestDB(t)
	ing := New(database, nil)
	index = func(force bool) []string {
		t.Helper()
		if _, err := ing.IngestAll(context.Background(), projects, force); err != nil {
			t.Fatal(err)
		}
		return transcript(t, database)
	}
	appendLine = func(line string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
		// Growth alone marks the append; keep the mtime moving as well.
		now := time.Now()
		if err := os.Chtimes(path, now, now); err != nil {
			t.Fatal(err)
		}
	}
	return database, appendLine, index
}

func TestQueuedMessageAcrossIndexRuns(t *testing.T) {
	const text = "stop the walrus"
	_, appendLine, index := growingSession(t, evUser1, evAsst1)
	base := index(false)

	appendLine(queuedLine(t, text, nil))
	after := index(false)
	if want := append(slices.Clone(base), "user: "+text); !slices.Equal(after, want) {
		t.Fatalf("after append: %q want %q", after, want)
	}
	if again := index(false); !slices.Equal(again, after) {
		t.Fatalf("second run changed the index: %q", again)
	}

	// The matching user event arrives in a later pass than the queued one.
	appendLine(userLine(t, "evt-u", text, queuedTSms))
	appendLine(evUser2)
	last := index(false)
	if want := append(slices.Clone(after), "user: thanks, looks good"); !slices.Equal(last, want) {
		t.Fatalf("after the user event: %q want %q", last, want)
	}
	if full := index(true); !slices.Equal(full, last) {
		t.Fatalf("full re-index differs from incremental: %q vs %q", full, last)
	}
}

// One queued message absorbs one user event however the lines are split across
// passes: a second event matching it is stored, as a full re-index stores it.
func TestQueuedMessageAbsorbsOneUserEventAcrossIndexRuns(t *testing.T) {
	const text = "stop the walrus"
	first := userLine(t, queuedSource, text, 0)
	second := userLine(t, "evt-u2", text, queuedTSms+50)
	queued := queuedLine(t, text, nil)
	for name, passes := range map[string][][]string{
		"one line per pass":                   {{queued}, {first}, {second}},
		"absorbed in the pass that queued it": {{queued, first}, {second}},
		"both user events in a later pass":    {{queued}, {first, second}},
		"an unrelated pass in between":        {{queued}, {first}, {evAsst1}, {second}},
	} {
		t.Run(name, func(t *testing.T) {
			_, appendLine, index := growingSession(t, evUser1)
			index(false)
			var got []string
			for _, pass := range passes {
				for _, line := range pass {
					appendLine(line)
				}
				got = index(false)
			}
			full := index(true)
			if !slices.Equal(got, full) {
				t.Fatalf("incremental %q, full re-index %q", got, full)
			}
			n := 0
			for _, m := range got {
				if m == "user: "+text {
					n++
				}
			}
			if n != 2 {
				t.Fatalf("stored %d times, want 2: %q", n, got)
			}
		})
	}
}

// Without the queued row's raw_json a later pass cannot tell that a user event
// repeats it, so both rows are kept.
func TestQueuedMessageWithPrunedRawKeepsBothRows(t *testing.T) {
	const text = "stop the walrus"
	database, appendLine, index := growingSession(t, evUser1, queuedLine(t, text, nil))
	index(false)
	if _, err := database.Exec(`UPDATE messages SET raw_json = ''`); err != nil {
		t.Fatal(err)
	}
	appendLine(userLine(t, queuedSource, text, queuedTSms))
	index(false)
	if n := countContent(t, database, text); n != 2 {
		t.Fatalf("stored %d times, want 2: %q", n, transcript(t, database))
	}
}

// A user event written before its attachment is not merged, in one pass or two.
func TestUserEventBeforeItsQueuedAttachmentKeepsBothRows(t *testing.T) {
	const text = "stop the walrus"
	user := userLine(t, queuedSource, text, queuedTSms)
	queued := queuedLine(t, text, nil)

	database := indexLines(t, evUser1, user, queued)
	if n := countContent(t, database, text); n != 2 {
		t.Fatalf("one pass: stored %d times, want 2: %q", n, transcript(t, database))
	}

	database, appendLine, index := growingSession(t, evUser1, user)
	index(false)
	appendLine(queued)
	index(false)
	appendLine(evUser2)
	index(false)
	if n := countContent(t, database, text); n != 2 {
		t.Fatalf("two passes: stored %d times, want 2: %q", n, transcript(t, database))
	}
}

// Over the size cap the stored text has its middle cut out; the user event is
// cut the same way and still recognised.
func TestQueuedMessageOverTheSizeCap(t *testing.T) {
	text := "walrus-head " + strings.Repeat("lorem ipsum ", 8*1024) + "zebra-tail"
	if len(text) <= maxFTSContentBytes {
		t.Fatalf("test text is only %d bytes", len(text))
	}
	stored := func(t *testing.T, database *db.DB) {
		t.Helper()
		rows := transcript(t, database)
		if len(rows) != 2 {
			t.Fatalf("got %d rows, want the first prompt and the queued message once", len(rows))
		}
		got := strings.TrimPrefix(rows[1], "user: ")
		if got != truncateForFTS(text) || len(got) >= len(text) ||
			!strings.HasPrefix(got, "walrus-head ") || !strings.HasSuffix(got, "zebra-tail") {
			t.Fatalf("stored %d of %d bytes, want the capped head and tail", len(got), len(text))
		}
	}
	queued := queuedLine(t, text, nil)
	user := userLine(t, queuedSource, text, 0)
	t.Run("one pass", func(t *testing.T) {
		stored(t, indexLines(t, evUser1, queued, user))
	})
	t.Run("two passes", func(t *testing.T) {
		database, appendLine, index := growingSession(t, evUser1, queued)
		index(false)
		appendLine(user)
		index(false)
		stored(t, database)
	})
}

// A queued_command whose fields changed type is not indexed, but the line is
// logged and counted as unparsed so the loss can be seen. Attachments that are
// plainly not a typed message stay silent.
func TestQueuedCommandOfAnUnexpectedShapeIsReported(t *testing.T) {
	for name, c := range map[string]struct {
		att      map[string]any
		unparsed int
	}{
		"origin is a string":    {map[string]any{"origin": "human"}, 1},
		"commandMode is a list": {map[string]any{"commandMode": []any{"prompt"}}, 1},
		"isMeta is a string":    {map[string]any{"isMeta": "false"}, 1},
		"source_uuid is a num":  {map[string]any{"source_uuid": 7}, 1},
		"timestamp is a number": {map[string]any{"timestamp": queuedTSms}, 1},
		"prompt is an object":   {map[string]any{"prompt": map[string]any{"text": "walrus"}}, 1},
		"from another agent":    {map[string]any{"origin": map[string]any{"kind": "peer"}, "isMeta": "yes"}, 0},
		"other attachment":      {map[string]any{"type": "hook_success", "timestamp": queuedTSms}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			projects := t.TempDir()
			writeSession(t, projects, "-Users-lin-Herd-x", "sess-1", evUser1, queuedLine(t, "walrus", c.att))
			database := openTestDB(t)
			var logged strings.Builder
			if _, err := New(database, slog.New(slog.NewTextHandler(&logged, nil))).IngestAll(context.Background(), projects, false); err != nil {
				t.Fatal(err)
			}
			if got := transcript(t, database); len(got) != 1 {
				t.Fatalf("want only the typed prompt, got %q", got)
			}
			var unparsed int
			if err := database.QueryRow(`SELECT unparsed_lines FROM ingest_state`).Scan(&unparsed); err != nil {
				t.Fatal(err)
			}
			warned := strings.Contains(logged.String(), "skip malformed line")
			if unparsed != c.unparsed || warned != (c.unparsed > 0) {
				t.Fatalf("unparsed_lines=%d warned=%v want %d: %s", unparsed, warned, c.unparsed, logged.String())
			}
		})
	}
}
