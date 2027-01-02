package search

import (
	"reflect"
	"strings"
	"testing"
)

func TestBuildMatchQuery(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"c++", "foo"}, `"c++" "foo"`},
		{[]string{`has"quote`}, `"has""quote"`},
		{[]string{}, ""},
		{[]string{"auth"}, `"auth"`},
		{[]string{"auth", "ui"}, `"auth" "ui"`},
	}
	for _, c := range cases {
		got := buildMatchQuery(c.in)
		if got != c.want {
			t.Errorf("buildMatchQuery(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTerms(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"auth bug", []string{"auth", "bug"}},
		{`"exact phrase" loose`, []string{"exact phrase", "loose"}},
		{"  spaced   out ", []string{"spaced", "out"}},
		{"驗證 流程", []string{"驗證", "流程"}},
	}
	for _, c := range cases {
		if got := terms(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("terms(%q)=%v want %v", c.in, got, c.want)
		}
	}
}

func TestPartitionTerms(t *testing.T) {
	cases := []struct {
		in        []string
		wantLong  []string
		wantShort []string
	}{
		{[]string{"auth", "ui"}, []string{"auth"}, []string{"ui"}},
		{[]string{"auth", "flow"}, []string{"auth", "flow"}, nil},
		{[]string{"ui", "ok"}, nil, []string{"ui", "ok"}},
		{[]string{}, nil, nil},
		{[]string{"資料庫"}, []string{"資料庫"}, nil}, // 3-char CJK is long
		{[]string{"驗證"}, nil, []string{"驗證"}},   // 2-char CJK is short
	}
	for _, c := range cases {
		gotLong, gotShort := partitionTerms(c.in)
		if !reflect.DeepEqual(gotLong, c.wantLong) || !reflect.DeepEqual(gotShort, c.wantShort) {
			t.Errorf("partitionTerms(%v) = (%v, %v), want (%v, %v)",
				c.in, gotLong, gotShort, c.wantLong, c.wantShort)
		}
	}
}

func TestChinesePieces(t *testing.T) {
	cases := []struct {
		name, query string
		want        []string
	}{
		{"no Chinese", "a login-timeout, zebra ？", []string{}},
		{"short words stay whole", "資料 連線池", []string{"資料", "連線池"}},
		{"long run becomes trigrams", "連線池耗盡", []string{"連線池", "線池耗", "池耗盡"}},
		{"cut at other scripts and punctuation", "連線池，用max_conns調高", []string{"連線池", "max_conns", "調高"}},
		{"issue number keeps its #", "修好#139了，合併（main）", []string{"修好", "#139", "合併", "main"}},
		{"quoted and other words are left out", `"連線池耗盡" 逾時設定 zebra`, []string{"逾時設", "時設定"}},
		{"only lone characters stay together", "K線，第3章 嗎？", []string{"K線", "第3章"}},
		{"line breaks, wide spaces and dashes", "連線池\n\n耗盡——調高　max_conns", []string{"連線池", "耗盡", "調高", "max_conns"}},
		{"markup around a word", "把`max_conns`調高 **連線池**=pool", []string{"max_conns", "調高", "連線池", "pool"}},
		{"punctuation alone is no piece", "連線池...耗盡", []string{"連線池", "耗盡"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := chinesePieces(c.query); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("%q: got %q want %q", c.query, got, c.want)
			}
		})
	}
}

func TestChinesePiecesLongPaste(t *testing.T) {
	var long strings.Builder
	for i := range 200 {
		long.WriteRune(rune(0x4E00 + i))
	}
	got := chinesePieces(long.String() + "max_conns")
	if len(got) != MaxLongTerms || got[0] != "max_conns" {
		t.Fatalf("got %d pieces, first %q", len(got), got[0])
	}
	if last := []rune(got[len(got)-1]); last[0] < 0x4E00+180 {
		t.Fatalf("the end of the text is not searched: last piece %q", string(last))
	}
}
