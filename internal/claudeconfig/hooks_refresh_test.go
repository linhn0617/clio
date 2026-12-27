package claudeconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Installing converges clio's entries on one per event, all running the current
// binary, and touches nothing else. Expected values are the whole hooks object.
func TestInstallPointsClioHooksAtCurrentBinary(t *testing.T) {
	const (
		newRecall = `{"command":"/x/new/clio recall","timeout":10,"type":"command"}`
		newFH     = `{"command":"/x/new/clio file-history --hook","timeout":10,"type":"command"}`
		oldRecall = `{"command":"/x/old/clio-darwin-arm64 recall","timeout":10,"type":"command"}`
		oldFH     = `{"command":"/x/old/clio-darwin-arm64 file-history --hook","timeout":10,"type":"command"}`
		all       = `"matcher":"startup|resume|clear|compact"`
		ssNew     = `"SessionStart":[{"hooks":[` + newRecall + `],` + all + `}]`
		ptNew     = `"PreToolUse":[{"hooks":[` + newFH + `],"matcher":"Read|Bash"}]`
	)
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
			`{"PreToolUse":[{"hooks":[` + oldFH + `],"matcher":"Read|Edit"},{"hooks":[` + newFH + `],"matcher":"Read|Bash"}],` +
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
