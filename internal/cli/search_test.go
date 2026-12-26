package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/search"
)

func TestPrintSearchResultsRelaxed(t *testing.T) {
	results := []search.Result{{SessionUUID: "s1", Seq: 7, Role: "user", Snippet: "walrus"}}

	var out, errOut strings.Builder
	if err := printSearchResults(&out, &errOut, results, true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "no message contains all the terms") || !strings.Contains(out.String(), "walrus") {
		t.Fatalf("text output: %q", out.String())
	}

	// --json stays a bare array on stdout; the notice goes to stderr.
	out.Reset()
	errOut.Reset()
	if err := printSearchResults(&out, &errOut, results, true, true); err != nil {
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
	if err := printSearchResults(&out, &errOut, results, false, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "partial matches") || errOut.Len() != 0 {
		t.Fatalf("unmarked output: %q %q", out.String(), errOut.String())
	}
}
