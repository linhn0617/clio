package cli

import (
	"fmt"
	"io"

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
			"file-history hooks to ~/.claude/settings.json. Safe to re-run. --uninstall removes the " +
			"MCP server and the hooks, and keeps the index.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if uninstall {
				return runSetupUninstall(cmd)
			}
			return runSetupInstall(cmd, noFileContext)
		},
	}
	cmd.Flags().BoolVar(&noFileContext, "no-file-context", false, "Register only the SessionStart recall hook (skip the PreToolUse file-history hook)")
	cmd.Flags().BoolVar(&uninstall, "uninstall", false, "Remove the MCP server and both hooks (the index is kept)")
	cmd.MarkFlagsMutuallyExclusive("uninstall", "no-file-context")
	return cmd
}

// runSetupStep runs one of the standalone install/uninstall commands as a part
// of setup, so both entry points share one implementation.
func runSetupStep(parent, step *cobra.Command) error {
	step.SetContext(parent.Context())
	step.SetOut(parent.OutOrStdout())
	step.SetErr(parent.ErrOrStderr())
	return step.RunE(step, nil)
}

func runSetupInstall(cmd *cobra.Command, noFileContext bool) error {
	if err := runSetupStep(cmd, newInstallMCPCmd()); err != nil {
		return fmt.Errorf("setup failed at step 1 of 2 (MCP server): %w\n"+
			"Step 2 (hooks) was not run. Fix the cause and run `clio setup` again", err)
	}

	hooks := newInstallHookCmd()
	if noFileContext {
		if err := hooks.Flags().Set("no-file-context", "true"); err != nil {
			return err
		}
	}
	if err := runSetupStep(cmd, hooks); err != nil {
		return fmt.Errorf("setup failed at step 2 of 2 (hooks): %w\n"+
			"Step 1 completed: the MCP server is registered. Fix the cause and run `clio setup` again, "+
			"or undo step 1 with `clio uninstall-mcp`", err)
	}
	return printSetupSummary(cmd.OutOrStdout(), noFileContext)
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
	fmt.Fprintf(out, "\nclio is set up.\n  MCP server %q in %s\n  Hooks in %s:\n    SessionStart: clio recall\n",
		mcpServerName, cfgPath, settingsPath)
	if !noFileContext {
		// An entry the user moved under another matcher is left alone by
		// install-hook, so report what is in the file, not what was asked for.
		active, err := claudeconfig.HasPreToolUseReadHook(settingsPath)
		if err != nil {
			return err
		}
		if active {
			fmt.Fprintln(out, "    PreToolUse(Read|Bash): clio file-history --hook")
		} else {
			fmt.Fprintln(out, "    PreToolUse(Read|Bash): not active (see the warning above)")
		}
	}
	fmt.Fprintln(out, "Next: restart Claude Code.\nTo remove: clio setup --uninstall")
	return nil
}

func runSetupUninstall(cmd *cobra.Command) error {
	if err := runSetupStep(cmd, newUninstallMCPCmd()); err != nil {
		return fmt.Errorf("uninstall failed at step 1 of 2 (MCP server): %w\n"+
			"Step 2 (hooks) was not run. Fix the cause and run `clio setup --uninstall` again", err)
	}
	if err := runSetupStep(cmd, newUninstallHookCmd()); err != nil {
		return fmt.Errorf("uninstall failed at step 2 of 2 (hooks): %w\n"+
			"Step 1 completed: the MCP server is not registered. Fix the cause and run `clio setup --uninstall` again", err)
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Your index was kept. Restart Claude Code.")
	return nil
}
