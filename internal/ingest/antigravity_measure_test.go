package ingest_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	for i := steps; i < steps+appends; i++ {
		if _, err := f.Write(line(i)); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, ok, err := ing.IngestFile(ctx, path, false); err != nil || !ok {
			t.Fatal(ok, err)
		}
		times = append(times, time.Since(start))
	}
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
	database, dbPath, ing, _, projects, path, line, _ := measureSetup(t)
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
	if _, ok, err := freshIng.IngestFile(ctx, copyPath, false); err != nil || !ok {
		t.Fatal(ok, err)
	}
	got, want := measureRows(t, database), measureRows(t, fresh)
	t.Logf("final index equals a from-scratch ingest: %v (%d messages)", slices.Equal(got, want), len(got))
	if !slices.Equal(got, want) {
		t.Errorf("final index differs: %d rows, want %d", len(got), len(want))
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
	rows, err := database.Query(`SELECT seq || '|' || role || '|' || content FROM messages ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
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
