package claudeconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Installing points every clio entry at the current binary and removes those that
// only repeat another, and touches nothing else. Expected values are the whole hooks object.
func TestInstallPointsClioHooksAtCurrentBinary(t *testing.T) {
	const (
		newRecall = `{"command":"/x/new/clio recall","timeout":10,"type":"command"}`
		newFH     = `{"command":"/x/new/clio file-history --hook","timeout":10,"type":"command"}`
		oldRecall = `{"command":"/x/old/clio-darwin-arm64 recall","timeout":10,"type":"command"}`
		oldFH     = `{"command":"/x/old/clio-darwin-arm64 file-history --hook","timeout":10,"type":"command"}`
		all       = `"matcher":"startup|resume|clear|compact"`
		ssNew     = `"SessionStart":[{"hooks":[` + newRecall + `],` + all + `}]`
		ptNew     = `"PreToolUse":[{"hooks":[` + newFH + `],"matcher":"Read|Bash"}]`
		newBin    = "/x/new/clio"
		oldBin    = "/x/old/clio-darwin-arm64"
	)
	// Entries a user narrowed with "if", with a timeout of their own.
	fhIf := func(bin, cond string) string {
		return `{"command":"` + bin + ` file-history --hook","if":"` + cond + `","timeout":7,"type":"command"}`
	}
	recallIf := func(bin, cond string) string {
		return `{"command":"` + bin + ` recall","if":"` + cond + `","timeout":7,"type":"command"}`
	}
	tests := []struct {
		name, in, want string
	}{
		{
			"moved binary",
			`{"PreToolUse":[{"hooks":[` + oldFH + `],"matcher":"Read|Bash"}],"SessionStart":[{"hooks":[` + oldRecall + `],` + all + `}]}`,
			`{` + ptNew + `,` + ssNew + `}`,
		},
		{
			"stale entry before the working one",
			`{"PreToolUse":[{"hooks":[` + oldFH + `],"matcher":"Read|Bash"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[` + oldRecall + `],` + all + `},{"hooks":[` + newRecall + `],` + all + `}]}`,
			`{` + ptNew + `,` + ssNew + `}`,
		},
		{
			"three recall entries, two in one group",
			`{` + ptNew + `,"SessionStart":[{"hooks":[` + oldRecall + `,` + oldRecall + `],` + all + `},{"hooks":[` + newRecall + `],` + all + `}]}`,
			`{` + ptNew + `,` + ssNew + `}`,
		},
		{
			"group and entry fields and user matchers survive",
			`{"PreToolUse":[{"hooks":[{"command":"/x/old/clio file-history --hook","timeout":5,"type":"command"}],"matcher":"*","note":"n"}],` +
				`"SessionStart":[{"hooks":[{"command":"/x/old/clio recall","timeout":3,"type":"command"}],"matcher":"startup","note":"m"}]}`,
			`{"PreToolUse":[{"hooks":[{"command":"/x/new/clio file-history --hook","timeout":5,"type":"command"}],"matcher":"*","note":"n"}],` +
				`"SessionStart":[{"hooks":[{"command":"/x/new/clio recall","timeout":3,"type":"command"}],"matcher":"startup","note":"m"}]}`,
		},
		{
			"foreign hooks in clio's groups stay",
			`{"PreToolUse":[{"hooks":[{"command":"/opt/a.sh"},` + oldFH + `,{"command":"/opt/b.sh"}],"matcher":"Read|Bash"},` +
				`{"hooks":[` + newFH + `,{"command":"/opt/c.sh"}],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[{"command":"/opt/d.sh"},` + oldRecall + `],` + all + `},` +
				`{"hooks":[` + newRecall + `,{"command":"/opt/e.sh"}],"matcher":"startup"}]}`,
			`{"PreToolUse":[{"hooks":[{"command":"/opt/a.sh"},` + newFH + `,{"command":"/opt/b.sh"}],"matcher":"Read|Bash"},` +
				`{"hooks":[{"command":"/opt/c.sh"}],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[{"command":"/opt/d.sh"},` + newRecall + `],` + all + `},` +
				`{"hooks":[{"command":"/opt/e.sh"}],"matcher":"startup"}]}`,
		},
		{
			"lookalikes are not clio's",
			`{"PreToolUse":[{"hooks":[{"command":"/opt/x/clio-something file-history --hook"}],"matcher":"Read|Bash"},{"hooks":[` + oldFH + `],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[{"command":"other-tool recall"}],` + all + `},{"hooks":[{"command":"/opt/x/clio recall --all"}],` + all + `},{"hooks":[` + oldRecall + `],` + all + `}]}`,
			`{"PreToolUse":[{"hooks":[{"command":"/opt/x/clio-something file-history --hook"}],"matcher":"Read|Bash"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[{"command":"other-tool recall"}],` + all + `},{"hooks":[{"command":"/opt/x/clio recall --all"}],` + all + `},{"hooks":[` + newRecall + `],` + all + `}]}`,
		},
		{
			// Dropping the narrower entry loses nothing; dropping the wider one would.
			"the entry covering more events is kept",
			`{"PreToolUse":[{"hooks":[` + oldFH + `],"matcher":"Bash"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[` + oldRecall + `],"matcher":"startup"},{"hooks":[` + newRecall + `],` + all + `}]}`,
			`{` + ptNew + `,` + ssNew + `}`,
		},
		{
			// Neither entry repeats the other, so removing one would switch clio off there.
			"entries split over different events both stay",
			`{"PreToolUse":[{"hooks":[` + oldFH + `],"matcher":"Read|Edit"},{"hooks":[` + oldFH + `],"matcher":"Bash"}],` +
				`"SessionStart":[{"hooks":[` + oldRecall + `],"matcher":"startup"},{"hooks":[` + oldRecall + `],"matcher":"compact"}]}`,
			`{"PreToolUse":[{"hooks":[` + newFH + `],"matcher":"Read|Edit"},{"hooks":[` + newFH + `],"matcher":"Bash"}],` +
				`"SessionStart":[{"hooks":[` + newRecall + `],"matcher":"startup"},{"hooks":[` + newRecall + `],"matcher":"compact"}]}`,
		},
		{
			"older shapes beside a current one",
			`{"PreToolUse":[{"hooks":[{"command":"/opt/a.sh"},` + oldFH + `],"matcher":"Read"},{"hooks":[` + oldFH + `],"matcher":"Read"}],` +
				`"SessionStart":[{"hooks":[{"command":"/x/old/clio recall","type":"command"}]},{"hooks":[` + newRecall + `],` + all + `}]}`,
			`{"PreToolUse":[{"hooks":[{"command":"/opt/a.sh"}],"matcher":"Read"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` + ssNew + `}`,
		},
		{
			// The unmatched entry fired on every source; "startup" alone would not.
			"older shared entry beside a narrower one",
			`{` + ptNew + `,"SessionStart":[{"hooks":[{"command":"/opt/a.sh"},` + oldRecall + `]},{"hooks":[` + newRecall + `],"matcher":"startup"}]}`,
			`{` + ptNew + `,"SessionStart":[{"hooks":[{"command":"/opt/a.sh"}]},{"hooks":[` + newRecall + `],` + all + `}]}`,
		},
		{
			// fork and Edit are outside clio's defaults, but the user asked for them.
			"the wider entry is kept when it adds events clio does not list",
			`{"PreToolUse":[{"hooks":[` + newFH + `],"matcher":"Read|Bash"},{"hooks":[` + oldFH + `],"matcher":"Read|Bash|Edit"}],` +
				`"SessionStart":[{"hooks":[` + newRecall + `],` + all + `},{"hooks":[` + oldRecall + `],"matcher":"startup|resume|clear|compact|fork"}]}`,
			`{"PreToolUse":[{"hooks":[` + newFH + `],"matcher":"Read|Bash|Edit"}],` +
				`"SessionStart":[{"hooks":[` + newRecall + `],"matcher":"startup|resume|clear|compact|fork"}]}`,
		},
		{
			"overlapping entries both stay when each has events of its own",
			`{"PreToolUse":[{"hooks":[` + oldFH + `],"matcher":"Read|Edit"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[` + oldRecall + `],"matcher":"startup|fork"},{"hooks":[` + newRecall + `],` + all + `}]}`,
			`{"PreToolUse":[{"hooks":[` + newFH + `],"matcher":"Read|Edit"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[` + newRecall + `],"matcher":"startup|fork"},{"hooks":[` + newRecall + `],` + all + `}]}`,
		},
		{
			// What a pattern matches is not known: only the same pattern again repeats
			// it, and it does not stand in for the list Read and Bash upgrade to.
			"patterns",
			`{"PreToolUse":[{"hooks":[` + newFH + `],"matcher":"Read"},{"hooks":[` + newFH + `],"matcher":"^(Read|Bash|Edit)$"},` +
				`{"hooks":[` + newFH + `],"matcher":"^(Read|Bash|Edit)$"},{"hooks":[` + newFH + `],"matcher":"^Read"},{"hooks":[` + newFH + `],"matcher":"Bash"}]}`,
			`{"PreToolUse":[{"hooks":[` + newFH + `],"matcher":"Read|Bash"},{"hooks":[` + newFH + `],"matcher":"^(Read|Bash|Edit)$"},{"hooks":[` + newFH + `],"matcher":"^Read"}],` + ssNew + `}`,
		},
		{
			"conditional entries, Read before Bash",
			`{"PreToolUse":[{"hooks":[` + fhIf(newBin, "Read(*.ts)") + `],"matcher":"Read"},{"hooks":[` + fhIf(newBin, "Bash(cat *)") + `],"matcher":"Bash"}],` + ssNew + `}`,
			`{"PreToolUse":[{"hooks":[` + fhIf(newBin, "Read(*.ts)") + `],"matcher":"Read"},{"hooks":[` + fhIf(newBin, "Bash(cat *)") + `],"matcher":"Bash"}],` + ssNew + `}`,
		},
		{
			"conditional entries, narrower matcher before Read|Bash",
			`{"PreToolUse":[{"hooks":[` + fhIf(newBin, "Bash(cat *)") + `],"matcher":"Bash"},{"hooks":[` + fhIf(newBin, "Read(*.ts)") + `],"matcher":"Read|Bash"}],` + ssNew + `}`,
			`{"PreToolUse":[{"hooks":[` + fhIf(newBin, "Bash(cat *)") + `],"matcher":"Bash"},{"hooks":[` + fhIf(newBin, "Read(*.ts)") + `],"matcher":"Read|Bash"}],` + ssNew + `}`,
		},
		{
			"two conditions in one group, from an older path",
			`{"PreToolUse":[{"hooks":[` + fhIf(oldBin, "Read(*.ts)") + `,` + fhIf(oldBin, "Bash(cat *)") + `],"matcher":"Read|Bash"}],` + ssNew + `}`,
			`{"PreToolUse":[{"hooks":[` + fhIf(newBin, "Read(*.ts)") + `,` + fhIf(newBin, "Bash(cat *)") + `],"matcher":"Read|Bash"}],` + ssNew + `}`,
		},
		{
			"conditional entry before and after a plain one",
			`{"PreToolUse":[{"hooks":[` + fhIf(oldBin, "Read(*.ts)") + `],"matcher":"Read|Bash"},{"hooks":[` + oldFH + `],"matcher":"Read|Bash"},{"hooks":[` + fhIf(oldBin, "Bash(cat *)") + `],"matcher":"Bash"}],` + ssNew + `}`,
			`{"PreToolUse":[{"hooks":[` + fhIf(newBin, "Read(*.ts)") + `],"matcher":"Read|Bash"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"},{"hooks":[` + fhIf(newBin, "Bash(cat *)") + `],"matcher":"Bash"}],` + ssNew + `}`,
		},
		{
			// Only the plain entry is the older shape; the other keeps its Read group.
			"conditional entry sharing an older Read group",
			`{"PreToolUse":[{"hooks":[` + fhIf(oldBin, "Read(*.ts)") + `,` + oldFH + `],"matcher":"Read"}],` + ssNew + `}`,
			`{"PreToolUse":[{"hooks":[` + fhIf(newBin, "Read(*.ts)") + `],"matcher":"Read"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` + ssNew + `}`,
		},
		{
			"conditional recall entries",
			`{` + ptNew + `,"SessionStart":[{"hooks":[` + recallIf(oldBin, "a") + `]},{"hooks":[` + recallIf(oldBin, "b") + `,` + recallIf(oldBin, "c") + `],` + all + `},{"hooks":[` + oldRecall + `],"matcher":"startup"}]}`,
			`{` + ptNew + `,"SessionStart":[{"hooks":[` + recallIf(newBin, "a") + `]},{"hooks":[` + recallIf(newBin, "b") + `,` + recallIf(newBin, "c") + `],` + all + `},{"hooks":[` + newRecall + `],"matcher":"startup"}]}`,
		},
		{
			"conditional recall entry sharing an older unmatched group",
			`{` + ptNew + `,"SessionStart":[{"hooks":[` + recallIf(oldBin, "a") + `,` + oldRecall + `]}]}`,
			`{` + ptNew + `,"SessionStart":[{"hooks":[` + recallIf(newBin, "a") + `]},{"hooks":[` + newRecall + `],` + all + `}]}`,
		},
		{
			"any other field clio does not write counts as the user's",
			`{"PreToolUse":[{"hooks":[{"command":"/x/old/clio file-history --hook","statusMessage":"m","type":"command"}],"matcher":"Read"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[` + newRecall + `],` + all + `},{"hooks":[{"async":true,"command":"/x/old/clio recall","type":"command"}],"matcher":"startup"}]}`,
			`{"PreToolUse":[{"hooks":[{"command":"/x/new/clio file-history --hook","statusMessage":"m","type":"command"}],"matcher":"Read"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` +
				`"SessionStart":[{"hooks":[` + newRecall + `],` + all + `},{"hooks":[{"async":true,"command":"/x/new/clio recall","type":"command"}],"matcher":"startup"}]}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, []byte(`{"hooks":`+tc.in+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ { // the second install changes nothing
				if err := AddClioHooks(path, "/x/new/clio recall", "/x/new/clio file-history --hook"); err != nil {
					t.Fatal(err)
				}
				got, err := json.Marshal(readSettings(t, path)["hooks"])
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != tc.want {
					t.Fatalf("install %d:\n got %s\nwant %s", i+1, got, tc.want)
				}
			}
		})
	}
}

func TestRemoveClioHooksRemovesConditionalEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	in := `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","if":"Read(*.ts)","command":"/x/clio file-history --hook"},{"type":"command","if":"Read(*.go)","command":"/opt/a.sh"}]}],
	  "SessionStart":[{"hooks":[{"type":"command","if":"a","command":"/x/clio recall"}]}]}}`
	if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveClioHooks(path); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(readSettings(t, path)["hooks"])
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"PreToolUse":[{"hooks":[{"command":"/opt/a.sh","if":"Read(*.go)","type":"command"}],"matcher":"Read"}]}`
	if string(got) != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}
