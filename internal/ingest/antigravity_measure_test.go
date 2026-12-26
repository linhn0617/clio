package ingest_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/doctor"
	"github.com/linhn0617/clio/internal/ingest"
	"github.com/linhn0617/clio/internal/watcher"
)

// The measurement behind tasks.md 7.4, recorded in the change directory:
//
//	CLIO_MEASURE=1 go test -count=1 -timeout 60m -run TestMeasureAntigravityAppend -v ./internal/ingest/
func TestMeasureAntigravityAppend(t *testing.T) {
	if os.Getenv("CLIO_MEASURE") == "" {
		t.Skip("set CLIO_MEASURE=1 to measure")
	}
	const appends = measureAppends
	database, dbPath, ing, _, projects, path, line, transcriptBytes := measureSetup(t)
	steps := measureSteps
	ctx := context.Background()
	start := time.Now()
	if _, ok, err := ing.IngestFile(ctx, path, false); err != nil || !ok {
		t.Fatal(ok, err)
	}
	first := time.Since(start)

	t.Logf("transcript %d steps, %.1f MB; first ingest %v; %s", steps, float64(transcriptBytes)/(1<<20), first, bloat(database, projects, dbPath))

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var times []time.Duration
	var ratios bloatTrace
	for i := steps; i < steps+appends; i++ {
		if _, err := f.Write(line(i)); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, ok, err := ing.IngestFile(ctx, path, false); err != nil || !ok {
			t.Fatal(ok, err)
		}
		times = append(times, time.Since(start))
		ratios.sample(t, database)
	}
	t.Logf("fts bloat ratio after each append: %s", ratios)
	slices.Sort(times)
	t.Logf("%d one-step appends: median %v, min %v, p95 %v, max %v", appends,
		(times[appends/2-1]+times[appends/2])/2, times[0], times[appends*95/100-1], times[appends-1])
	var messages int
	if err := database.QueryRow(`SELECT count(*) FROM messages`).Scan(&messages); err != nil {
		t.Fatal(err)
	}
	wal, _ := os.Stat(dbPath + "-wal")
	main, _ := os.Stat(dbPath)
	if wal != nil && main != nil {
		t.Logf("messages %d; index %.0f MB, wal %.0f MB; %s", messages, float64(main.Size())/(1<<20), float64(wal.Size())/(1<<20), bloat(database, projects, dbPath))
	}
}

// The same transcript appended to every two simulated seconds, read through the
// watcher's replay limit, with the 60 s backstop's full pass in between. The clock
// is real time plus the skipped idle time, so nothing sleeps.
//
//	CLIO_MEASURE=1 go test -count=1 -timeout 60m -run TestMeasureAntigravityThrottled -v ./internal/ingest/
func TestMeasureAntigravityThrottled(t *testing.T) {
	if os.Getenv("CLIO_MEASURE") == "" {
		t.Skip("set CLIO_MEASURE=1 to measure")
	}
	const appends, interval, backstop = measureAppends, 2 * time.Second, 60 * time.Second
	database, dbPath, ing, root, projects, path, line, _ := measureSetup(t)
	ctx := context.Background()
	if _, ok, err := ing.IngestFile(ctx, path, false); err != nil || !ok {
		t.Fatal(ok, err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var skipped time.Duration
	now := func() time.Time { return time.Now().Add(skipped) }
	w := watcher.New(ing, projects, slog.New(slog.DiscardHandler))
	w.Now = now

	indexedSize := func() (n int64) {
		if err := database.QueryRow(`SELECT last_size FROM ingest_state WHERE source_file = ?`, path).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	type unread struct {
		size int64
		at   time.Time
	}
	var pending []unread
	var limitedBusy, fullBusy, maxLag time.Duration
	var limited, full int
	var ratios bloatTrace
	// read runs one ingest call and accounts for it if it replayed the file.
	read := func(counter *int, busy *time.Duration, call func()) {
		before, start := indexedSize(), now()
		call()
		after, end := indexedSize(), now()
		if after == before {
			return
		}
		*counter++
		*busy += end.Sub(start)
		sampling := time.Now()
		ratios.sample(t, database)
		skipped -= time.Since(sampling) // not part of the session
		for len(pending) > 0 && pending[0].size <= after {
			maxLag = max(maxLag, end.Sub(pending[0].at))
			pending = pending[1:]
		}
	}

	begin := now()
	nextBackstop := begin.Add(backstop)
	dirty := map[string]struct{}{}
	for appended := 0; appended < appends || len(pending) > 0; {
		for appended < appends && !now().Before(begin.Add(time.Duration(appended)*interval)) {
			if _, err := f.Write(line(measureSteps + appended)); err != nil {
				t.Fatal(err)
			}
			fi, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			pending = append(pending, unread{fi.Size(), begin.Add(time.Duration(appended) * interval)})
			dirty[path] = struct{}{}
			appended++
		}
		var wait time.Duration
		if len(dirty) > 0 {
			read(&limited, &limitedBusy, func() { wait = w.Flush(ctx, dirty) })
		}
		if !now().Before(nextBackstop) {
			read(&full, &fullBusy, func() {
				if _, err := ing.IngestAll(ctx, projects, false); err != nil {
					t.Fatal(err)
				}
			})
			nextBackstop = nextBackstop.Add(backstop)
		}
		// Skip to the next thing that happens.
		next := nextBackstop
		if appended < appends {
			if at := begin.Add(time.Duration(appended) * interval); at.Before(next) {
				next = at
			}
		}
		if at := now().Add(wait); wait > 0 && at.Before(next) {
			next = at
		}
		if d := next.Sub(now()); d > 0 && (appended < appends || len(pending) > 0) {
			skipped += d
		}
	}
	session := now().Sub(begin)
	share := func(d time.Duration) float64 { return 100 * d.Seconds() / session.Seconds() }
	t.Logf("%d appends every %v over %v: %d limited replays busy %v (%.1f%%) + %d backstop replays busy %v (%.1f%%), max lag %v; %s",
		appends, interval, session.Round(time.Second), limited, limitedBusy.Round(time.Second), share(limitedBusy),
		full, fullBusy.Round(time.Second), share(fullBusy), maxLag.Round(time.Second), bloat(database, projects, dbPath))

	t.Logf("fts bloat ratio after each replay: %s", ratios)

	fresh, _, freshIng, freshRoot, _ := agyExternalSetup(t)
	copyPath := filepath.Join(freshRoot, "conv", ".system_generated", "logs", "transcript_full.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(copyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	summaries, err := os.ReadFile(filepath.Join(filepath.Dir(root), "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(freshRoot), "conversation_summaries.db"), summaries, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := freshIng.IngestFile(ctx, copyPath, false); err != nil || !ok {
		t.Fatal(ok, err)
	}
	got, want := measureRows(t, database), measureRows(t, fresh)
	t.Logf("final index equals a from-scratch ingest: %v (%d rows: session, messages, tool calls, targets, usage)", slices.Equal(got, want), len(got))
	if !slices.Equal(got, want) {
		t.Errorf("final index differs: %d rows, want %d", len(got), len(want))
	}
}

// bloatTrace follows the ratio doctor's "fts bloat" check reports.
type bloatTrace struct {
	min, max, last float64
	n, falls       int
}

func (b *bloatTrace) sample(t *testing.T, database *db.DB) {
	t.Helper()
	var r float64
	if err := database.QueryRow(`SELECT 1.0 * (SELECT SUM(pgsize) FROM dbstat WHERE name = 'messages_fts_data')
		/ (SELECT SUM(pgsize) FROM dbstat WHERE name = 'messages')`).Scan(&r); err != nil {
		t.Fatal(err)
	}
	if b.n == 0 || r < b.min {
		b.min = r
	}
	b.max = max(b.max, r)
	if b.n > 0 && r < b.last-0.2 {
		b.falls++ // FTS5 merged tombstoned segments away
	}
	b.last, b.n = r, b.n+1
}

func (b bloatTrace) String() string {
	return fmt.Sprintf("%d samples, min %.2f, max %.2f, last %.2f, %d falls of more than 0.2", b.n, b.min, b.max, b.last, b.falls)
}

// staleCounter counts the watcher's given-up replays from its log.
type staleCounter struct {
	slog.Handler
	mu          sync.Mutex
	total, most int64
}

func (c *staleCounter) Enabled(context.Context, slog.Level) bool { return true }

func (c *staleCounter) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "in_a_row" {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.total++
			c.most = max(c.most, a.Value.Int64())
		}
		return true
	})
	return nil
}

// Another writer appends while the running watcher replays: real time, real events.
//
//	CLIO_MEASURE=1 go test -count=1 -timeout 60m -run TestMeasureAntigravityConcurrentWriter -v ./internal/ingest/
func TestMeasureAntigravityConcurrentWriter(t *testing.T) {
	if os.Getenv("CLIO_MEASURE") == "" {
		t.Skip("set CLIO_MEASURE=1 to measure")
	}
	const writing = 3 * time.Minute
	for _, interval := range []time.Duration{200 * time.Millisecond, 2 * time.Second, 10 * time.Second} {
		t.Run(interval.String(), func(t *testing.T) {
			database, _, ing, _, projects, path, line, _ := measureSetup(t)
			ctx, cancel := context.WithCancel(context.Background())
			if _, ok, err := ing.IngestFile(ctx, path, false); err != nil || !ok {
				t.Fatal(ok, err)
			}
			stales := &staleCounter{Handler: slog.DiscardHandler}
			w := watcher.New(ing, projects, slog.New(stales))
			done := make(chan error, 1)
			go func() { done <- w.Run(ctx) }()
			defer func() { cancel(); <-done }()
			time.Sleep(3 * time.Second) // let it watch

			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			type unread struct {
				size int64
				at   time.Time
			}
			// The writer has its own goroutine and never touches the index, so a replay
			// holding the database cannot hold back an append.
			appends := make(chan unread, int(writing/interval)+1)
			begin := time.Now()
			go func() {
				defer close(appends)
				for i := 0; time.Duration(i)*interval < writing; i++ {
					time.Sleep(time.Until(begin.Add(time.Duration(i) * interval)))
					if _, err := f.Write(line(measureSteps + i)); err != nil {
						t.Error(err)
						return
					}
					fi, err := f.Stat()
					if err != nil {
						t.Error(err)
						return
					}
					appends <- unread{fi.Size(), time.Now()}
				}
			}()
			var pending []unread
			var maxLag time.Duration
			var appended, reads int
			var indexed int64
			for open := true; open || len(pending) > 0; {
				var size int64
				if err := database.QueryRow(`SELECT last_size FROM ingest_state WHERE source_file = ?`, path).Scan(&size); err != nil {
					t.Fatal(err)
				}
				seen := time.Now()
				if size != indexed {
					indexed = size
					reads++
				}
			drain:
				for open {
					select {
					case a, ok := <-appends:
						if !ok {
							open = false
							break drain
						}
						pending = append(pending, a)
						appended++
					default:
						break drain
					}
				}
				for len(pending) > 0 && pending[0].size <= size {
					maxLag = max(maxLag, seen.Sub(pending[0].at))
					pending = pending[1:]
				}
				if time.Since(begin) > writing+3*time.Minute {
					t.Fatalf("%d appends still unindexed", len(pending))
				}
				time.Sleep(100 * time.Millisecond)
			}
			stales.mu.Lock()
			defer stales.mu.Unlock()
			t.Logf("%d appends every %v for %v: %d states indexed, %d replays given up (at most %d in a row), max lag %v, all indexed after %v",
				appended, interval, writing, reads-1, stales.total, stales.most, maxLag.Round(time.Second), time.Since(begin).Round(time.Second))
		})
	}
}

const measureSteps, measureAppends = 5000, 200

func bloat(database *db.DB, projects, dbPath string) string {
	for _, r := range doctor.Run(database, projects, dbPath) {
		if r.Name == "fts bloat" {
			return fmt.Sprintf("fts bloat ok=%v %s", r.OK, r.Detail)
		}
	}
	return "no fts bloat result"
}

func measureRows(t *testing.T, database *db.DB) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT concat_ws('|', 's', uuid, COALESCE(project_path,''), started_at, ended_at, turn_count, COALESCE(title,''), source) FROM sessions ORDER BY uuid`,
		`SELECT concat_ws('|', 'm', seq, ts, role, content, raw_json) FROM messages ORDER BY seq`,
		`SELECT concat_ws('|', 'c', m.seq, c.tool_name, c.params_summary) FROM tool_calls c JOIN messages m ON m.id = c.message_id ORDER BY m.seq, c.rowid`,
		`SELECT concat_ws('|', 't', m.seq, x.kind, x.value) FROM tool_targets x JOIN messages m ON m.id = x.message_id ORDER BY m.seq, x.rowid`,
		`SELECT concat_ws('|', 'u', model, input_tokens, output_tokens, cache_read_tokens) FROM session_usage ORDER BY model`,
	} {
		rows, err := database.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// measureSetup writes the synthetic transcript and its summaries row, and returns
// the generator for further lines.
func measureSetup(t *testing.T) (database *db.DB, dbPath string, ing *ingest.Ingester, root, projects, path string, line func(int) []byte, size int) {
	t.Helper()
	const steps, textBytes = measureSteps, 1000
	database, dbPath, ing, root, projects = agyExternalSetup(t)

	summaries, err := sql.Open("sqlite", filepath.Join(filepath.Dir(root), "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE conversation_summaries (conversation_id text PRIMARY KEY, title text, workspace_uris text)`,
		`INSERT INTO conversation_summaries VALUES ('conv', 'measured', '["file:///Users/dev/p"]')`,
	} {
		if _, err := summaries.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	summaries.Close()

	words := strings.Fields("index replay session transcript message search token cache model project result command output error file path test build fix change")
	text := func(i int) string {
		var b strings.Builder
		for n := 0; b.Len() < textBytes; n++ {
			fmt.Fprintf(&b, "%s%d ", words[(i*7+n*3)%len(words)], (i*31+n)%997)
		}
		return b.String()
	}
	line = func(i int) []byte {
		m := map[string]any{"step_index": i, "status": "DONE", "created_at": "2026-12-26T09:00:00Z"}
		switch i % 10 {
		case 0:
			m["type"], m["source"], m["content"] = "USER_INPUT", "USER_EXPLICIT", "<USER_REQUEST>\n"+text(i)+"\n</USER_REQUEST>"
		case 1, 3, 5, 7, 9:
			m["type"], m["source"], m["content"] = "PLANNER_RESPONSE", "MODEL", text(i)
			m["model"], m["response_id"], m["input_tokens"], m["output_tokens"] = "m", fmt.Sprint("r", i), 100, 10
			m["tool_calls"] = []any{map[string]any{"name": "view_file", "args": map[string]any{"AbsolutePath": fmt.Sprintf("/Users/dev/p/f%d.go", i)}}}
		default:
			m["type"], m["source"], m["content"] = "GENERIC", "MODEL", text(i)
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return append(b, '\n')
	}

	path = filepath.Join(root, "conv", ".system_generated", "logs", "transcript_full.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	var transcript []byte
	for i := range steps {
		transcript = append(transcript, line(i)...)
	}
	if err := os.WriteFile(path, transcript, 0o600); err != nil {
		t.Fatal(err)
	}
	return database, dbPath, ing, root, projects, path, line, len(transcript)
}

// The comparison behind "equals a from-scratch ingest" must see every table a
// transcript feeds.
func TestMeasureRowsCoverEverythingATranscriptFeeds(t *testing.T) {
	database, _, ing, root, _ := agyExternalSetup(t)
	path := filepath.Join(root, "conv", ".system_generated", "logs", "transcript_full.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	step := strings.Replace(agyExternalStep, "%STEP%", "0", 1) +
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-26T09:00:01Z","content":"ok","model":"m","response_id":"r","input_tokens":5,"output_tokens":1,"tool_calls":[{"name":"run_command","args":{"CommandLine":"pwd"}}]}` + "\n"
	if err := os.WriteFile(path, []byte(step), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := ing.IngestFile(context.Background(), path, false); err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, change := range []string{
		`UPDATE session_usage SET input_tokens = input_tokens + 1`,
		`UPDATE tool_targets SET value = 'other'`,
		`UPDATE tool_calls SET params_summary = 'other'`,
		`UPDATE sessions SET title = 'other'`,
		`UPDATE sessions SET project_path = '/other'`,
		`UPDATE sessions SET turn_count = turn_count + 1`,
		`UPDATE sessions SET ended_at = ended_at + 1`,
		`UPDATE messages SET ts = ts + 1`,
	} {
		before := measureRows(t, database)
		res, err := database.Exec(change)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			t.Fatalf("%s changed nothing", change)
		}
		if slices.Equal(before, measureRows(t, database)) {
			t.Errorf("the comparison does not see: %s", change)
		}
	}
}
