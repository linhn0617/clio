package claudeconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// matcherEntry is a clio entry as clio writes it, alone in a group under matcher.
func matcherEntry(matcher, command string) map[string]any {
	return map[string]any{"matcher": matcher, "hooks": []any{
		map[string]any{"type": "command", "command": command, "timeout": float64(10)},
	}}
}

// checkInstall installs twice over the given groups of event and compares them each time.
func checkInstall(t *testing.T, event string, in, want []any) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	data, err := json.Marshal(map[string]any{"hooks": map[string]any{event: in}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := AddClioHooks(path, "/x/new/clio recall", "/x/new/clio file-history --hook"); err != nil {
			t.Fatal(err)
		}
		if got := readSettings(t, path)["hooks"].(map[string]any)[event]; !reflect.DeepEqual(got, any(want)) {
			t.Errorf("install %d:\n got %v\nwant %v", i+1, got, want)
		}
	}
}

// Claude Code evaluates a pattern as a JavaScript regex, which Go's regexp cannot
// stand in for: a pattern Go reads as covering the default list may never fire.
// The list and the pattern both stay, whichever comes first.
func TestInstallKeepsNameListBesidePattern(t *testing.T) {
	for _, hook := range []struct {
		event, args, list string
		patterns          []string
	}{
		{"PreToolUse", " file-history --hook", "Read|Bash", []string{
			`(?i)^(read|bash)$`, `(?i)read|bash`, `(?P<t>Read|Bash)`, `\ARead|Bash\z`, `[[:alpha:]]+`,
			`^(?!Edit)`, `^(Read|Bash)$`, `.*`,
		}},
		{"SessionStart", " recall", recallMatcher, []string{
			`(?i)startup|resume|clear|compact`, `\A(startup|resume|clear|compact)\z`, `.*`,
		}},
	} {
		for _, p := range hook.patterns {
			for _, order := range [][2]string{{hook.list, p}, {p, hook.list}} {
				t.Run(hook.event+" "+order[0]+" then "+order[1], func(t *testing.T) {
					var in, want []any
					for _, m := range order {
						in = append(in, matcherEntry(m, "/x/old/clio"+hook.args))
						want = append(want, matcherEntry(m, "/x/new/clio"+hook.args))
					}
					checkInstall(t, hook.event, in, want)
				})
			}
		}
	}
}

func TestInstallCollapsesIdenticalPatterns(t *testing.T) {
	const p = `^(?!Edit)`
	checkInstall(t, "PreToolUse",
		[]any{matcherEntry(p, "/x/old/clio file-history --hook"), matcherEntry(p, "/x/new/clio file-history --hook")},
		[]any{matcherEntry(p, "/x/new/clio file-history --hook")})
	checkInstall(t, "SessionStart",
		[]any{matcherEntry(p, "/x/old/clio recall"), matcherEntry(p, "/x/new/clio recall")},
		[]any{matcherEntry(p, "/x/new/clio recall")})
}

func TestMatcherWithin(t *testing.T) {
	for _, c := range []struct {
		a, b any
		want bool
	}{
		// Match-all contains everything, patterns included.
		{"Read", "*", true}, {"^Read$", "*", true}, {"^Read$", "", true}, {"^Read$", nil, true}, {nil, "*", true},
		{"*", "Read|Bash", false}, {nil, "Read|Bash", false},
		// Name lists compare as sets of names.
		{"Read", "Read|Bash", true}, {"Bash, Read", "Read|Bash", true}, {" Read | Bash ", "Bash,Read", true},
		{"Read|Bash", "Read", false}, {"Read|Edit", "Read|Bash", false}, {"read", "Read|Bash", false},
		{"mcp__my-server__tool_1", "Read|mcp__my-server__tool_1", true},
		// A pattern is within itself only, and contains nothing else.
		{"^Read$", "^Read$", true}, {"^Read$", "^(Read)$", false}, {"^Read$", "Read", false},
		{"Read", "^Read$", false}, {"Read", ".*", false}, {"Read", "Rea.", false}, {"*", ".*", false},
		// Neither a list of names nor a pattern clio reads.
		{"Read Bash", "Read Bash|Edit", false}, {"|", "Read", false}, {" ", "Read", false}, {42, "Read", false}, {"Read", 42, false},
	} {
		if got := matcherWithin(c.a, c.b); got != c.want {
			t.Errorf("matcherWithin(%#v, %#v) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// Only plain spaces are allowed around a name: with any other whitespace the matcher
// is a pattern, so it neither covers a tool nor repeats a name list.
func TestMatcherWithTabIsAPattern(t *testing.T) {
	const m = "Read\t|Bash"
	if names, ok := matcherNames(m); ok || !isPattern(m) {
		t.Errorf("matcherNames(%q) = %q, %v; want a pattern", m, names, ok)
	}
	const oldCmd, newCmd = "/x/old/clio file-history --hook", "/x/new/clio file-history --hook"
	checkInstall(t, "PreToolUse",
		[]any{matcherEntry("Read|Bash", oldCmd), matcherEntry(m, oldCmd)},
		[]any{matcherEntry("Read|Bash", newCmd), matcherEntry(m, newCmd)})
}

// Only an absent or empty "if" is no condition. A value that is not a string is a
// broken setting; clio plays safe and does not count its entry as covering.
func TestHasCondition(t *testing.T) {
	tests := []struct {
		name, entry string
		want        bool
	}{
		{"absent", `{}`, false},
		{"empty string", `{"if":""}`, false},
		{"condition", `{"if":"Read(*.ts)"}`, true},
		{"blank string", `{"if":"  "}`, true},
		{"null", `{"if":null}`, true},
		{"number", `{"if":0}`, true},
		{"boolean", `{"if":false}`, true},
		{"object", `{"if":{}}`, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var fields map[string]any
			if err := json.Unmarshal([]byte(tc.entry), &fields); err != nil {
				t.Fatal(err)
			}
			if got := hasCondition(fields); got != tc.want {
				t.Errorf("hasCondition(%s) = %v, want %v", tc.entry, got, tc.want)
			}
		})
	}
}
