package search

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/db"
)

func seedFallback(t *testing.T) (context.Context, Options, func(q string) ([]string, bool)) {
	t.Helper()
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	now := time.Now().Unix()
	old := now - 200*86400
	// seq 0 is old but hits two terms; seq 1 is new and hits one.
	addMsg(t, d, "s1", 0, "user", "walrus meets pelican", old)
	addMsg(t, d, "s1", 1, "user", "walrus walrus walrus", now)
	addMsg(t, d, "s1", 2, "user", "資料 庫房 quokka", now)
	addMsg(t, d, "s1", 3, "assistant", "narwhal alone", now)
	addMsg(t, d, "s1", 4, "assistant", "後端的連線池耗盡了，調高上限", old)
	addMsg(t, d, "s1", 5, "user", "連線池是什麼", now)
	addMsg(t, d, "s1", 6, "user", "讀到第3章", now)
	ctx := context.Background()
	run := func(q string) ([]string, bool) {
		t.Helper()
		res, relaxed, _, err := SearchRelaxed(ctx, d, Options{Query: q})
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		out := []string{}
		for _, r := range res {
			out = append(out, fmt.Sprint(r.Seq))
		}
		return out, relaxed
	}
	return ctx, Options{}, run
}

func TestSearchRelaxed(t *testing.T) {
	_, _, run := seedFallback(t)
	cases := []struct {
		name, query string
		want        []string
		relaxed     bool
	}{
		{"strict hit stays strict", "walrus pelican", []string{"0"}, false},
		{"more distinct terms first", "walrus pelican zebra", []string{"0", "1"}, true},
		{"repeated term counts once", "walrus WALRUS pelican zebra", []string{"0", "1"}, true},
		{"single term never relaxes", "zebra", []string{}, false},
		{"one distinct term never relaxes", "zebra zebra", []string{}, false},
		{"nothing matches even relaxed", "zebra giraffe", []string{}, false},
		{"all short terms", "資料 冰箱", []string{"2"}, true},
		{"mixed long and short", "narwhal 庫房 quokka", []string{"2", "3"}, true},
		{"quoted phrase is one term", `"walrus meets" "pelican walrus"`, []string{"0"}, true},
		{"quoted phrase is not split", `"pelican walrus" zebra`, []string{}, false},
		{"Chinese sentence", "上次連線池耗盡怎麼處理", []string{"4", "5"}, true},
		{"Chinese sentence that matches as typed", "連線池耗盡了", []string{"4"}, false},
		{"Chinese sentence among other words", "zebra 連線池耗盡怎麼處理", []string{"4", "5"}, true},
		{"Chinese joined to a Latin word", "為什麼narwhal不見了", []string{"3"}, true},
		{"quoted Chinese is not split", `"上次連線池耗盡怎麼處理"`, []string{}, false},
		{"word and a lone particle", "narwhal 嗎？", []string{"3"}, true},
		{"punctuation after the only word", "連線池？", []string{"5", "4"}, true},
		{"short mixed word", "zebra 第3章", []string{"6"}, true},
		{"a matching word keeps the sentence whole", "narwhal 上次連線池耗盡怎麼處理", []string{"3"}, true},
		{"three characters are not split", "連線庫", []string{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, relaxed := run(c.query)
			if !reflect.DeepEqual(got, c.want) || relaxed != c.relaxed {
				t.Fatalf("%q: got %v relaxed=%v, want %v relaxed=%v", c.query, got, relaxed, c.want, c.relaxed)
			}
		})
	}
}

func TestSearchOrOperator(t *testing.T) {
	_, _, run := seedFallback(t)
	cases := []struct {
		name, query string
		want        []string
		relaxed     bool
	}{
		{"basic", "pelican OR narwhal", []string{"3", "0"}, false},
		{"more distinct terms first", "walrus OR pelican", []string{"0", "1"}, false},
		{"one OR makes the whole query any-term", "walrus OR pelican zebra", []string{"0", "1"}, false},
		{"leading", "OR narwhal", []string{"3"}, false},
		{"trailing", "narwhal OR", []string{"3"}, false},
		{"doubled", "narwhal OR OR pelican", []string{"3", "0"}, false},
		{"only OR", "OR", []string{}, false},
		{"only ORs", "OR OR", []string{}, false},
		{"with quoted phrase", `"walrus meets" OR narwhal`, []string{"3", "0"}, false},
		{"short terms", "資料 OR 冰箱", []string{"2"}, false},
		// Not operators: these are two-word queries that only match after relaxing.
		{"lowercase is a word", "narwhal or", []string{"3"}, true},
		{"quoted OR is a word", `narwhal "OR"`, []string{"3"}, true},
		{"AND stays a word", "narwhal AND", []string{"3"}, true},
		{"NOT stays a word", "narwhal NOT", []string{"3"}, true},
		{"OR inside phrase", `"pelican OR narwhal"`, []string{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, relaxed := run(c.query)
			if !reflect.DeepEqual(got, c.want) || relaxed != c.relaxed {
				t.Fatalf("%q: got %v relaxed=%v, want %v relaxed=%v", c.query, got, relaxed, c.want, c.relaxed)
			}
		})
	}
}

// The fallback must not change anything about a query that already matches.
func TestSearchRelaxedMatchesSearchWhenStrictHits(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	addMsg(t, d, "s1", 0, "user", "walrus meets pelican", time.Now().Unix())
	addMsg(t, d, "s1", 1, "user", "walrus only", time.Now().Unix())
	strict, err := Search(context.Background(), d, Options{Query: "walrus pelican"})
	if err != nil {
		t.Fatal(err)
	}
	res, relaxed, _, err := SearchRelaxed(context.Background(), d, Options{Query: "walrus pelican"})
	if err != nil {
		t.Fatal(err)
	}
	if relaxed || len(res) != 1 || len(strict) != 1 {
		t.Fatalf("relaxed=%v res=%d strict=%d", relaxed, len(res), len(strict))
	}
	res[0].Score, strict[0].Score = 0, 0 // recency is computed against the clock
	if !reflect.DeepEqual(res, strict) {
		t.Fatalf("got %+v want %+v", res, strict)
	}
}

// The limit applies after ranking by matched terms.
func TestSearchRelaxedLimitKeepsBestCoverage(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	now := time.Now().Unix()
	for i := range 30 {
		addMsg(t, d, "s1", i, "user", "walrus walrus walrus", now)
	}
	addMsg(t, d, "s1", 30, "user", "walrus and pelican in a long message about many other unrelated things entirely", now-400*86400)
	res, relaxed, _, err := SearchRelaxed(context.Background(), d, Options{Query: "walrus pelican zebra", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !relaxed || len(res) != 1 || res[0].Seq != 30 {
		t.Fatalf("relaxed=%v res=%+v", relaxed, res)
	}
}

// A word typed with punctuation must be looked up in every message, not only the recent ones.
func TestSearchRelaxedOldMessages(t *testing.T) {
	d := testDB(t)
	addSession(t, d, "s1", "/p")
	now := time.Now().Unix()
	addMsg(t, d, "s1", 0, "user", "部署完成，用戶ID已更新", now-1000)
	for i := 1; i <= 5; i++ {
		addMsg(t, d, "s1", i, "user", "unrelated", now)
	}
	lowerShortScan(t, 2)
	for _, q := range []string{"部署？", "zebra 用戶ID", "zebra 部署？"} {
		res, relaxed, _, err := SearchRelaxed(context.Background(), d, Options{Query: q})
		if err != nil || !relaxed || len(res) != 1 || res[0].Seq != 0 {
			t.Errorf("%q: res=%v relaxed=%v err=%v", q, res, relaxed, err)
		}
	}
}

// Words that are not split must not be searched a second time.
func TestSearchRelaxedNoRepeat(t *testing.T) {
	d := testDB(t)
	calls := 0
	orig := fallbackSearch
	t.Cleanup(func() { fallbackSearch = orig })
	fallbackSearch = func(context.Context, *db.DB, Options, []string) ([]Result, bool, error) {
		calls++
		return nil, false, nil
	}
	for q, want := range map[string]int{"資料 冰箱": 1, "資料 連線池耗盡": 2, "連線池": 0} {
		calls = 0
		if _, _, _, err := SearchRelaxed(context.Background(), d, Options{Query: q}); err != nil || calls != want {
			t.Errorf("%q: %d any-term searches, want %d (err=%v)", q, calls, want, err)
		}
	}
}
