package search

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"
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
