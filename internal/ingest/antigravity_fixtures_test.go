package ingest

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/registry"
)

// The fixtures are cleaned copies of transcripts captured from agy 1.6.4 (macOS
// arm64): home directory and user name replaced by "dev", response_id values made
// up, the middle of long outputs cut, and the chunks of the multi-chunk
// conversation re-sliced from the shortened file.
const (
	agyFixtureRoot     = "testdata/antigravity"
	agyFixtureBrain    = agyFixtureRoot + "/brain"
	agyContinuedConv   = "5a7b4999-faf8-46a3-979d-94c50faeb582"
	agyMultiChunkConv  = "04458ac0-ea70-4cf4-97bb-df1cdbfecfa1"
	agyInteractiveConv = "a98d8632-cb53-4da0-a69d-163429c4d5a4"
)

// agyFixtureConvs lists every captured conversation and the shape it stands for.
var agyFixtureConvs = map[string]string{
	"3aa3a3ef-9a2b-42f0-9340-42b33d90cfe1": "one turn",
	"e18d3964-5a63-44c8-8076-3316a2ff18c7": "continued, with an ERROR step",
	agyContinuedConv:                       "continued, parallel calls",
	"a3cc19a0-bb0e-4413-8b8e-cad9d08bdf37": "successful command",
	"a70993e1-a7ee-4d56-870f-4426d4640059": "long output shortened by agy",
	"cc77c385-cd6c-4bf8-a80e-1874d1cc9f85": "failed command",
	"3ea644d0-c636-43df-846f-eee46c4b27f6": "background command and its report",
	agyInteractiveConv:                     "interactive, four turns",
	"adb32913-130e-420c-accb-1d10e4799d38": "canceled step",
	"ca1373b0-9fc8-4776-b829-a02ebcb8a3d5": "MCP call",
	agyMultiChunkConv:                      "several chunk files",
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func assertJSONLines(t *testing.T, name string, b []byte) {
	t.Helper()
	if !bytes.HasSuffix(b, []byte("\n")) {
		// agy ends every transcript with a newline.
		t.Errorf("%s does not end in a newline", name)
	}
	for i, l := range bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n")) {
		if !json.Valid(l) {
			t.Errorf("%s line %d is not JSON", name, i+1)
		}
	}
}

var homeDirRE = regexp.MustCompile(`/Users/([^/"'\\\s:]*)`)

// The repository is public: no fixture may carry a real home directory.
func TestAntigravityFixturesHoldNoHomeDirectory(t *testing.T) {
	files := 0
	err := filepath.WalkDir(agyFixtureRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		// Chunks are byte slices, so a path may be cut in two; their
		// concatenation is compared with the main file below.
		for _, m := range homeDirRE.FindAllSubmatch(readFixture(t, path), -1) {
			if string(m[1]) != "dev" {
				t.Errorf("%s holds /Users/ followed by something other than dev", path)
				break
			}
		}
		if filepath.Ext(path) == ".db" {
			t.Errorf("%s: the captured database must not be committed", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("no fixtures found")
	}
}

func TestAntigravityFixtureLayout(t *testing.T) {
	var got []string
	entries, err := os.ReadDir(agyFixtureBrain)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if len(got) != len(agyFixtureConvs) {
		t.Fatalf("fixture conversations = %v, want %d", got, len(agyFixtureConvs))
	}
	for _, conv := range got {
		if agyFixtureConvs[conv] == "" {
			t.Errorf("unlisted fixture conversation %s", conv)
		}
		logs := filepath.Join(agyFixtureBrain, conv, ".system_generated", "logs")
		if !registry.IsAntigravityTranscript(agyFixtureBrain, filepath.Join(logs, "transcript_full.jsonl")) {
			t.Errorf("%s: transcript_full.jsonl is not where agy puts it", conv)
		}
		for _, name := range []string{"transcript_full", "transcript"} {
			main := readFixture(t, filepath.Join(logs, name+".jsonl"))
			assertJSONLines(t, conv+"/"+name, main)
			chunks, err := filepath.Glob(filepath.Join(logs, "chunks", name, "*.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			if len(chunks) == 0 {
				continue
			}
			slices.Sort(chunks)
			var joined []byte
			for i, c := range chunks {
				b := readFixture(t, c)
				joined = append(joined, b...)
				if i < len(chunks)-1 && bytes.HasSuffix(b, []byte("\n")) {
					t.Errorf("%s is cut on a line boundary; agy cuts at a fixed size", c)
				}
			}
			if !bytes.Equal(joined, main) {
				t.Errorf("%s: joined %s chunks differ from the main file", conv, name)
			}
		}
	}
	chunks, err := filepath.Glob(filepath.Join(agyFixtureBrain, agyMultiChunkConv, ".system_generated", "logs", "chunks", "transcript_full", "*.jsonl"))
	if err != nil || len(chunks) < 3 {
		t.Errorf("multi-chunk fixture has %d chunks (err %v), want at least 3", len(chunks), err)
	}
}

// The copy taken before --continue is an exact prefix of the file afterwards.
func TestAntigravityContinueSnapshotIsPrefix(t *testing.T) {
	before := readFixture(t, filepath.Join(agyFixtureRoot, "snapshots", agyContinuedConv, "transcript_full.before-continue.jsonl"))
	after := readFixture(t, filepath.Join(agyFixtureBrain, agyContinuedConv, ".system_generated", "logs", "transcript_full.jsonl"))
	assertJSONLines(t, "snapshot", before)
	if len(before) >= len(after) || !bytes.HasPrefix(after, before) {
		t.Errorf("snapshot (%d bytes) is not a proper prefix of the transcript (%d bytes)", len(before), len(after))
	}
}

// agySummariesSchema is the table agy 1.6.4 creates (indexes omitted). The captured
// database is not committed: its raw_summary blob repeats the path and the prompt.
const agySummariesSchema = "CREATE TABLE `conversation_summaries` (`conversation_id` text,`title` text NOT NULL DEFAULT \"\"," +
	"`preview` text NOT NULL DEFAULT \"\",`step_count` integer NOT NULL DEFAULT 0,`last_modified_time` datetime NOT NULL," +
	"`workspace_uris` text NOT NULL,`status` text NOT NULL DEFAULT \"\",`source` text NOT NULL DEFAULT \"\"," +
	"`project_id` text NOT NULL DEFAULT \"\",`agent_name` text NOT NULL DEFAULT \"\"," +
	"`parent_conversation_id` text NOT NULL DEFAULT \"\",`nesting_depth` integer NOT NULL DEFAULT 0," +
	"`battle_id` text NOT NULL DEFAULT \"\",`winning_conversation_id` text NOT NULL DEFAULT \"\"," +
	"`not_fully_idle` numeric NOT NULL DEFAULT false,`killed` numeric NOT NULL DEFAULT false," +
	"`last_user_input_time` datetime NOT NULL,`last_user_input_step_index` integer NOT NULL DEFAULT -1," +
	"`app_data_dir` text NOT NULL DEFAULT \"\",`raw_summary` blob,`group_id` text NOT NULL DEFAULT \"\"," +
	"`non_top_level` numeric NOT NULL DEFAULT false,`pinned` numeric NOT NULL DEFAULT false," +
	"`coordinator` numeric NOT NULL DEFAULT false,`has_waiting_steps` numeric NOT NULL DEFAULT false," +
	"`spawner_conversation_id` text NOT NULL DEFAULT \"\",PRIMARY KEY (`conversation_id`))"

// newAgySummariesDB builds conversation_summaries.db in dir, in WAL mode as agy
// leaves it, with one row per fixture conversation, and returns its path. Titles
// are empty except for the interactive conversations, as observed.
func newAgySummariesDB(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "conversation_summaries.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{`PRAGMA journal_mode=WAL`, agySummariesSchema} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for conv, shape := range agyFixtureConvs {
		title := ""
		if conv == agyInteractiveConv || strings.HasPrefix(conv, "adb32913") {
			title = "Fixture title: " + shape
		}
		if _, err := db.Exec(`INSERT INTO conversation_summaries
			(conversation_id, title, preview, last_modified_time, workspace_uris, last_user_input_time, non_top_level)
			VALUES (?, ?, ?, '2026-12-26 08:00:00', '["file:///Users/dev/Projects/agy-test"]', '2026-12-26 08:00:00', 1)`,
			conv, title, title); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestAntigravitySummariesDBHelper(t *testing.T) {
	db, err := sql.Open("sqlite", newAgySummariesDB(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var rows int
	var uris string
	if err := db.QueryRow(`SELECT count(*), min(workspace_uris) FROM conversation_summaries`).Scan(&rows, &uris); err != nil {
		t.Fatal(err)
	}
	if rows != len(agyFixtureConvs) || uris != `["file:///Users/dev/Projects/agy-test"]` {
		t.Errorf("rows=%d uris=%q", rows, uris)
	}
}
