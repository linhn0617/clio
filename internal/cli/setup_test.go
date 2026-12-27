package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupSetupHome(t *testing.T) (claudeJSON, settings string) {
	t.Helper()
	claudeJSON = setupInstallMCPHome(t)
	stubClioExecutable(t)
	return claudeJSON, filepath.Join(filepath.Dir(claudeJSON), ".claude", "settings.json")
}

func runSetup(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	cmd := newSetupCmd()
	cmd.SetArgs(append([]string{}, args...))
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	err := cmd.Execute()
	return out.String(), err
}

func assertMCPRegistered(t *testing.T, claudeJSON string) {
	t.Helper()
	servers, _ := readClaudeJSON(t, claudeJSON)["mcpServers"].(map[string]any)
	clio, _ := servers["clio"].(map[string]any)
	args, _ := clio["args"].([]any)
	if len(servers) != 1 || clio["command"] != "/fake/bin/clio" || len(args) != 1 || args[0] != "mcp" {
		t.Fatalf("mcpServers = %v", servers)
	}
}

func assertHooks(t *testing.T, settings string, recall, fileHistory []string) {
	t.Helper()
	root := readSettingsJSON(t, settings)
	if got := hookCommands(t, root); strings.Join(got, "\n") != strings.Join(recall, "\n") {
		t.Fatalf("SessionStart commands = %q, want %q", got, recall)
	}
	if got := preToolUseCommands(t, root); strings.Join(got, "\n") != strings.Join(fileHistory, "\n") {
		t.Fatalf("PreToolUse commands = %q, want %q", got, fileHistory)
	}
}

var (
	wantRecall      = []string{"/fake/bin/clio recall"}
	wantFileHistory = []string{"/fake/bin/clio file-history --hook"}
)

func TestSetupRegistersBothAndIsIdempotent(t *testing.T) {
	claudeJSON, settings := setupSetupHome(t)
	var first [2]string
	for i := 0; i < 2; i++ {
		out, err := runSetup(t)
		if err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
		for _, want := range []string{
			"clio is set up.",
			`MCP server "clio" in ` + claudeJSON,
			"Hooks in " + settings,
			"SessionStart: clio recall",
			"PreToolUse(Read|Bash): clio file-history --hook",
			"Next: restart Claude Code.",
			"To remove: clio setup --uninstall",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("run %d: output lacks %q:\n%s", i+1, want, out)
			}
		}
		assertMCPRegistered(t, claudeJSON)
		assertHooks(t, settings, wantRecall, wantFileHistory)
		for j, p := range []string{claudeJSON, settings} {
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				first[j] = string(data)
			} else if string(data) != first[j] {
				t.Errorf("re-run changed %s:\n%s", p, data)
			}
		}
	}
}

func TestSetupNoFileContext(t *testing.T) {
	claudeJSON, settings := setupSetupHome(t)
	out, err := runSetup(t, "--no-file-context")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "PreToolUse(Read|Bash): ") {
		t.Errorf("summary lists the skipped hook:\n%s", out)
	}
	assertMCPRegistered(t, claudeJSON)
	assertHooks(t, settings, wantRecall, nil)
}

func TestSetupReportsMisplacedFileHistoryHook(t *testing.T) {
	_, settings := setupSetupHome(t)
	body := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[` + fhEntry + `]}]}}`
	if err := os.WriteFile(settings, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runSetup(t)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "PreToolUse(Read|Bash): not active") {
		t.Errorf("summary claims the misplaced hook is active:\n%s", out)
	}
}

func TestSetupUninstallRemovesBoth(t *testing.T) {
	claudeJSON, settings := setupSetupHome(t)
	if _, err := runSetup(t); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // a second uninstall has nothing to do and still succeeds
		if _, err := runSetup(t, "--uninstall"); err != nil {
			t.Fatalf("uninstall %d: %v", i+1, err)
		}
		servers, _ := readClaudeJSON(t, claudeJSON)["mcpServers"].(map[string]any)
		if _, ok := servers["clio"]; ok {
			t.Fatal("MCP server still registered")
		}
		assertHooks(t, settings, nil, nil)
	}
}

func TestSetupRejectsUninstallWithNoFileContext(t *testing.T) {
	setupSetupHome(t)
	if _, err := runSetup(t, "--uninstall", "--no-file-context"); err == nil {
		t.Fatal("want an error for conflicting flags")
	}
}

func TestSetupNamesTheFailedStep(t *testing.T) {
	const bad = `{"truncated":`
	tests := []struct {
		name      string
		args      []string
		breakHook bool // corrupt settings.json (step 2) instead of .claude.json (step 1)
		want      []string
	}{
		{"install step 1", nil, false, []string{"setup failed at step 1 of 2 (MCP server)", "Step 2 (hooks) was not run"}},
		{"install step 2", nil, true, []string{"setup failed at step 2 of 2 (hooks)", "Step 1 completed", "clio uninstall-mcp"}},
		{"uninstall step 1", []string{"--uninstall"}, false, []string{"uninstall failed at step 1 of 2 (MCP server)", "Step 2 (hooks) was not run"}},
		{"uninstall step 2", []string{"--uninstall"}, true, []string{"uninstall failed at step 2 of 2 (hooks)", "Step 1 completed"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			claudeJSON, settings := setupSetupHome(t)
			broken := claudeJSON
			if tc.breakHook {
				broken = settings
			}
			if err := os.WriteFile(broken, []byte(bad), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := runSetup(t, tc.args...)
			if err == nil {
				t.Fatal("want an error")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error lacks %q: %v", want, err)
				}
			}
			if strings.Contains(out, "clio is set up") {
				t.Errorf("success summary printed on failure:\n%s", out)
			}
			if tc.name == "install step 1" {
				if _, err := os.Stat(settings); !os.IsNotExist(err) {
					t.Errorf("step 2 ran after step 1 failed: %v", err)
				}
			}
			if tc.name == "install step 2" {
				assertMCPRegistered(t, claudeJSON)
			}
		})
	}
}

func TestSetupFailureRerunCommandKeepsFlags(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		breakHook bool
		want      string
	}{
		{"step 1", nil, false, "run `clio setup` again"},
		{"step 1 no file context", []string{"--no-file-context"}, false, "run `clio setup --no-file-context` again"},
		{"step 2", nil, true, "run `clio setup` again"},
		{"step 2 no file context", []string{"--no-file-context"}, true, "run `clio setup --no-file-context` again"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			claudeJSON, settings := setupSetupHome(t)
			broken := claudeJSON
			if tc.breakHook {
				broken = settings
			}
			if err := os.WriteFile(broken, []byte(`{"truncated":`), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := runSetup(t, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error lacks %q: %v", tc.want, err)
			}
		})
	}
}

// setupCodexOnlyHome is a machine with Codex history and no ~/.claude directory.
func setupCodexOnlyHome(t *testing.T) (claudeJSON, claudeDir string) {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".codex", "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	stubClioExecutable(t)
	return filepath.Join(home, ".claude.json"), filepath.Join(home, ".claude")
}

func TestSetupWithoutClaudeCodeSkipsHooks(t *testing.T) {
	tests := []struct {
		args  []string
		rerun string
	}{
		{nil, "`clio setup`"},
		{[]string{"--no-file-context"}, "`clio setup --no-file-context`"},
	}
	for _, tc := range tests {
		t.Run(tc.rerun, func(t *testing.T) {
			claudeJSON, claudeDir := setupCodexOnlyHome(t)
			out, err := runSetup(t, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			want := "Indexing your Claude Code history…\n" +
				"Indexed 0 files, 0 messages.\n" +
				"Registered clio MCP server in " + claudeJSON + ".\n" +
				"\nclio is set up.\n" +
				`  MCP server "clio" in ` + claudeJSON + "\n" +
				"  Hooks: not installed. Claude Code was not found (no " + claudeDir + " directory).\n" +
				"After installing Claude Code, run " + tc.rerun + " again to add the hooks.\n" +
				"To remove: clio setup --uninstall\n"
			if out != want {
				t.Errorf("output = %q, want %q", out, want)
			}
			assertMCPRegistered(t, claudeJSON)
			if _, err := os.Lstat(claudeDir); !os.IsNotExist(err) {
				t.Errorf("setup created %s: %v", claudeDir, err)
			}
		})
	}
}

func TestSetupUninstallWithoutClaudeCode(t *testing.T) {
	claudeJSON, claudeDir := setupCodexOnlyHome(t)
	if _, err := runSetup(t, "--uninstall"); err != nil { // nothing installed yet
		t.Fatal(err)
	}
	// What setup leaves on such a machine: the MCP entry and no hooks.
	body := `{"mcpServers":{"clio":{"command":"/fake/bin/clio","args":["mcp"]}}}`
	if err := os.WriteFile(claudeJSON, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runSetup(t, "--uninstall")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Restart") {
		t.Errorf("restart hint without Claude Code: %q", out)
	}
	servers, _ := readClaudeJSON(t, claudeJSON)["mcpServers"].(map[string]any)
	if _, ok := servers["clio"]; ok {
		t.Fatal("MCP server still registered")
	}
	if _, err := os.Lstat(claudeDir); !os.IsNotExist(err) {
		t.Errorf("uninstall created %s: %v", claudeDir, err)
	}
}

// A release download keeps its asset name (clio-<os>-<arch>) unless the user
// renames it; setup must still recognise its own hooks, and only its own.
func TestSetupWithReleaseAssetName(t *testing.T) {
	_, settings := setupSetupHome(t)
	osExecutable = func() (string, error) { return "/dl/clio-darwin-arm64", nil } // restored by stubClioExecutable's cleanup

	body := `{"hooks":{` +
		`"SessionStart":[{"matcher":"startup","hooks":[{"type":"command","command":"/usr/bin/other-tool recall"}]}],` +
		`"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"/opt/x/clio-something file-history --hook"}]}]}}`
	if err := os.WriteFile(settings, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	foreignRecall := "/usr/bin/other-tool recall"
	foreignFileHistory := "/opt/x/clio-something file-history --hook"

	for i := 0; i < 2; i++ {
		out, err := runSetup(t)
		if err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
		if !strings.Contains(out, "PreToolUse(Read|Bash): clio file-history --hook") {
			t.Errorf("run %d: summary does not report the file-history hook as active:\n%s", i+1, out)
		}
	}
	assertHooks(t, settings,
		[]string{foreignRecall, "/dl/clio-darwin-arm64 recall"},
		[]string{foreignFileHistory, "/dl/clio-darwin-arm64 file-history --hook"})

	if _, err := runSetup(t, "--uninstall"); err != nil {
		t.Fatal(err)
	}
	assertHooks(t, settings, []string{foreignRecall}, []string{foreignFileHistory})
}

// Full-text pins: each restart hint belongs to the summary alone, and only when
// Claude Code is there to restart.
func TestSetupFullOutput(t *testing.T) {
	claudeJSON, settings := setupSetupHome(t)
	out, err := runSetup(t)
	if err != nil {
		t.Fatal(err)
	}
	want := "Indexing your Claude Code history…\n" +
		"Indexed 0 files, 0 messages.\n" +
		"Registered clio MCP server in " + claudeJSON + ".\n" +
		"Registered the recall SessionStart hook and the file-history PreToolUse(Read|Bash) hook in " + settings + ".\n" +
		"\nclio is set up.\n" +
		`  MCP server "clio" in ` + claudeJSON + "\n" +
		"  Hooks in " + settings + ":\n" +
		"    SessionStart: clio recall\n" +
		"    PreToolUse(Read|Bash): clio file-history --hook\n" +
		"Next: restart Claude Code.\n" +
		"To remove: clio setup --uninstall\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

// With ~/.claude but nothing under it to index, setup still registers everything.
func TestSetupWithoutHistory(t *testing.T) {
	claudeJSON, settings := setupSetupHome(t)
	if err := os.Remove(filepath.Join(filepath.Dir(settings), "projects")); err != nil {
		t.Fatal(err)
	}
	out, err := runSetup(t)
	if err != nil {
		t.Fatal(err)
	}
	want := "No conversation history yet, so nothing was indexed. The clio MCP server " +
		"that Claude Code starts indexes your conversations as they are written.\n" +
		"Registered clio MCP server in " + claudeJSON + ".\n"
	if !strings.HasPrefix(out, want) || !strings.Contains(out, "clio is set up.") {
		t.Errorf("output = %q, want prefix %q and the summary", out, want)
	}
	assertMCPRegistered(t, claudeJSON)
	assertHooks(t, settings, wantRecall, wantFileHistory)
}

// Neither Claude Code nor any history: fail and write nothing at all.
func TestSetupOnEmptyHomeChangesNothing(t *testing.T) {
	home, data := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", data)
	stubClioExecutable(t)
	out, err := runSetup(t)
	want := "nothing to set up: Claude Code was not found (no " + filepath.Join(home, ".claude") +
		" directory) and there is no conversation history to index; no changes were made"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if out != "" && !strings.HasPrefix(out, "Error:") && !strings.HasPrefix(out, "Usage:") {
		t.Errorf("unexpected output: %q", out)
	}
	for _, dir := range []string{home, data} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Errorf("setup wrote into %s: %v", dir, entries)
		}
	}
}

func TestSetupUninstallClosingLine(t *testing.T) {
	setupSetupHome(t)
	out, err := runSetup(t, "--uninstall")
	if err != nil {
		t.Fatal(err)
	}
	want := "clio is not registered; nothing to do.\n" +
		"clio hooks are not registered; nothing to do.\n" +
		"Nothing to remove. Your index was not touched.\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if _, err := runSetup(t); err != nil {
		t.Fatal(err)
	}
	out, err = runSetup(t, "--uninstall")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out, "\nYour index was kept. Restart Claude Code.\n") {
		t.Errorf("output after a real removal = %q", out)
	}
}
