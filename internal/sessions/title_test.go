package sessions

import (
	"context"
	"testing"
)

// With no prompt, a command that was given arguments says more than a bare one.
func TestDisplayTitleCommandOnly(t *testing.T) {
	call := func(name, args string) string {
		return "<command-name>" + name + "</command-name>\n<command-args>" + args + "</command-args>"
	}
	for _, tc := range []struct {
		name string
		rows []string
		want string
		ok   bool
	}{
		{"later arguments", []string{call("/clear", ""), call("/fixit", "the ranking bug"), call("/fixit", "more")}, "/fixit the ranking bug", false},
		{"no arguments anywhere", []string{call("/clear", ""), call("/compact", "")}, "/clear", false},
		{"a prompt wins", []string{call("/clear", ""), call("/fixit", "the ranking bug"), "now add a test"}, "now add a test", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := testDB(t)
			addSession(t, d, "s1", "/p", 1)
			for i, row := range tc.rows {
				addMsg(t, d, "s1", i, "user", row)
			}
			got, ok, err := displayTitle(context.Background(), d, "s1", "/clear")
			if err != nil || got != tc.want || ok != tc.ok {
				t.Fatalf("got %q ok=%v err=%v", got, ok, err)
			}
		})
	}
}
