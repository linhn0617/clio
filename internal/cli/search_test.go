package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/search"
)

func TestPrintSearchResultsRelaxed(t *testing.T) {
	results := []search.Result{{SessionUUID: "s1", Seq: 7, Role: "user", Snippet: "walrus"}}

	var out, errOut strings.Builder
	if err := printSearchResults(&out, &errOut, results, nil, true, false, false); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "no message contains all the terms") || !strings.Contains(out.String(), "walrus") {
		t.Fatalf("text output: %q", out.String())
	}

	// --json stays a bare array on stdout; the notice goes to stderr.
	out.Reset()
	errOut.Reset()
	if err := printSearchResults(&out, &errOut, results, nil, true, false, true); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out.String()), &rows); err != nil || len(rows) != 1 || rows[0]["Seq"] != float64(7) {
		t.Fatalf("json output: %v %q", err, out.String())
	}
	if !strings.Contains(errOut.String(), "partial matches") {
		t.Fatalf("stderr: %q", errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if err := printSearchResults(&out, &errOut, results, nil, false, false, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "partial matches") || errOut.Len() != 0 {
		t.Fatalf("unmarked output: %q %q", out.String(), errOut.String())
	}
}

// The cap notice reaches the reader, with or without results, and only when the
// short-term scan was cut.
func TestSearchCappedNotice(t *testing.T) {
	seed := func(d *db.DB) {
		addAskSession(t, d, "s1", "/p")
		addAskMsg(t, d, "s1", 0, "user", "walrus")
		// More than the short-term scan reads (5,000).
		if _, err := d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 5000)
			INSERT INTO messages(session_uuid, seq, ts, role, content, raw_json)
			SELECT 's1', i, ?, 'user', 'filler', '{}' FROM n`, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) string {
		return string(runSeededCapturingStdout(t, newSearchCmd(), seed, args...))
	}
	if out := run("庫房 OR 冰箱"); !strings.Contains(out, "may be incomplete") || !strings.Contains(out, "no results") {
		t.Fatalf("capped, no hits: %q", out)
	}
	if out := run("walrus zebra 冰"); !strings.Contains(out, "partial matches") || !strings.Contains(out, "may be incomplete") {
		t.Fatalf("relaxed and capped: %q", out)
	}
	if out := run("walrus OR zebra"); strings.Contains(out, "may be incomplete") {
		t.Fatalf("no short scan: %q", out)
	}

	var out, errOut strings.Builder
	if err := printSearchResults(&out, &errOut, []search.Result{{SessionUUID: "s1"}}, nil, false, true, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "may be incomplete") || !strings.Contains(errOut.String(), "may be incomplete") {
		t.Fatalf("--json: stdout %q stderr %q", out.String(), errOut.String())
	}
}
