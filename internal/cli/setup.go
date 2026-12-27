package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/linhn0617/clio/internal/claudeconfig"
	"github.com/linhn0617/clio/internal/config"
)

func newSetupCmd() *cobra.Command {
	var noFileContext, uninstall bool
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Set up clio in one step: index, register the MCP server and install both hooks",
		Long: "Does what `clio install-mcp` and then `clio install-hook` do: indexes your history, " +
			"registers clio in ~/.claude.json, and adds the SessionStart recall and PreToolUse " +
			"file-history hooks to ~/.claude/settings.json. The hooks are skipped when ~/.claude does " +
			"not exist. When no history directory exists yet, nothing is indexed; if there is no ~/.claude " +
			"either, setup changes nothing and fails. Safe to re-run: existing hooks are pointed at this " +
			"clio binary. --uninstall removes the MCP server and the hooks, and keeps " +
			"the index.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if uninstall {
				return runSetupUninstall(cmd)
			}
			return runSetupInstall(cmd, noFileContext)
		},
	}
	cmd.Flags().BoolVar(&noFileContext, "no-file-context", false, "Register only the SessionStart recall hook (also removes a file-history hook installed earlier)")
	cmd.Flags().BoolVar(&uninstall, "uninstall", false, "Remove the MCP server and both hooks (the index is kept)")
	cmd.MarkFlagsMutuallyExclusive("uninstall", "no-file-context")
	return cmd
}

// missingClaudeCodeDir returns the directory Claude Code keeps its settings in
// when it does not exist, and "" when it does.
func missingClaudeCodeDir() (string, error) {
	settingsPath, err := config.ClaudeSettingsFile()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(settingsPath)
	// Lstat: a dangling ~/.claude link is a broken install, not an absent one,
	// so it still reaches the hook step and fails there.
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return dir, nil
	}
	return "", nil
}

func runSetupInstall(cmd *cobra.Command, noFileContext bool) error {
	rerun := "clio setup"
	if noFileContext {
		rerun += " --no-file-context"
	}
	out := cmd.OutOrStdout()
	// Before step 1, so a refusal leaves nothing half done.
	if _, err := hookExecutable(); err != nil {
		return err
	}
	missing, err := missingClaudeCodeDir()
	if err != nil {
		return err
	}
	if err := setupMCP(cmd.Context(), out, missing); err != nil {
		if errors.Is(err, errNothingToSetUp) {
			return err
		}
		return fmt.Errorf("setup failed at step 1 of 2 (MCP server): %w\n"+
			"Step 2 (hooks) was not run. Fix the cause and run `%s` again", err, rerun)
	}

	if missing != "" {
		return printSetupSummaryWithoutHooks(out, missing, rerun)
	}

	if err := installHooks(out, noFileContext); err != nil {
		return fmt.Errorf("setup failed at step 2 of 2 (hooks): %w\n"+
			"Step 1 completed: the MCP server is registered. Fix the cause and run `%s` again, "+
			"or undo step 1 with `clio uninstall-mcp`", err, rerun)
	}
	return printSetupSummary(out, noFileContext)
}

var errNothingToSetUp = errors.New("nothing to set up")

// setupMCP is setup's first step. Unlike install-mcp it accepts a machine with no
// conversation history yet: there is nothing to index, but the server is still
// worth registering when Claude Code is there to start it. Without Claude Code
// (missingDir != "") and without history, it writes nothing.
func setupMCP(ctx context.Context, out io.Writer, missingDir string) error {
	projects, err := config.ClaudeProjectsDir()
	if err != nil {
		return err
	}
	_, statErr := os.Stat(projects)
	switch {
	case statErr == nil || nonDefaultSourceAvailable():
		if err := indexForInstall(ctx, out, projects); err != nil {
			return err
		}
	case !errors.Is(statErr, fs.ErrNotExist):
		return bootstrapMissingSourcesError(projects, statErr)
	case missingDir != "":
		return fmt.Errorf("%w: Claude Code was not found (no %s directory) and there is no "+
			"conversation history to index; no changes were made", errNothingToSetUp, missingDir)
	default:
		// The MCP server indexes on start and rescans every minute, so history
		// written after this point needs no command.
		fmt.Fprintln(out, "No conversation history yet, so nothing was indexed. The clio MCP server "+
			"that Claude Code starts indexes your conversations as they are written.")
	}
	return registerMCPServer(out)
}

func printSetupSummary(out io.Writer, noFileContext bool) error {
	cfgPath, err := config.ClaudeConfigFile()
	if err != nil {
		return err
	}
	settingsPath, err := config.ClaudeSettingsFile()
	if err != nil {
		return err
	}
	recallConditional, err := claudeconfig.RecallConditional(settingsPath)
	if err != nil {
		return err
	}
	recall := "clio recall"
	if recallConditional {
		recall = "not active, because every clio recall entry has an \"if\" condition (see the note above)"
	}
	fmt.Fprintf(out, "\nclio is set up.\n  MCP server %q in %s\n  Hooks in %s:\n    SessionStart: %s\n",
		mcpServerName, cfgPath, settingsPath, recall)
	if !noFileContext {
		// An entry the user moved under another matcher stays there, and
		// installHooks has just warned about it: report what is in the file,
		// not what was asked for.
		coverage, err := claudeconfig.FileHistoryCoverage(settingsPath)
		if err != nil {
			return err
		}
		switch coverage {
		case claudeconfig.Covered:
			fmt.Fprintln(out, "    PreToolUse(Read|Bash): clio file-history --hook")
		case claudeconfig.Unknown:
			fmt.Fprintln(out, "    PreToolUse(Read|Bash): clio cannot tell which tools the matcher covers (see the warning above)")
		case claudeconfig.Limited:
			fmt.Fprintln(out, "    PreToolUse(Read|Bash): limited by an \"if\" condition (see the warning above)")
		default:
			fmt.Fprintln(out, "    PreToolUse(Read|Bash): not active (see the warning above)")
		}
	}
	fmt.Fprintln(out, "Next: restart Claude Code.\nTo remove: clio setup --uninstall")
	return nil
}

func printSetupSummaryWithoutHooks(out io.Writer, claudeDir, rerun string) error {
	cfgPath, err := config.ClaudeConfigFile()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\nclio is set up.\n  MCP server %q in %s\n"+
		"  Hooks: not installed. Claude Code was not found (no %s directory).\n"+
		"After installing Claude Code, run `%s` again to add the hooks.\n"+
		"To remove: clio setup --uninstall\n",
		mcpServerName, cfgPath, claudeDir, rerun)
	return nil
}

func runSetupUninstall(cmd *cobra.Command) error {
	out := cmd.OutOrStdout()
	removedMCP, err := uninstallMCP(out)
	if err != nil {
		return fmt.Errorf("uninstall failed at step 1 of 2 (MCP server): %w\n"+
			"Step 2 (hooks) was not run. Fix the cause and run `clio setup --uninstall` again", err)
	}
	removedHooks, err := uninstallHooks(out)
	if err != nil {
		return fmt.Errorf("uninstall failed at step 2 of 2 (hooks): %w\n"+
			"Step 1 completed: the MCP server is not registered. Fix the cause and run `clio setup --uninstall` again", err)
	}
	if !removedMCP && !removedHooks {
		fmt.Fprintln(out, "Nothing to remove. Your index was not touched.")
		return nil
	}
	missing, err := missingClaudeCodeDir()
	if err != nil {
		return err
	}
	if missing != "" {
		fmt.Fprintln(out, "Your index was kept.")
		return nil
	}
	fmt.Fprintln(out, "Your index was kept. Restart Claude Code.")
	return nil
}
