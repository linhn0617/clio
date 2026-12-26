package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
)

// Every filter must still apply on the any-term path, for index hits (long
// terms) and substring hits (short terms) alike.
func TestSearchAnyTermFilters(t *testing.T) {
	d := testDB(t)
	now := time.Now().Unix()
	old := now - 200*86400
	addSession(t, d, "s1", "/p")
	addSession(t, d, "s2", "/other")
	if _, err := d.Exec(`INSERT INTO sessions(uuid, project_path, source_file, turn_count, source) VALUES ('cx','/p','cx.jsonl',0,'codex')`); err != nil {
		t.Fatal(err)
	}
	text := "walrus 庫房"
	addMsg(t, d, "s1", 0, "user", text, now)
	addMsg(t, d, "s1", 1, "assistant", text, now)
	addMsg(t, d, "s1", 2, "user", text, old)
	addMsg(t, d, "s1", 3, "tool", text, now)
	addMsg(t, d, "s2", 0, "user", text, now)
	addMsg(t, d, "cx", 0, "user", text, now)
	addTarget(t, d, "s2", "file", "/other/main.go")
	addTarget(t, d, "s2", "tool", "Bash")
	addTarget(t, d, "s2", "command", "go test ./...")

	all := []string{"s1:0", "s1:1", "s1:2", "s2:0"}
	cases := []struct {
		name string
		opt  Options
		want []string
	}{
		{"default", Options{}, all},
		{"role", Options{Role: "assistant"}, []string{"s1:1"}},
		{"role tool", Options{Role: "tool"}, []string{"s1:3"}},
		{"tool output", Options{IncludeToolOutput: true}, []string{"s1:0", "s1:1", "s1:2", "s1:3", "s2:0"}},
		{"since", Options{Since: now - 86400}, []string{"s1:0", "s1:1", "s2:0"}},
		{"project", Options{ProjectPrefix: "/other"}, []string{"s2:0"}},
		{"touched", Options{Touched: "/other/"}, []string{"s2:0"}},
		{"tool", Options{Tool: "Bash"}, []string{"s2:0"}},
		{"ran", Options{Ran: "go test"}, []string{"s2:0"}},
		{"source codex", Options{Source: "codex"}, []string{"cx:0"}},
		{"source all", Options{Source: "all"}, []string{"cx:0", "s1:0", "s1:1", "s1:2", "s2:0"}},
		{"combined", Options{Role: "user", Since: now - 86400, ProjectPrefix: "/p", Source: "all"}, []string{"cx:0", "s1:0"}},
	}
	paths := map[string]string{"index": "walrus OR zebra", "substring": "庫房 OR 冰箱"}
	for path, q := range paths {
		for _, c := range cases {
			t.Run(path+"/"+c.name, func(t *testing.T) {
				c.opt.Query = q
				res, err := Search(context.Background(), d, c.opt)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, r := range res {
					got = append(got, fmt.Sprintf("%s:%d", r.SessionUUID, r.Seq))
				}
				sort.Strings(got)
				if !reflect.DeepEqual(got, c.want) {
					t.Fatalf("got %v want %v", got, c.want)
				}
			})
		}
	}
}

// A message with more of the terms outranks many more recent ones with fewer,
// even when the matches far exceed the candidate set that gets counted.
func TestSearchAnyTermCoverageBeyondCandidates(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	now := time.Now().Unix()
	addMsg(t, d, "s1", 0, "user", "walrus and pelican in a long message about many other unrelated things entirely", now-400*86400)
	if _, err := d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO messages(session_uuid, seq, ts, role, content, raw_json)
		SELECT 's1', i, ?, 'user', CASE WHEN i % 2 = 0 THEN 'walrus walrus walrus' ELSE 'pelican pelican' END, '{}' FROM n`,
		3*anyCandidates, now); err != nil {
		t.Fatal(err)
	}
	res, relaxed, _, err := SearchRelaxed(context.Background(), d, Options{Query: "walrus pelican zebra", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !relaxed || len(res) != 1 || res[0].Seq != 0 {
		t.Fatalf("relaxed=%v res=%+v", relaxed, res)
	}
}

func TestSearchAnyTermCap(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	addMsg(t, d, "s1", 0, "user", "walrus qz", time.Now().Unix())
	run := func(terms []string) int {
		res, err := Search(context.Background(), d, Options{Query: strings.Join(terms, " OR ")})
		if err != nil {
			t.Fatal(err)
		}
		return len(res)
	}
	filler := func(format string, n int) (out []string) {
		for i := range n {
			out = append(out, fmt.Sprintf(format, i))
		}
		return out
	}
	long, short := filler("zebra%d", MaxLongTerms), filler("%02d", MaxShortTerms)
	// Terms past a tier's cap are dropped; the other tier keeps its own budget.
	if n := run(append(long, "walrus")); n != 0 {
		t.Fatalf("long term past the cap matched: %d", n)
	}
	if n := run(append(short, "qz")); n != 0 {
		t.Fatalf("short term past the cap matched: %d", n)
	}
	if n := run(append(long, "qz")); n != 1 {
		t.Fatalf("short tier starved by long terms: %d", n)
	}
	// Well past SQLite's expression depth limit, which the cap keeps us under.
	if n := run(append([]string{"walrus"}, filler("zebra%d", 2000)...)); n != 1 {
		t.Fatalf("huge query: %d", n)
	}
}

// A failing fallback leaves the strict (empty) answer standing.
func TestSearchRelaxedFallbackError(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	addMsg(t, d, "s1", 0, "user", "walrus", time.Now().Unix())
	orig := fallbackSearch
	t.Cleanup(func() { fallbackSearch = orig })
	fallbackSearch = func(context.Context, *db.DB, Options, []string) ([]Result, bool, error) {
		return nil, false, errors.New("boom")
	}
	res, relaxed, _, err := SearchRelaxed(context.Background(), d, Options{Query: "walrus zebra"})
	if err != nil || relaxed || len(res) != 0 {
		t.Fatalf("res=%v relaxed=%v err=%v", res, relaxed, err)
	}
}

func lowerShortScan(t *testing.T, n int) {
	orig := recentShortScan
	t.Cleanup(func() { recentShortScan = orig })
	recentShortScan = n
}

// The short-term scan keeps the newest messages by timestamp, whatever order a
// reindex wrote them in; untimestamped ones come last.
func TestSearchShortScanNewestByTime(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	now := time.Now().Unix()
	addMsg(t, d, "s1", 0, "user", "庫房", now)
	addMsg(t, d, "s1", 1, "user", "庫房", now-10)
	addMsg(t, d, "s1", 2, "user", "庫房", now-1000)
	if _, err := d.Exec(`INSERT INTO messages(session_uuid, seq, ts, role, content, raw_json) VALUES ('s1',3,NULL,'user','庫房','{}')`); err != nil {
		t.Fatal(err)
	}
	for scan, want := range map[int][]int{2: {0, 1}, 3: {0, 1, 2}} {
		lowerShortScan(t, scan)
		res, err := Search(context.Background(), d, Options{Query: "庫房 OR 冰箱"})
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		for _, r := range res {
			got = append(got, r.Seq)
		}
		sort.Ints(got)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("scan %d: got seq %v want %v", scan, got, want)
		}
	}
}

// capped is reported exactly when a short-term scan left messages unread.
func TestSearchRelaxedCapped(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	addSession(t, d, "s2", "/other")
	now := time.Now().Unix()
	addMsg(t, d, "s1", 0, "user", "walrus 庫房", now-100)
	addMsg(t, d, "s1", 1, "user", "filler", now-10)
	addMsg(t, d, "s2", 0, "user", "filler", now)
	for _, c := range []struct {
		name            string
		scan            int
		opt             Options
		relaxed, capped bool
		results         int
	}{
		{"OR, older unread", 2, Options{Query: "庫房 OR 冰箱"}, false, true, 0},
		{"OR, all read", 3, Options{Query: "庫房 OR 冰箱"}, false, false, 1},
		{"OR, long terms only", 2, Options{Query: "walrus OR zebra"}, false, false, 1},
		{"filters narrow the scan", 2, Options{Query: "庫房 OR 冰箱", ProjectPrefix: "/p"}, false, false, 1},
		{"fallback and capped", 2, Options{Query: "walrus zebra 冰"}, true, true, 1},
		{"strict hit", 2, Options{Query: "filler"}, false, false, 2},
	} {
		lowerShortScan(t, c.scan)
		res, relaxed, capped, err := SearchRelaxed(context.Background(), d, c.opt)
		if err != nil || relaxed != c.relaxed || capped != c.capped || len(res) != c.results {
			t.Errorf("%s: relaxed=%v capped=%v results=%d err=%v", c.name, relaxed, capped, len(res), err)
		}
	}
}

// A large --limit must not turn the candidate ids into more bound variables
// than SQLite accepts (32766): the query has to answer, not fail.
func TestSearchAnyTermLargeLimit(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	if _, err := d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 40000)
		INSERT INTO messages(session_uuid, seq, ts, role, content, raw_json)
		SELECT 's1', i, ?, 'user', 'walrus zebra qz ' || i, '{}' FROM n`, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"walrus OR zebra", "walrus OR qz", "qz OR zz"} {
		res, err := Search(context.Background(), d, Options{Query: q, Limit: 5000})
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		if len(res) == 0 {
			t.Fatalf("%q: no results", q)
		}
	}
}
