package search

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// Looking short words up has to find exactly what reading every message finds, in the same
// order, whatever the filters and however much of the index is built.
func TestShortWordsSameAsScan(t *testing.T) {
	d := testDB(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 6 {
		addSession(t, d, fmt.Sprint("s", i), fmt.Sprint("/p", i%2))
	}
	exec(`UPDATE sessions SET source = 'codex' WHERE uuid = 's5'`)
	addTarget(t, d, "s1", "tool", "Bash")
	addTarget(t, d, "s1", "command", "go test")
	addTarget(t, d, "s2", "file", "/p0/a.go")
	alphabet := []rune("遮蔽索引aAbB%_\\\"' \n。😀éÉK\u212a\ufffe\uffff")
	rnd := rand.New(rand.NewSource(1))
	text := func(n int) string {
		r := make([]rune, n)
		for i := range r {
			r[i] = alphabet[rnd.Intn(len(alphabet))]
		}
		return string(r)
	}
	roles := []string{"user", "assistant", "tool_use", "tool_result"}
	for i := range 300 {
		addMsg(t, d, fmt.Sprint("s", i%6), i, roles[rnd.Intn(4)], text(rnd.Intn(9)), int64(1000+i/3*3))
	}
	// Changed and deleted messages must not leave anything behind.
	for i := range 60 {
		exec(`UPDATE messages SET content = ? WHERE id = ?`, text(rnd.Intn(9)), 5+i*3)
	}
	exec(`DELETE FROM messages WHERE id % 11 = 0`)

	filters := []Options{{}, {IncludeToolOutput: true}, {Role: "tool_use"}, {Since: 1150}, {ProjectPrefix: "/p1"},
		{Touched: "/p0"}, {Tool: "Bash"}, {Ran: "go"}, {Source: "codex"}, {Source: "all", IncludeToolOutput: true}}
	var queries []Options
	for range 120 {
		o := filters[rnd.Intn(len(filters))]
		o.Query, o.Limit = text(1+rnd.Intn(2)), 1000
		if rnd.Intn(3) == 0 {
			o.Query += " " + text(1+rnd.Intn(2))
		}
		if long, short := partitionTerms(terms(o.Query)); len(long) == 0 && len(short) > 0 && strings.TrimSpace(o.Query) != "" {
			queries = append(queries, o)
		}
	}
	results := func() (out [][]Result, hits int) {
		for _, o := range queries {
			r, err := Search(context.Background(), d, o)
			if err != nil {
				t.Fatalf("%+v: %v", o, err)
			}
			for i := range r {
				r[i].Score = 0 // depends on the clock
			}
			out, hits = append(out, r), hits+len(r)
		}
		return out, hits
	}
	compare := func(state string, want [][]Result) {
		t.Helper()
		got, _ := results()
		for i := range want {
			if !reflect.DeepEqual(got[i], want[i]) {
				t.Fatalf("%s: %+v: got %d results, reading everything gives %d", state, queries[i], len(got[i]), len(want[i]))
			}
		}
	}
	// Without its tables, search reads every message, as it does on an older index. All
	// filters here leave few messages, so turn the way for those off until its turn.
	origFew := fewMessages
	t.Cleanup(func() { fewMessages = origFew })
	fewMessages = -1
	exec(`ALTER TABLE message_tails_state RENAME TO hidden`)
	want, hits := results()
	exec(`ALTER TABLE hidden RENAME TO message_tails_state`)
	if ready, err := shortWordIndex(context.Background(), d); err != nil || !ready {
		t.Fatalf("index not used: %v, %v", ready, err)
	}
	if hits < 500 {
		t.Fatalf("only %d hits: the comparison shows little", hits)
	}
	orig := maxPerMessage
	t.Cleanup(func() { maxPerMessage = orig })
	maxPerMessage = 1000
	compare("every word looked up", want)
	maxPerMessage = 0
	compare("every word too common", want)
	fewMessages = 1000
	compare("few messages left by a filter", want)
	fewMessages = 60
	compare("few messages left by some filters", want)
	fewMessages, maxPerMessage = -1, 1000
	exec(`DELETE FROM message_tails`)
	exec(`UPDATE message_tails_state SET missing_through = (SELECT MAX(id) FROM messages)`)
	compare("nothing built", want)
	exec(`INSERT INTO message_tails SELECT id, substr(content, -2) FROM messages WHERE id > 150`)
	exec(`UPDATE message_tails_state SET missing_through = 150`)
	compare("half built", want)
	if err := d.FillTails(context.Background(), 0, 0); err != nil {
		t.Fatal(err)
	}
	compare("filled", want)
}

// Ids of messages that pass the filters come from indexes. A set that reads the messages
// table instead takes many seconds on a large index, and searches that use one twice took
// minutes: SQLite did that by itself for a time limit joined with any other filter.
func TestFilterSetsDoNotReadMessages(t *testing.T) {
	d := testDB(t)
	all := Options{Role: "user", Since: 1, ProjectPrefix: "/p", Touched: "/p", Tool: "Bash", Ran: "go", Source: "codex"}
	for _, opt := range []Options{{Since: 1}, {ProjectPrefix: "/p"}, {Touched: "/p"}, {Tool: "Bash"}, {Ran: "go"},
		{Role: "user", Since: 1}, {Since: 1, ProjectPrefix: "/p", IncludeToolOutput: true}, all} {
		q, args := newestFirst(opt)
		rows, err := d.Query(`EXPLAIN QUERY PLAN `+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		var steps []string
		for rows.Next() {
			var id, parent, x int
			var detail string
			if err := rows.Scan(&id, &parent, &x, &detail); err != nil {
				t.Fatal(err)
			}
			steps = append(steps, detail)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		for _, s := range steps {
			if strings.HasPrefix(s, "SCAN messages") && !strings.Contains(s, "INDEX") || strings.HasPrefix(s, "SEARCH messages USING INTEGER PRIMARY KEY") {
				t.Errorf("%+v reads the messages table: %s\n%s", opt, s, strings.Join(steps, "\n"))
			}
		}
	}
}

func TestSmallSet(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s0", "/p0")
	addSession(t, d, "s1", "/p1")
	for i := range 20 {
		addMsg(t, d, "s0", i, "user", "x", int64(i))
	}
	for i := range 3 {
		addMsg(t, d, "s1", i, "user", "x", int64(100+i))
	}
	addTarget(t, d, "s0", "tool", "Bash")
	addTarget(t, d, "s1", "tool", "Read")
	for i := range 5 {
		addTarget(t, d, "s0", "file", fmt.Sprint("/x/", i))
	}
	orig := fewMessages
	t.Cleanup(func() { fewMessages = orig })
	fewMessages = 3
	for _, c := range []struct {
		opt  Options
		want bool
	}{
		{Options{}, false},
		{Options{Role: "user"}, false},
		{Options{Since: 100}, true},
		{Options{Since: 19}, false}, // one more than few
		{Options{ProjectPrefix: "/p1"}, true},
		{Options{ProjectPrefix: "/p"}, false},
		{Options{Tool: "Read"}, true},
		{Options{Tool: "Bash"}, false}, // one call, in a session of many messages
		{Options{Since: 1, Tool: "Read"}, true},
		{Options{Touched: "/x", Tool: "Read"}, true}, // the first has many calls, the second does not
	} {
		set, err := smallSet(context.Background(), d, c.opt)
		if err != nil || (set != nil) != c.want {
			t.Errorf("%+v: small set %v, %v; want one: %v", c.opt, set, err, c.want)
		}
	}
}

// The point of the index: a short word is found without reading the messages that lack it.
func TestShortWordReadsOnlyMatches(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s", "/p")
	for i := range 50 {
		addMsg(t, d, "s", i, "user", "nothing to see", int64(i))
	}
	addMsg(t, d, "s", 50, "user", "關於遮蔽規則", 50)
	addMsg(t, d, "s", 51, "user", "先做遮蔽", 51)
	q, args := shortWordIDs("遮蔽")
	var n int
	if err := d.QueryRow(`SELECT count(DISTINCT doc) FROM (`+q+`)`, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("%d messages to read, want the 2 that have the word", n)
	}
	rows, err := d.Query(`EXPLAIN QUERY PLAN `+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, x int
		var detail string
		if err := rows.Scan(&id, &parent, &x, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(detail, "SCAN messages") {
			t.Errorf("reads all messages: %s", detail)
		}
	}
}

// Listing every place a word occurs only pays when that is less than reading messages.
func TestWordToLookUp(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s", "/p")
	for i := range 20 {
		addMsg(t, d, "s", i, "user", strings.Repeat("banana ", 60)+strings.Repeat("規則", 300*(i%2)), int64(i))
	}
	for i := range 2000 {
		addMsg(t, d, "s", 20+i, "user", "先做遮蔽規則", int64(20+i))
	}
	orig := maxPerMessage
	t.Cleanup(func() { maxPerMessage = orig })
	for _, c := range []struct {
		limit  int
		query  string
		want   string
		common bool
	}{
		{8, "遮蔽", "遮蔽", false},
		{8, "規則 遮蔽", "遮蔽", false}, // the rarer one
		{8, "é \uffff", "", false},
		{8, "é 遮蔽", "遮蔽", false},
		// 遮蔽 is once in nearly every message, 規則 more than once on average
		{1, "遮蔽", "遮蔽", false},
		{1, "規則", "", true},
		{1, "規則 遮蔽", "遮蔽", false},
		{1, "規則 é", "", false}, // é may be rare: do not count on finding enough soon
	} {
		maxPerMessage = c.limit
		got, common, err := wordToLookUp(context.Background(), d, terms(c.query))
		if err != nil || got != c.want || common != c.common {
			t.Errorf("%q, limit %d: looked up %q, common %v, %v; want %q, %v", c.query, c.limit, got, common, err, c.want, c.common)
		}
	}
}

// Every word adds to the depth of the statement, which SQLite limits.
func TestManyShortWords(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s", "/p")
	var words []string
	for i := range 900 {
		words = append(words, string(rune(0x4e00+i)))
	}
	addMsg(t, d, "s", 0, "user", strings.Join(words, ""), 1)
	res, err := Search(context.Background(), d, Options{Query: strings.Join(words, " "), Limit: 5})
	if err != nil || len(res) != 1 {
		t.Errorf("got %d results, %v; want 1", len(res), err)
	}
}

// Text that is not valid UTF-8 is found whenever LIKE finds it, whatever SQLite reads the
// bytes as. A stray continuation byte even changes the character before it.
func TestShortWordBeforeInvalidBytes(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s", "/p")
	for i, tail := range []string{"\xf0\x9f\x98\x80\x80 end", "\xff\xff end", "\x80 end", "\xf7\xbf\xbf\xbf end", "\xc3 end", "\xe9\x81 end"} {
		addMsg(t, d, "s", i, "user", "遮蔽"+tail, int64(i))
	}
	var want int
	if err := d.QueryRow(`SELECT count(*) FROM messages WHERE content LIKE '%遮蔽%'`).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if want != 5 {
		t.Fatalf("LIKE finds %d, want 5", want)
	}
	res, err := Search(context.Background(), d, Options{Query: "遮蔽", Limit: 10})
	if err != nil || len(res) != want {
		t.Errorf("found %d of %d, %v", len(res), want, err)
	}
}
