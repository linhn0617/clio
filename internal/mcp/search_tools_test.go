package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/db"
)

func seedSearchTools(t *testing.T) *db.DB {
	t.Helper()
	d := testDB(t)
	addSession(t, d, "sess-aaaa", "/p")
	addMsg(t, d, "sess-aaaa", 0, "user", "nothing here")
	addMsg(t, d, "sess-aaaa", 7, "user", "walrus meets pelican")
	return d
}

func TestHandleSearchRelaxed(t *testing.T) {
	d := seedSearchTools(t)
	m := resultJSON(t, call(t, handleSearch(d, nil), map[string]any{"query": "walrus zebra"}))
	note, _ := m["note"].(string)
	if m["count"] != float64(1) || m["relaxed"] != true || !strings.Contains(note, "partial matches") {
		t.Fatalf("got %v", m)
	}
	for _, q := range []string{"walrus pelican", "walrus OR zebra", "zebra giraffe", "zebra"} {
		m := resultJSON(t, call(t, handleSearch(d, nil), map[string]any{"query": q}))
		if _, ok := m["relaxed"]; ok {
			t.Fatalf("%q: unexpected relaxed marker: %v", q, m)
		}
		if _, ok := m["note"]; ok {
			t.Fatalf("%q: unexpected note: %v", q, m)
		}
	}
}

func TestHandleSearchRelaxedMarkerSurvivesBudget(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	for i := range 50 {
		addMsg(t, d, "s1", i, "user", "needlehaystack "+strings.Repeat("filler ", 40))
	}
	r := call(t, handleSearch(d, nil), map[string]any{"query": "needlehaystack zebra", "limit": 50, "max_chars": 4000})
	m := wantTruncated(t, r, 4000)
	note, _ := m["note"].(string)
	if m["relaxed"] != true || !strings.HasSuffix(note, "first") {
		t.Fatalf("marker lost or cut: %v %q", m["relaxed"], note)
	}
}

func TestHandleSearchHitSeqFeedsReadSession(t *testing.T) {
	d := seedSearchTools(t)
	m := resultJSON(t, call(t, handleSearch(d, nil), map[string]any{"query": "walrus"}))
	hit := m["results"].([]any)[0].(map[string]any)
	if hit["seq"] != float64(7) {
		t.Fatalf("seq=%v want 7: %v", hit["seq"], hit)
	}
}

// Goes through the server so a library-level required-argument check would show.
func callTool(t *testing.T, d *db.DB, name string, args map[string]any) (string, bool) {
	t.Helper()
	req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args}})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := json.Marshal(NewServer(d, "test", nil).HandleMessage(context.Background(), req))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Result *struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(resp, &out); err != nil || out.Result == nil || len(out.Result.Content) == 0 {
		t.Fatalf("bad response %s: %v", resp, err)
	}
	return out.Result.Content[0].Text, out.Result.IsError
}

func TestReadSessionIDAliases(t *testing.T) {
	d := seedSearchTools(t)
	addSession(t, d, "sess-bbbb", "/p")
	for _, args := range []map[string]any{
		{"uuid": "sess-aaaa"},
		{"session_uuid": "sess-aaaa"},
		{"session_id": "sess-aaaa"},
		{"uuid": "sess-aaaa", "session_uuid": "sess-aaaa"},
		{"uuid": "", "session_id": "sess-aaaa"},
	} {
		text, isErr := callTool(t, d, "read_session", args)
		if isErr || !strings.Contains(text, "walrus meets pelican") {
			t.Fatalf("%v: error=%v %s", args, isErr, text)
		}
	}
	text, isErr := callTool(t, d, "read_session", map[string]any{"uuid": "sess-aaaa", "session_id": "sess-bbbb"})
	if !isErr || !strings.Contains(text, "uuid") || !strings.Contains(text, "session_id") || !strings.Contains(text, "different") {
		t.Fatalf("conflict: error=%v %s", isErr, text)
	}
	text, isErr = callTool(t, d, "read_session", map[string]any{"id": "sess-aaaa"})
	if !isErr || !strings.Contains(text, `"uuid"`) {
		t.Fatalf("missing: error=%v %s", isErr, text)
	}
}
