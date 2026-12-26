package ingest_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/doctor"
)

// The measurement behind tasks.md 7.4, recorded in the change directory:
//
//	CLIO_MEASURE=1 go test -count=1 -timeout 60m -run TestMeasureAntigravityAppend -v ./internal/ingest/
func TestMeasureAntigravityAppend(t *testing.T) {
	if os.Getenv("CLIO_MEASURE") == "" {
		t.Skip("set CLIO_MEASURE=1 to measure")
	}
	const steps, appends, textBytes = 5000, 200, 1000
	database, dbPath, ing, root, projects := agyExternalSetup(t)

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
	line := func(i int) []byte {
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

	path := filepath.Join(root, "conv", ".system_generated", "logs", "transcript_full.jsonl")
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
	ctx := context.Background()
	start := time.Now()
	if _, ok, err := ing.IngestFile(ctx, path, false); err != nil || !ok {
		t.Fatal(ok, err)
	}
	first := time.Since(start)

	bloat := func() string {
		for _, r := range doctor.Run(database, projects, dbPath) {
			if r.Name == "fts bloat" {
				return fmt.Sprintf("ok=%v %s", r.OK, r.Detail)
			}
		}
		return "no fts bloat result"
	}
	t.Logf("transcript %d steps, %.1f MB; first ingest %v; %s", steps, float64(len(transcript))/(1<<20), first, bloat())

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
		t.Logf("messages %d; index %.0f MB, wal %.0f MB; %s", messages, float64(main.Size())/(1<<20), float64(wal.Size())/(1<<20), bloat())
	}
}
