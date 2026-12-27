package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/claudeconfig"
)

// setupInstallHookHome points $HOME at a fresh temp dir, pre-creates
// ~/.claude (mutateLocked's atomic write needs the parent dir to already
// exist — it does not MkdirAll), and returns the ~/.claude/settings.json path
// that install-hook/uninstall-hook write to.
func setupInstallHookHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	return filepath.Join(home, ".claude", "settings.json")
}

// stubClioExecutable overrides osExecutable (internal/cli/common.go) so the
// SessionStart command clio writes is a stable, recognizable "clio" path
// instead of the go test binary's own path. Without this, install-hook's own
// isClioRecall() basename check (internal/claudeconfig/hooks.go) never
// matches a test binary, and idempotency can't be exercised end-to-end.
func stubClioExecutable(t *testing.T) {
	t.Helper()
	orig := osExecutable
	osExecutable = func() (string, error) { return "/fake/bin/clio", nil }
	t.Cleanup(func() { osExecutable = orig })
}

func runInstallHook(t *testing.T) error {
	t.Helper()
	cmd := newInstallHookCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	return cmd.Execute()
}

func readSettingsJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("settings not valid JSON: %v", err)
	}
	return m
}

func hookCommands(t *testing.T, root map[string]any) []string {
	t.Helper()
	hooks, _ := root["hooks"].(map[string]any)
	ss, _ := hooks["SessionStart"].([]any)
	var cmds []string
	for _, g := range ss {
		gm, ok := g.(map[string]any)
		if !ok {
			continue
		}
		hs, _ := gm["hooks"].([]any)
		for _, h := range hs {
			hm, ok := h.(map[string]any)
			if !ok {
				continue
			}
			if c, ok := hm["command"].(string); ok {
				cmds = append(cmds, c)
			}
		}
	}
	return cmds
}

// Case 5 (mirrors case 1): existing hooks and unrelated top-level keys survive
// untouched; only clio's recall hook is added.
func TestInstallHookPreservesExistingConfig(t *testing.T) {
	stubClioExecutable(t)
	settingsPath := setupInstallHookHome(t)
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := `{"theme":"dark","hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/opt/security-scan.sh"}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := runInstallHook(t); err != nil {
		t.Fatalf("install-hook failed: %v", err)
	}

	root := readSettingsJSON(t, settingsPath)
	if root["theme"] != "dark" {
		t.Error("unrelated top-level key 'theme' was lost")
	}
	cmds := hookCommands(t, root)
	foundExisting, foundClio := false, false
	for _, c := range cmds {
		if c == "/opt/security-scan.sh" {
			foundExisting = true
		}
		if c == "/fake/bin/clio recall" {
			foundClio = true
		}
	}
	if !foundExisting {
		t.Errorf("existing security-scan hook was lost; hooks=%v", cmds)
	}
	if !foundClio {
		t.Errorf("clio recall hook was not added; hooks=%v", cmds)
	}
}

// Case 5 (mirrors case 2): running install-hook twice must not duplicate the
// clio recall hook. Requires stubClioExecutable so both runs produce the same
// recognizable command string (see its doc comment).
func TestInstallHookIdempotent(t *testing.T) {
	stubClioExecutable(t)
	settingsPath := setupInstallHookHome(t)

	if err := runInstallHook(t); err != nil {
		t.Fatalf("first install-hook failed: %v", err)
	}
	if err := runInstallHook(t); err != nil {
		t.Fatalf("second install-hook failed: %v", err)
	}

	cmds := hookCommands(t, readSettingsJSON(t, settingsPath))
	count := 0
	for _, c := range cmds {
		if c == "/fake/bin/clio recall" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 clio recall hook after double install, got %d: %v", count, cmds)
	}
}

// Case 5 (mirrors install_mcp_test.go's TestBackupPersistsAfterSuccess): the
// shared mutateLocked backup now persists after a successful, content-changing
// write (2026-07 behavior change), pinned here for install-hook's
// settings.json path too.
func TestInstallHookBackupPersistsAfterSuccess(t *testing.T) {
	stubClioExecutable(t)
	settingsPath := setupInstallHookHome(t)
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/opt/security-scan.sh"}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := runInstallHook(t); err != nil {
		t.Fatalf("install-hook failed: %v", err)
	}

	got, err := os.ReadFile(settingsPath + ".bak")
	if err != nil {
		t.Fatalf("expected a persistent .bak after a content-changing install-hook run, got: %v", err)
	}
	if string(got) != orig {
		t.Fatalf(".bak content = %q, want pre-install content %q", got, orig)
	}
}

// Mirrors install_mcp_test.go's TestInstallMCPWriteFailureLeavesOriginalIntact:
// when the settings.json directory is not writable, install-hook must error
// out and leave the original file's bytes untouched. Also asserts (per the
// claudeconfig backup-only-after-success behavior pinned by
// claudeconfig_test.go's TestBackupNotWrittenOnRenameFailure) that a failed
// write does not leave behind a misleading .bak.
func TestInstallHookWriteFailureLeavesOriginalIntact(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root: directory permissions are not enforced")
	}
	stubClioExecutable(t)
	settingsPath := setupInstallHookHome(t)
	orig := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/opt/security-scan.sh"}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	claudeDir := filepath.Dir(settingsPath)
	if err := os.Chmod(claudeDir, 0o500); err != nil { // read+execute only, no write
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(claudeDir, 0o700) }) // let t.TempDir() clean up

	err := runInstallHook(t)
	if err == nil {
		t.Fatal("expected install-hook to fail when its config dir is not writable")
	}

	after, rerr := os.ReadFile(settingsPath)
	if rerr != nil {
		t.Fatalf("original settings file disappeared: %v", rerr)
	}
	if string(after) != orig {
		t.Fatalf("original settings was modified on write failure; before=%q after=%q", orig, after)
	}
	if _, err := os.Stat(settingsPath + ".bak"); !os.IsNotExist(err) {
		t.Fatal("a failed write must not create a .bak")
	}
}

// Case 6 (mirrors the install-mcp malformed-config case): a malformed existing
// ~/.claude/settings.json must be refused, not silently overwritten.
func TestInstallHookRefusesMalformedExistingConfig(t *testing.T) {
	stubClioExecutable(t)
	settingsPath := setupInstallHookHome(t)
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	bad := `{"hooks": {"SessionStart": [{"hooks":[{"type":"command"` // truncated, invalid JSON
	if err := os.WriteFile(settingsPath, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := runInstallHook(t); err == nil {
		t.Fatal("expected install-hook to error out on a malformed existing settings file")
	}

	after, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != bad {
		t.Fatalf("malformed settings file was modified instead of being left alone; before=%q after=%q", bad, after)
	}
}

// uninstall-hook: mirror check that it removes only clio's own hook.
func TestUninstallHookRemovesOnlyClio(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := `{"theme":"dark","hooks":{"SessionStart":[
		{"hooks":[{"type":"command","command":"/opt/security-scan.sh"}]},
		{"hooks":[{"type":"command","command":"/fake/bin/clio recall"}]}
	]}}`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := newUninstallHookCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("uninstall-hook failed: %v", err)
	}

	root := readSettingsJSON(t, settingsPath)
	if root["theme"] != "dark" {
		t.Error("unrelated top-level key 'theme' was lost")
	}
	cmds := hookCommands(t, root)
	for _, c := range cmds {
		if c == "/fake/bin/clio recall" {
			t.Fatal("clio recall hook not removed")
		}
	}
	found := false
	for _, c := range cmds {
		if c == "/opt/security-scan.sh" {
			found = true
		}
	}
	if !found {
		t.Error("unrelated security-scan hook was wrongly removed")
	}
}

func preToolUseCommands(t *testing.T, root map[string]any) []string {
	t.Helper()
	hooks, _ := root["hooks"].(map[string]any)
	pt, _ := hooks["PreToolUse"].([]any)
	var cmds []string
	for _, g := range pt {
		gm, ok := g.(map[string]any)
		if !ok {
			continue
		}
		hs, _ := gm["hooks"].([]any)
		for _, h := range hs {
			if c, ok := h.(map[string]any)["command"].(string); ok {
				cmds = append(cmds, c)
			}
		}
	}
	return cmds
}

// install-hook registers both hooks by default; --no-file-context keeps only recall.
func TestInstallHookRegistersBothAndNoFileContextFlag(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	stubClioExecutable(t)
	if err := runInstallHook(t); err != nil {
		t.Fatal(err)
	}
	root := readSettingsJSON(t, settingsPath)
	if got := hookCommands(t, root); len(got) != 1 || got[0] != "/fake/bin/clio recall" {
		t.Fatalf("SessionStart commands = %v", got)
	}
	if got := preToolUseCommands(t, root); len(got) != 1 || got[0] != "/fake/bin/clio file-history --hook" {
		t.Fatalf("PreToolUse commands = %v", got)
	}

	settingsPath2 := setupInstallHookHome(t)
	cmd := newInstallHookCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--no-file-context"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	root2 := readSettingsJSON(t, settingsPath2)
	if len(hookCommands(t, root2)) != 1 || len(preToolUseCommands(t, root2)) != 0 {
		t.Fatalf("--no-file-context should register only recall: ss=%v pt=%v", hookCommands(t, root2), preToolUseCommands(t, root2))
	}

	// Opting out after a full install removes the file-history hook again.
	cmd = newInstallHookCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--no-file-context"})
	t.Setenv("HOME", filepath.Dir(filepath.Dir(settingsPath)))
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := preToolUseCommands(t, readSettingsJSON(t, settingsPath)); len(got) != 0 {
		t.Fatalf("--no-file-context on a full install must remove the hook, got %v", got)
	}
}

// A settings file from an older clio (recall only) gains just the PreToolUse hook.
func TestInstallHookUpgradesRecallOnlyConfig(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	stubClioExecutable(t)
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/fake/bin/clio recall"}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runInstallHook(t); err != nil {
		t.Fatal(err)
	}
	root := readSettingsJSON(t, settingsPath)
	if got := hookCommands(t, root); len(got) != 1 {
		t.Fatalf("SessionStart must stay a single clio entry, got %v", got)
	}
	if got := preToolUseCommands(t, root); len(got) != 1 {
		t.Fatalf("PreToolUse hook should be added once, got %v", got)
	}
	// The pre-matcher recall entry is upgraded in place.
	g := root["hooks"].(map[string]any)["SessionStart"].([]any)[0].(map[string]any)
	h := g["hooks"].([]any)[0].(map[string]any)
	if g["matcher"] != "startup|resume|clear|compact" || h["timeout"] != float64(10) {
		t.Fatalf("legacy recall entry not upgraded: %v", g)
	}
}

// Re-running install-hook over a pre-matcher recall entry says it upgraded it.
func TestInstallHookReportsRecallUpgrade(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	stubClioExecutable(t)
	orig := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/fake/bin/clio recall"}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd := newInstallHookCmd()
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--no-file-context"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Upgraded the recall SessionStart hook") || strings.Contains(out.String(), "nothing to add") {
		t.Fatalf("install-hook output should report the upgrade:\n%s", out.String())
	}
}

// Re-running install-hook over a matcher:"Read" file-history entry upgrades it to Read|Bash.
func TestInstallHookReportsFileHistoryMatcherUpgrade(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	stubClioExecutable(t)
	orig := `{"hooks":{"SessionStart":[{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"/fake/bin/clio recall","timeout":10}]}],` +
		`"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"/fake/bin/clio file-history --hook","timeout":10}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd := newInstallHookCmd()
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "from Read to Read|Bash") || strings.Contains(out.String(), "nothing to add") {
		t.Fatalf("install-hook output should report the matcher upgrade:\n%s", out.String())
	}
	after, _ := os.ReadFile(settingsPath)
	if !strings.Contains(string(after), `"matcher": "Read|Bash"`) && !strings.Contains(string(after), `"matcher":"Read|Bash"`) {
		t.Fatalf("settings not upgraded:\n%s", after)
	}
}

// A Read|Bash entry already exists and a shared Read group holds a leftover clio
// entry: the leftover is dropped, and nothing is reported as upgraded.
func TestInstallHookNoUpgradeMessageWhenNothingRetargeted(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	stubClioExecutable(t)
	orig := `{"hooks":{"SessionStart":[{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"/fake/bin/clio recall","timeout":10}]}],` +
		`"PreToolUse":[{"matcher":"Read|Bash","hooks":[{"type":"command","command":"/fake/bin/clio file-history --hook","timeout":10}]},` +
		`{"matcher":"Read","hooks":[{"type":"command","command":"/opt/gate.sh"},{"type":"command","command":"/fake/bin/clio file-history --hook"}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd := newInstallHookCmd()
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Upgraded the file-history") || !strings.Contains(out.String(), "collapsed 1 duplicate") {
		t.Fatalf("a leftover is collapsed, not upgraded:\n%s", out.String())
	}
}

// install-hook never touches ~/.claude.json's MCP registration.
func TestInstallHookLeavesClaudeJSONUntouched(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	stubClioExecutable(t)
	claudeJSON := filepath.Join(filepath.Dir(filepath.Dir(settingsPath)), ".claude.json")
	orig := []byte(`{"mcpServers":{"other":{"command":"/x/other"}},"numStartups":3}`)
	if err := os.WriteFile(claudeJSON, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runInstallHook(t); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(claudeJSON)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(orig) {
		t.Fatalf("~/.claude.json changed:\n%s", after)
	}
}

// A clio entry parked under another matcher never fires but must still be removable.
func TestUninstallHookRemovesEntryUnderOtherMatcher(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/fake/bin/clio file-history --hook"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newUninstallHookCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := preToolUseCommands(t, readSettingsJSON(t, settingsPath)); len(got) != 0 {
		t.Fatalf("misplaced clio entry should still be removed, got %v", got)
	}
}

func TestUninstallHookRemovesBothHooks(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := `{"hooks":{
		"SessionStart":[{"hooks":[{"type":"command","command":"/fake/bin/clio recall"}]}],
		"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"/opt/gate.sh"},{"type":"command","command":"/fake/bin/clio file-history --hook","timeout":10}]}]
	}}`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newUninstallHookCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	root := readSettingsJSON(t, settingsPath)
	if got := preToolUseCommands(t, root); len(got) != 1 || got[0] != "/opt/gate.sh" {
		t.Fatalf("only the foreign PreToolUse hook should remain, got %v", got)
	}
	if got := hookCommands(t, root); len(got) != 0 {
		t.Fatalf("SessionStart clio entry should be gone, got %v", got)
	}
}

func TestInstallHookQuotesExecutablePathWithSpaces(t *testing.T) {
	settings := setupInstallHookHome(t)
	orig := osExecutable
	osExecutable = func() (string, error) { return "/Users/me/My Tools/clio", nil }
	t.Cleanup(func() { osExecutable = orig })

	for i := 0; i < 2; i++ { // second run must recognise the quoted entries
		if err := runInstallHook(t); err != nil {
			t.Fatal(err)
		}
	}
	cmds := hookCommands(t, readSettingsJSON(t, settings))
	if len(cmds) != 1 || cmds[0] != `'/Users/me/My Tools/clio' recall` {
		t.Fatalf("SessionStart commands = %q", cmds)
	}
	if has, _ := claudeconfig.HasPreToolUseReadHook(settings); !has {
		t.Fatal("file-history hook not registered")
	}

	cmd := newUninstallHookCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if hasR, hasF, _ := claudeconfig.HasAnyClioHookEntries(settings); hasR || hasF {
		t.Fatalf("uninstall left hooks behind (recall=%v file=%v)", hasR, hasF)
	}
}

// An older install wrote a space-containing binary path unquoted: re-running
// install-hook repairs that entry to the quoted current path (one entry, not two),
// and uninstall-hook removes it.
func TestInstallHookRepairsUnquotedSpacePath(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	orig := osExecutable
	osExecutable = func() (string, error) { return "/Users/me/My Tools/clio", nil }
	t.Cleanup(func() { osExecutable = orig })
	broken := `{"hooks":{"SessionStart":[{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"/Users/me/My Tools/clio recall","timeout":10}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runInstallHook(t); err != nil {
		t.Fatal(err)
	}
	got := hookCommands(t, readSettingsJSON(t, settingsPath))
	if len(got) != 1 || got[0] != `'/Users/me/My Tools/clio' recall` {
		t.Fatalf("SessionStart commands = %q, want one quoted entry", got)
	}
	cmd := newUninstallHookCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := hookCommands(t, readSettingsJSON(t, settingsPath)); len(got) != 0 {
		t.Fatalf("uninstall left %q", got)
	}
}

// Repairing a broken unquoted entry is reported as an upgrade, not "nothing to add".
func TestInstallHookReportsUnquotedRepair(t *testing.T) {
	settingsPath := setupInstallHookHome(t)
	orig := osExecutable
	osExecutable = func() (string, error) { return "/Users/me/My Tools/clio", nil }
	t.Cleanup(func() { osExecutable = orig })
	broken := `{"hooks":{"SessionStart":[{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"/Users/me/My Tools/clio recall","timeout":10}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd := newInstallHookCmd()
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--no-file-context"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Upgraded") || strings.Contains(out.String(), "nothing to add") {
		t.Fatalf("install-hook output should report the repair:\n%s", out.String())
	}
}

// runInstallOver writes settings (PreToolUse groups JSON) and returns install-hook's output.
func runInstallOver(t *testing.T, pt string) (out string, settings string) {
	t.Helper()
	settingsPath := setupInstallHookHome(t)
	stubClioExecutable(t)
	body := `{"hooks":{"SessionStart":[{"matcher":"startup|resume|clear|compact","hooks":[{"type":"command","command":"/fake/bin/clio recall","timeout":10}]}]`
	if pt != "" {
		body += `,"PreToolUse":` + pt
	}
	if err := os.WriteFile(settingsPath, []byte(body+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	cmd := newInstallHookCmd()
	cmd.SetOut(&sb)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(settingsPath)
	return sb.String(), string(after)
}

const fhEntry = `{"type":"command","command":"/fake/bin/clio file-history --hook","timeout":10}`

func TestInstallHookWarnsWhenMatcherDoesNotCoverReadAndBash(t *testing.T) {
	for _, m := range []string{"Read|Edit", "Bash", "Rea", "Edit"} {
		out, after := runInstallOver(t, `[{"matcher":"`+m+`","hooks":[`+fhEntry+`]}]`)
		want := `file-history hook is registered under matcher "` + m + `", which does not cover both Read and Bash; edit ~/.claude/settings.json to "Read|Bash" to enable Bash file context`
		if !strings.Contains(out, want) {
			t.Errorf("matcher %q: missing warning\n%s", m, out)
		}
		if strings.Contains(out, "Registered") || strings.Contains(after, `"Read|Bash"`) {
			t.Errorf("matcher %q: nothing may be added\n%s\n%s", m, out, after)
		}
	}
}

func TestInstallHookQuietWhenMatcherCoversBoth(t *testing.T) {
	for _, m := range []string{"*", "Read, Bash", "Read|Bash"} {
		out, _ := runInstallOver(t, `[{"matcher":"`+m+`","hooks":[`+fhEntry+`]}]`)
		if !strings.Contains(out, "nothing to add") || strings.Contains(out, "does not cover") || strings.Contains(out, "Upgraded") {
			t.Errorf("matcher %q: want a plain 'nothing to add':\n%s", m, out)
		}
	}
}

func TestInstallHookReportsRealMutations(t *testing.T) {
	// Shared Read group: the file is rewritten, so it must not claim nothing changed.
	out, _ := runInstallOver(t, `[{"matcher":"Read","hooks":[{"type":"command","command":"/opt/gate.sh"},`+fhEntry+`]}]`)
	if !strings.Contains(out, "Upgraded the file-history") || strings.Contains(out, "nothing to add") {
		t.Errorf("mixed Read group move:\n%s", out)
	}
	// Duplicates collapse.
	out, _ = runInstallOver(t, `[{"matcher":"*","hooks":[`+fhEntry+`]},{"matcher":"Read|Bash","hooks":[`+fhEntry+`]}]`)
	if !strings.Contains(out, "collapsed 1 duplicate file-history entries") || strings.Contains(out, "nothing to add") {
		t.Errorf("duplicate collapse:\n%s", out)
	}
	// No clio file-history entry at all.
	out, _ = runInstallOver(t, `[{"matcher":"Bash","hooks":[{"type":"command","command":"/opt/other.sh"}]}]`)
	if !strings.Contains(out, "Registered the file-history PreToolUse(Read|Bash) hook") {
		t.Errorf("fresh file-history add:\n%s", out)
	}
}

const recallIfEntry = `{"type":"command","if":"x","command":"/fake/bin/clio recall","timeout":10}`

// What a pattern covers is unknown to clio, so it neither says the hook misses
// Read or Bash nor that all is well, and leaves the matcher.
func TestInstallHookAndSetupSayWhenMatcherIsAPattern(t *testing.T) {
	const unknown = "clio cannot tell which tools the file-history matcher \"^(Read|Bash)$\" covers"
	fhIf := `{"type":"command","if":"Read(*.ts)","command":"/fake/bin/clio file-history --hook"}`
	for _, pt := range []string{
		`[{"matcher":"^(Read|Bash)$","hooks":[` + fhEntry + `]}]`,
		`[{"matcher":"Edit","hooks":[` + fhEntry + `]},{"matcher":"^(Read|Bash)$","hooks":[` + fhEntry + `]}]`,
		`[{"matcher":"Read","hooks":[` + fhIf + `]},{"matcher":"^(Read|Bash)$","hooks":[` + fhEntry + `]}]`,
	} {
		out, after := runInstallOver(t, pt)
		if !strings.Contains(out, unknown) || strings.Contains(out, "does not") || strings.Contains(out, "Upgraded") {
			t.Errorf("%s: install-hook output:\n%s", pt, out)
		}
		if !strings.Contains(after, `"^(Read|Bash)$"`) || strings.Contains(after, `"Read|Bash"`) {
			t.Errorf("%s: matcher changed:\n%s", pt, after)
		}

		_, settings := setupSetupHome(t)
		if err := os.WriteFile(settings, []byte(`{"hooks":{"PreToolUse":`+pt+`}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := runSetup(t)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, unknown) || strings.Contains(out, "not active") || strings.Contains(out, "limited by") ||
			!strings.Contains(out, "    PreToolUse(Read|Bash): clio cannot tell which tools the matcher covers (see the warning above)\n") {
			t.Errorf("%s: setup output:\n%s", pt, out)
		}
	}
	// Name lists that cover both leave nothing unknown.
	out, _ := runInstallOver(t, `[{"matcher":"^Edit","hooks":[`+fhEntry+`]},{"matcher":"Read|Bash","hooks":[`+fhEntry+`]}]`)
	if !strings.Contains(out, "nothing to add") || strings.Contains(out, "Warning") {
		t.Errorf("Read|Bash beside a pattern:\n%s", out)
	}
}

// Recall entries that all have an "if" are left alone, but not passed off as unconditional.
func TestInstallHookAndSetupSayWhenRecallIsConditional(t *testing.T) {
	const note = "Note: every clio recall entry has an \"if\" condition, and Claude Code does not run SessionStart hooks that have one, so recall will not run. " +
		"clio left the entries as they are; to enable recall, add an entry without \"if\" in ~/.claude/settings.json.\n"
	plain := `{"type":"command","command":"/fake/bin/clio recall","timeout":10}`
	for ss, conditional := range map[string]bool{
		`[{"matcher":"startup","hooks":[` + recallIfEntry + `]}]`:                                              true,
		`[{"hooks":[` + recallIfEntry + `,` + recallIfEntry + `]}]`:                                            true,
		`[{"matcher":"startup","hooks":[` + recallIfEntry + `]},{"matcher":"resume","hooks":[` + plain + `]}]`: false,
	} {
		_, settings := setupSetupHome(t)
		body := `{"hooks":{"SessionStart":` + ss + `,"PreToolUse":[{"matcher":"Read|Bash","hooks":[` + fhEntry + `]}]}}`
		if err := os.WriteFile(settings, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		before := readSettingsJSON(t, settings)
		var sb strings.Builder
		cmd := newInstallHookCmd()
		cmd.SetArgs(nil)
		cmd.SetOut(&sb)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(sb.String(), note); got != conditional || !strings.Contains(sb.String(), "nothing to add") {
			t.Errorf("%s: install-hook output:\n%s", ss, sb.String())
		}
		out, err := runSetup(t)
		if err != nil {
			t.Fatal(err)
		}
		line := "    SessionStart: clio recall\n"
		if conditional {
			line = "    SessionStart: not active, because every clio recall entry has an \"if\" condition (see the note above)\n"
		}
		if strings.Contains(out, note) != conditional || !strings.Contains(out, line) {
			t.Errorf("%s: setup output:\n%s", ss, out)
		}
		if after := readSettingsJSON(t, settings); !reflect.DeepEqual(after, before) {
			t.Errorf("%s: settings changed to %v", ss, after)
		}
	}
}
