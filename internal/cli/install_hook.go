package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/linhn0617/clio/internal/claudeconfig"
	"github.com/linhn0617/clio/internal/config"
)

func newInstallHookCmd() *cobra.Command {
	var noFileContext bool
	cmd := &cobra.Command{
		Use:   "install-hook",
		Short: "Register clio's Claude Code hooks: recall at session start, file history before each Read or file-reading Bash command",
		Long: "Adds two Claude Code hooks to ~/.claude/settings.json: a SessionStart hook that runs " +
			"`clio recall` (each new session opens with the project's recent activity and where the " +
			"last session left off) and a PreToolUse hook on Read and Bash that runs `clio file-history --hook` " +
			"(Claude sees which past sessions touched a file before reading it; Bash calls only count when the command names an existing file under the working directory). Opt-in and separate " +
			"from install-mcp; re-running points both hooks at this clio binary and removes duplicates; preserves your existing hooks (atomic write; the " +
			"original is left intact on failure). --no-file-context registers only the recall hook.",
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if err := installHooks(out, noFileContext); err != nil {
				return err
			}
			fmt.Fprintln(out, "Restart Claude Code for the hooks to take effect.")
			return nil
		},
	}
	cmd.Flags().BoolVar(&noFileContext, "no-file-context", false, "Register only the SessionStart recall hook (skip the PreToolUse file-history hook)")
	return cmd
}

// hookExecutable is the binary the hooks will run. Install and uninstall find
// clio's hooks by its file name, so one they would not recognise is refused: each
// re-run would add another pair that uninstall cannot remove.
func hookExecutable() (string, error) {
	exe, err := osExecutable()
	if err != nil || exe == "" {
		return "clio", nil // fall back to PATH lookup
	}
	if !claudeconfig.IsClioName(exe) {
		return "", fmt.Errorf("cannot install clio's hooks from a program named %q: clio recognises its hooks by "+
			"the program's file name and could not update or remove these later. Rename the program to clio "+
			"(clio.exe on Windows) and run the command again; no changes were made", filepath.Base(exe))
	}
	return exe, nil
}

// installHooks is install-hook without its restart line, shared with setup.
func installHooks(out io.Writer, noFileContext bool) error {
	settingsPath, err := config.ClaudeSettingsFile()
	if err != nil {
		return err
	}
	exe, err := hookExecutable()
	if err != nil {
		return err
	}
	_, hadFile, err := claudeconfig.HasAnyClioHookEntries(settingsPath)
	if err != nil {
		return err
	}
	// The hook command runs through a shell, so a path with spaces must be
	// quoted; plain paths stay unquoted to keep existing installs identical.
	quoted := claudeconfig.ShellQuote(exe)
	fileHistoryCmd := quoted + " file-history --hook"
	if noFileContext {
		fileHistoryCmd = "" // also removes a previously installed file-history hook
	}
	// One mutation for both hooks: the settings .bak stays the pre-install
	// file and a failure leaves neither hook half-registered.
	res, err := claudeconfig.InstallHooks(settingsPath, quoted+" recall", fileHistoryCmd)
	if err != nil {
		return fmt.Errorf("register hooks: %w", err)
	}
	recall, fh := res.Recall, res.FileHistory
	var added []string
	if recall.Added {
		added = append(added, "the recall SessionStart hook")
	}
	if fh.Added {
		added = append(added, "the file-history PreToolUse(Read|Bash) hook")
	}
	removedFile := noFileContext && hadFile
	changed := res
	changed.Recall.Conditional = false // a remark on what is there, not a change
	switch {
	case len(added) > 0:
		fmt.Fprintf(out, "Registered %s in %s.\n", strings.Join(added, " and "), settingsPath)
	case !removedFile && changed == (claudeconfig.HookInstall{}):
		fmt.Fprintf(out, "clio hooks already registered in %s; nothing to add.\n", settingsPath)
	}
	if recall.Upgraded {
		fmt.Fprintln(out, "Upgraded the recall SessionStart hook (skips forked sessions; 10 s timeout).")
	}
	if fh.Upgraded {
		fmt.Fprintln(out, "Upgraded the file-history PreToolUse hook from Read to Read|Bash.")
	}
	if recall.Collapsed > 0 {
		fmt.Fprintf(out, "clio: collapsed %d duplicate recall entries.\n", recall.Collapsed)
	}
	if fh.Collapsed > 0 {
		fmt.Fprintf(out, "clio: collapsed %d duplicate file-history entries.\n", fh.Collapsed)
	}
	if fh.Misplaced != "" {
		fmt.Fprintf(out, "Warning: file-history hook is registered under matcher %q, which does not cover both Read and Bash; edit ~/.claude/settings.json to \"Read|Bash\" to enable Bash file context.\n", fh.Misplaced)
	}
	if fh.Pattern != "" {
		fmt.Fprintf(out, "Warning: clio cannot tell which tools the file-history matcher %q covers, because it reads only plain lists of names. "+
			"clio left it as it is; to be sure of every Read and Bash, change it to \"Read|Bash\" in ~/.claude/settings.json.\n", fh.Pattern)
	}
	if fh.Limited {
		fmt.Fprintln(out, "Warning: the file-history hook does not run on every Read and Bash: an entry with an \"if\" condition runs only when the condition matches. "+
			"clio left it as it is; to cover every Read and Bash, add an entry without \"if\" under \"Read|Bash\" in ~/.claude/settings.json.")
	}
	if recall.Conditional {
		fmt.Fprintln(out, "Note: every clio recall entry has an \"if\" condition, and Claude Code does not run SessionStart hooks that have one, so recall will not run. "+
			"clio left the entries as they are; to enable recall, add an entry without \"if\" in ~/.claude/settings.json.")
	}
	if n := recall.Updated + fh.Updated; n > 0 {
		fmt.Fprintf(out, "Updated %d clio hook(s) to %s.\n", n, exe)
	}
	if recall.Unquoted+fh.Unquoted > 0 {
		fmt.Fprintln(out, "Upgraded a clio hook whose binary path contained a space to the quoted current path.")
	}
	if removedFile {
		fmt.Fprintln(out, "Removed the file-history PreToolUse hook (--no-file-context).")
	}
	return nil
}

func newUninstallHookCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall-hook",
		Short: "Remove clio's SessionStart and PreToolUse hooks",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := uninstallHooks(cmd.OutOrStdout())
			return err
		},
	}
}

// uninstallHooks removes clio's hooks, reporting whether there were any.
func uninstallHooks(out io.Writer) (removed bool, err error) {
	settingsPath, err := config.ClaudeSettingsFile()
	if err != nil {
		return false, err
	}
	// Unscoped detection: an entry a user moved under another matcher would
	// never fire, but it is still ours to clean up.
	hasRecall, hasFile, err := claudeconfig.HasAnyClioHookEntries(settingsPath)
	if err != nil {
		return false, err
	}
	if !hasRecall && !hasFile {
		fmt.Fprintln(out, "clio hooks are not registered; nothing to do.")
		return false, nil
	}
	var kinds []string
	if hasRecall {
		kinds = append(kinds, "recall SessionStart")
	}
	if hasFile {
		kinds = append(kinds, "file-history PreToolUse")
	}
	if err := claudeconfig.RemoveClioHooks(settingsPath); err != nil {
		return false, err
	}
	fmt.Fprintf(out, "Removed the clio %s hook(s) from ~/.claude/settings.json.\n", strings.Join(kinds, " and "))
	return true, nil
}
