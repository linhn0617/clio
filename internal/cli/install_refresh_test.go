package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func useExecutable(t *testing.T, path string) {
	t.Helper()
	orig := osExecutable
	osExecutable = func() (string, error) { return path, nil }
	t.Cleanup(func() { osExecutable = orig })
}

func execCmd(t *testing.T, cmd *cobra.Command, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	cmd.SilenceErrors, cmd.SilenceUsage = true, true // as under the root command
	cmd.SetArgs(append([]string{}, args...))
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	err := cmd.Execute()
	return out.String(), err
}

func mustRun(t *testing.T, cmd *cobra.Command, args ...string) string {
	t.Helper()
	out, err := execCmd(t, cmd, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func recallGroup(bin string) string {
	return `{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"` + bin + ` recall","timeout":10}]}`
}

func fileHistoryGroup(bin string) string {
	return `{"matcher":"Read|Bash","hooks":[{"type":"command","command":"` + bin + ` file-history --hook","timeout":10}]}`
}

func hooksJSON(sessionStart, preToolUse string) string {
	return `{"hooks":{"SessionStart":[` + sessionStart + `],"PreToolUse":[` + preToolUse + `]}}`
}

const (
	oldBin      = "/x/old/clio-darwin-arm64"
	newBin      = "/x/new/clio"
	restartLine = "Restart Claude Code for the hooks to take effect.\n"
)

// Re-installing from another path, or over duplicates, says what it changed and
// leaves one hook of each kind running the current binary.
func TestInstallHookRefreshesStaleEntries(t *testing.T) {
	tests := []struct {
		name, settings, want string
		args                 []string
	}{
		{
			name:     "binary moved",
			settings: hooksJSON(recallGroup(oldBin), fileHistoryGroup(oldBin)),
			want:     "Updated 2 clio hook(s) to /x/new/clio.\n",
		},
		{
			name: "stale then current",
			settings: hooksJSON(recallGroup(oldBin)+","+recallGroup(newBin),
				fileHistoryGroup(oldBin)+","+fileHistoryGroup(newBin)),
			want: "clio: collapsed 1 duplicate recall entries.\n" +
				"clio: collapsed 1 duplicate file-history entries.\n" +
				"Updated 2 clio hook(s) to /x/new/clio.\n",
		},
		{
			name: "duplicate recall only",
			settings: hooksJSON(recallGroup(newBin)+","+recallGroup(newBin)+","+recallGroup(newBin),
				fileHistoryGroup(newBin)),
			want: "clio: collapsed 2 duplicate recall entries.\n",
		},
		{
			name: "older shapes from another path",
			settings: hooksJSON(`{"hooks":[{"type":"command","command":"/x/old/clio recall"}]}`,
				`{"matcher":"Read","hooks":[{"type":"command","command":"/x/old/clio file-history --hook"}]}`),
			want: "Upgraded the recall SessionStart hook (skips forked sessions; 10 s timeout).\n" +
				"Upgraded the file-history PreToolUse hook from Read to Read|Bash.\n" +
				"Updated 2 clio hook(s) to /x/new/clio.\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			settings := setupInstallHookHome(t)
			useExecutable(t, newBin)
			if err := os.WriteFile(settings, []byte(tc.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			if out := mustRun(t, newInstallHookCmd()); out != tc.want+restartLine {
				t.Errorf("output = %q, want %q", out, tc.want+restartLine)
			}
			assertHooks(t, settings, []string{newBin + " recall"}, []string{newBin + " file-history --hook"})
			after, err := os.ReadFile(settings)
			if err != nil {
				t.Fatal(err)
			}
			settled := "clio hooks already registered in " + settings + "; nothing to add.\n" + restartLine
			if out := mustRun(t, newInstallHookCmd()); out != settled {
				t.Errorf("second run output = %q, want %q", out, settled)
			}
			if again, _ := os.ReadFile(settings); string(again) != string(after) {
				t.Errorf("second run changed the file:\n%s", again)
			}
		})
	}
}

func TestInstallHookNoFileContextRefreshesRecallAndRemovesFileHistory(t *testing.T) {
	settings := setupInstallHookHome(t)
	useExecutable(t, newBin)
	if err := os.WriteFile(settings, []byte(hooksJSON(recallGroup(oldBin), fileHistoryGroup(oldBin))), 0o600); err != nil {
		t.Fatal(err)
	}
	want := "Updated 1 clio hook(s) to /x/new/clio.\n" +
		"Removed the file-history PreToolUse hook (--no-file-context).\n" + restartLine
	if out := mustRun(t, newInstallHookCmd(), "--no-file-context"); out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	assertHooks(t, settings, []string{newBin + " recall"}, nil)
}

// A hook the user moved to another matcher still follows the binary, and the
// summary's "see the warning above" has a warning to point at.
func TestSetupRefreshesMisplacedHookAndWarns(t *testing.T) {
	claudeJSON, settings := setupSetupHome(t)
	useExecutable(t, newBin)
	pt := `{"matcher":"Bash","hooks":[{"type":"command","command":"` + oldBin + ` file-history --hook"}]}`
	if err := os.WriteFile(settings, []byte(hooksJSON(recallGroup(newBin), pt)), 0o600); err != nil {
		t.Fatal(err)
	}
	want := "Indexing your Claude Code history…\n" +
		"Indexed 0 files, 0 messages.\n" +
		"Registered clio MCP server in " + claudeJSON + ".\n" +
		"Warning: file-history hook is registered under matcher \"Bash\", which does not cover both Read and Bash; edit ~/.claude/settings.json to \"Read|Bash\" to enable Bash file context.\n" +
		"Updated 1 clio hook(s) to /x/new/clio.\n" +
		"\nclio is set up.\n" +
		`  MCP server "clio" in ` + claudeJSON + "\n" +
		"  Hooks in " + settings + ":\n" +
		"    SessionStart: clio recall\n" +
		"    PreToolUse(Read|Bash): not active (see the warning above)\n" +
		"Next: restart Claude Code.\n" +
		"To remove: clio setup --uninstall\n"
	if out := mustRun(t, newSetupCmd()); out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	assertHooks(t, settings, []string{newBin + " recall"}, []string{newBin + " file-history --hook"})
}

func TestSetupRefreshesStaleEntries(t *testing.T) {
	stale := map[string]struct{ settings, want string }{
		"binary moved": {
			hooksJSON(recallGroup(oldBin), fileHistoryGroup(oldBin)),
			"Updated 2 clio hook(s) to /x/new/clio.\n",
		},
		"stale then current": {
			hooksJSON(recallGroup(oldBin)+","+recallGroup(newBin), fileHistoryGroup(oldBin)+","+fileHistoryGroup(newBin)),
			"clio: collapsed 1 duplicate recall entries.\n" +
				"clio: collapsed 1 duplicate file-history entries.\n" +
				"Updated 2 clio hook(s) to /x/new/clio.\n",
		},
	}
	for name, tc := range stale {
		t.Run(name, func(t *testing.T) {
			claudeJSON, settings := setupSetupHome(t)
			useExecutable(t, newBin)
			if err := os.WriteFile(settings, []byte(tc.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			hooksPart := func(changes string) string {
				return "Registered clio MCP server in " + claudeJSON + ".\n" + changes +
					"\nclio is set up.\n" +
					`  MCP server "clio" in ` + claudeJSON + "\n" +
					"  Hooks in " + settings + ":\n" +
					"    SessionStart: clio recall\n" +
					"    PreToolUse(Read|Bash): clio file-history --hook\n" +
					"Next: restart Claude Code.\n" +
					"To remove: clio setup --uninstall\n"
			}
			if out := mustRun(t, newSetupCmd()); !strings.HasSuffix(out, hooksPart(tc.want)) {
				t.Errorf("output = %q, want suffix %q", out, hooksPart(tc.want))
			}
			assertHooks(t, settings, []string{newBin + " recall"}, []string{newBin + " file-history --hook"})
			settled := hooksPart("clio hooks already registered in " + settings + "; nothing to add.\n")
			if out := mustRun(t, newSetupCmd()); !strings.HasSuffix(out, settled) {
				t.Errorf("second run output = %q, want suffix %q", out, settled)
			}
		})
	}
}

// clio finds its hooks again by the program's file name, so under a name it does
// not know it must refuse before writing anything.
func TestInstallRefusesUnrecognisedExecutableName(t *testing.T) {
	cmds := map[string]func() *cobra.Command{"setup": newSetupCmd, "install-hook": newInstallHookCmd}
	for _, name := range []string{"clio-darwin-arm64 (1)", "clio-v0.25", "myclio"} {
		for cmdName, newCmd := range cmds {
			t.Run(cmdName+" as "+name, func(t *testing.T) {
				claudeJSON, settings := setupSetupHome(t)
				useExecutable(t, "/dl/"+name)
				out, err := execCmd(t, newCmd())
				want := `cannot install clio's hooks from a program named "` + name + `": clio recognises its hooks by ` +
					"the program's file name and could not update or remove these later. Rename the program to clio " +
					"(clio.exe on Windows) and run the command again; no changes were made"
				if err == nil || err.Error() != want {
					t.Errorf("err = %v, want %q", err, want)
				}
				if out != "" {
					t.Errorf("output = %q, want none", out)
				}
				for _, p := range []string{claudeJSON, settings} {
					if _, err := os.Lstat(p); !os.IsNotExist(err) {
						t.Errorf("%s was written: %v", p, err)
					}
				}
				if entries, _ := os.ReadDir(os.Getenv("XDG_DATA_HOME")); len(entries) != 0 {
					t.Errorf("an index was created: %v", entries)
				}

				// Existing files keep their bytes.
				const cfg = `{"mcpServers":{}}`
				hooks := hooksJSON(recallGroup(oldBin), fileHistoryGroup(oldBin))
				for p, body := range map[string]string{claudeJSON: cfg, settings: hooks} {
					if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := execCmd(t, newCmd()); err == nil {
					t.Error("want an error over existing files")
				}
				for p, body := range map[string]string{claudeJSON: cfg, settings: hooks} {
					if got, _ := os.ReadFile(p); string(got) != body {
						t.Errorf("%s changed to %s", p, got)
					}
				}
			})
		}
	}
}

func TestUninstallWorksUnderAnyExecutableName(t *testing.T) {
	for _, args := range [][]string{{"setup", "--uninstall"}, {"uninstall-hook"}} {
		_, settings := setupSetupHome(t)
		useExecutable(t, "/dl/clio-v0.25")
		if err := os.WriteFile(settings, []byte(hooksJSON(recallGroup(oldBin), fileHistoryGroup(oldBin))), 0o600); err != nil {
			t.Fatal(err)
		}
		mustRun(t, newRootCmd(), args...)
		assertHooks(t, settings, nil, nil)
	}
}

// Full-text pins of the four single commands on a fresh machine.
func TestSingleCommandsFullOutput(t *testing.T) {
	claudeJSON, settings := setupSetupHome(t)
	steps := []struct{ cmd, want string }{
		{"install-mcp", "Indexing your Claude Code history…\n" +
			"Indexed 0 files, 0 messages.\n" +
			"Registered clio MCP server in " + claudeJSON + ".\n" +
			"Restart Claude Code, then ask it about your past conversations.\n"},
		{"install-hook", "Registered the recall SessionStart hook and the file-history PreToolUse(Read|Bash) hook in " + settings + ".\n" +
			"Restart Claude Code for the hooks to take effect.\n"},
		{"install-hook", "clio hooks already registered in " + settings + "; nothing to add.\n" +
			"Restart Claude Code for the hooks to take effect.\n"},
		{"uninstall-mcp", "Removed clio MCP server from ~/.claude.json.\n"},
		{"uninstall-hook", "Removed the clio recall SessionStart and file-history PreToolUse hook(s) from ~/.claude/settings.json.\n"},
	}
	for _, s := range steps {
		if out := captureStdout(t, s.cmd); out != s.want {
			t.Errorf("%s output = %q, want %q", s.cmd, out, s.want)
		}
	}
}

// captureStdout runs a command the way main does, with no writer injected, and
// returns what reached the process's stdout.
func captureStdout(t *testing.T, args ...string) string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	orig := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = orig }()
	root := newRootCmd()
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func fileHistoryIfGroup(matcher, cond string) string {
	return `{"matcher":"` + matcher + `","hooks":[{"type":"command","if":"` + cond + `","command":"` + newBin + ` file-history --hook","timeout":10}]}`
}

// install-hook's warning and setup's summary judge file-history coverage by all
// entries together, and an entry with an "if" does not count towards it (doctor's
// side is in its own package's tests).
func TestFileHistoryCoverageReports(t *testing.T) {
	const (
		active      = "    PreToolUse(Read|Bash): clio file-history --hook\n"
		conditional = "    PreToolUse(Read|Bash): limited by an \"if\" condition (see the warning above)\n"
		warning     = "Warning: the file-history hook does not run on every Read and Bash: an entry with an \"if\" condition runs only when the condition matches. " +
			"clio left it as it is; to cover every Read and Bash, add an entry without \"if\" under \"Read|Bash\" in ~/.claude/settings.json.\n"
	)
	plain := func(matcher string) string {
		return `{"matcher":"` + matcher + `","hooks":[{"type":"command","command":"` + newBin + ` file-history --hook","timeout":10}]}`
	}
	tests := []struct {
		name, pt, warning, summary string
		entries                    int
	}{
		{"complementary matchers", plain("Read|Edit") + "," + plain("Bash"), "", active, 2},
		{"complementary beside a conditional one", plain("Read|Edit") + "," + fileHistoryIfGroup("Read", "Read(*.ts)") + "," + plain("Bash"), "", active, 3},
		{"every entry conditional", fileHistoryIfGroup("Read", "Read(*.ts)") + "," + fileHistoryIfGroup("Bash", "Bash(cat *)"), warning, conditional, 2},
		{"conditional without a matcher", `{"hooks":[{"type":"command","if":"Read(*.ts)","command":"` + newBin + ` file-history --hook"}]}`, warning, conditional, 1},
		{"Bash only under a condition", plain("Read|Edit") + "," + fileHistoryIfGroup("Bash", "Bash(cat *)"), warning, conditional, 2},
		{"another field does not limit it", `{"matcher":"Read|Bash","hooks":[{"type":"command","statusMessage":"m","command":"` + newBin + ` file-history --hook"}]}`, "", active, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, settings := setupSetupHome(t)
			useExecutable(t, newBin)
			if err := os.WriteFile(settings, []byte(hooksJSON(recallGroup(newBin), tc.pt)), 0o600); err != nil {
				t.Fatal(err)
			}
			want := tc.warning
			if want == "" {
				want = "clio hooks already registered in " + settings + "; nothing to add.\n"
			}
			for i := 0; i < 2; i++ {
				if out := mustRun(t, newInstallHookCmd()); out != want+restartLine {
					t.Errorf("install-hook output = %q, want %q", out, want+restartLine)
				}
			}
			if out := mustRun(t, newSetupCmd()); !strings.Contains(out, want) || !strings.Contains(out, tc.summary) {
				t.Errorf("setup output = %q, want %q and %q", out, want, tc.summary)
			}
			if got := len(preToolUseCommands(t, readSettingsJSON(t, settings))); got != tc.entries {
				t.Errorf("%d file-history entries, want %d", got, tc.entries)
			}
		})
	}
}

// Claude Code runs an entry with an empty "if" as if it had none, so neither command
// calls the hook limited. The entry is still the user's: only its command changes.
func TestEmptyIfIsNoCondition(t *testing.T) {
	group := func(matcher, bin, args string) string {
		return `{"matcher":"` + matcher + `","hooks":[{"type":"command","if":"","command":"` + bin + args + `","timeout":7}]}`
	}
	config := func(bin string) string {
		return hooksJSON(group("startup", bin, " recall"), group("Read|Bash", bin, " file-history --hook"))
	}
	_, settings := setupSetupHome(t)
	useExecutable(t, newBin)
	var want map[string]any
	if err := json.Unmarshal([]byte(config(newBin)), &want); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(config(oldBin)), 0o600); err != nil {
		t.Fatal(err)
	}
	for i, line := range []string{
		"Updated 2 clio hook(s) to " + newBin + ".\n",
		"clio hooks already registered in " + settings + "; nothing to add.\n",
	} {
		if out := mustRun(t, newInstallHookCmd()); out != line+restartLine {
			t.Errorf("install %d: output = %q, want %q", i+1, out, line+restartLine)
		}
		if got := readSettingsJSON(t, settings); !reflect.DeepEqual(got, want) {
			t.Errorf("install %d: settings = %v, want %v", i+1, got, want)
		}
	}
	out := mustRun(t, newSetupCmd())
	if !strings.Contains(out, "    SessionStart: clio recall\n    PreToolUse(Read|Bash): clio file-history --hook\n") ||
		strings.Contains(out, "Warning") || strings.Contains(out, "Note") {
		t.Errorf("setup output:\n%s", out)
	}
	if got := readSettingsJSON(t, settings); !reflect.DeepEqual(got, want) {
		t.Errorf("after setup: settings = %v, want %v", got, want)
	}
}

// Re-installing from another path rewrites only the command of an entry the user
// customised: its "if", its timeout, fields clio does not know and its matcher stay.
func TestInstallChangesOnlyCommandOfCustomisedEntries(t *testing.T) {
	config := func(bin string) string {
		return hooksJSON(
			`{"matcher":"startup","hooks":[{"type":"command","command":"`+bin+` recall","timeout":7,"x-unknown":{"a":[1,true,null]}}]}`,
			`{"matcher":"Read","hooks":[{"type":"command","if":"Read(*.ts)","command":"`+bin+` file-history --hook","timeout":7,"x-unknown":"kept"}]}`)
	}
	_, settings := setupSetupHome(t)
	useExecutable(t, newBin)
	var want map[string]any
	if err := json.Unmarshal([]byte(config(newBin)), &want); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(config(oldBin)), 0o600); err != nil {
		t.Fatal(err)
	}
	out := mustRun(t, newInstallHookCmd())
	if line := "Updated 2 clio hook(s) to " + newBin + ".\n"; !strings.Contains(out, line) {
		t.Errorf("output = %q, want %q", out, line)
	}
	if got := readSettingsJSON(t, settings); !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %v, want %v", got, want)
	}
}
