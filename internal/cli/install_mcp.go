package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/linhn0617/clio/internal/claudeconfig"
	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/ingest"
	"github.com/linhn0617/clio/internal/lock"
)

const mcpServerName = "clio"

func newInstallMCPCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "install-mcp",
		Short: "Index history and register clio in ~/.claude.json",
		Long:  "Runs a full index first; only if that succeeds does it register clio in ~/.claude.json (atomic write with a .bak backup).",
		RunE: func(cmd *cobra.Command, args []string) error {
			// Phase 1: full ingest. On any failure we do NOT touch the config.
			projects, err := config.ClaudeProjectsDir()
			if err != nil {
				return err
			}
			if _, err := os.Stat(projects); err != nil && !nonDefaultSourceAvailable() {
				return bootstrapMissingSourcesError(projects, err)
			}
			if err := indexForInstall(cmd.Context(), os.Stdout, projects); err != nil {
				return err
			}
			// Phase 2: register in ~/.claude.json.
			if err := registerMCPServer(os.Stdout); err != nil {
				return err
			}
			fmt.Fprintln(os.Stdout, "Restart Claude Code, then ask it about your past conversations.")
			return nil
		},
	}
}

// indexForInstall is install-mcp's full ingest, shared with setup.
func indexForInstall(ctx context.Context, out io.Writer, projects string) error {
	dbPath, err := config.DBPath()
	if err != nil {
		return err
	}
	// If an MCP server is already running it owns the index; skip the
	// ingest (it's current) and go straight to the config write.
	lockPath, _ := config.LockPath()
	if lockPath != "" && lock.IsHeld(lockPath) {
		fmt.Fprintln(out, "clio mcp is already running and indexing; skipping initial index.")
		return nil
	}
	database, err := db.Open(dbPath)
	if err != nil {
		return err
	}
	defer database.Close()
	ing := ingest.NewWithBuiltinSources(database, stderrLogger())
	fmt.Fprintln(out, "Indexing your Claude Code history…")
	st, err := ing.IngestAll(ctx, projects, false)
	if err != nil {
		return fmt.Errorf("indexing failed, leaving ~/.claude.json untouched: %w", err)
	}
	fmt.Fprintf(out, "Indexed %d files, %d messages.\n", st.FilesScanned, st.MessagesAdded)
	return nil
}

// registerMCPServer writes clio's entry into ~/.claude.json and says so.
func registerMCPServer(out io.Writer) error {
	cfgPath, err := config.ClaudeConfigFile()
	if err != nil {
		return err
	}
	exe, err := osExecutable()
	if err != nil || exe == "" {
		exe = "clio" // fall back to PATH lookup
	}
	if err := claudeconfig.AddServer(cfgPath, mcpServerName, claudeconfig.ServerEntry{
		Command: exe,
		Args:    []string{"mcp"},
	}); err != nil {
		return fmt.Errorf("register MCP server: %w", err)
	}
	fmt.Fprintf(out, "Registered clio MCP server in %s.\n", cfgPath)
	return nil
}

func newUninstallMCPCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall-mcp",
		Short: "Remove clio from ~/.claude.json",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := uninstallMCP(os.Stdout)
			return err
		},
	}
}

// uninstallMCP removes clio's MCP entry, reporting whether there was one.
func uninstallMCP(out io.Writer) (removed bool, err error) {
	cfgPath, err := config.ClaudeConfigFile()
	if err != nil {
		return false, err
	}
	has, err := claudeconfig.HasServer(cfgPath, mcpServerName)
	if err != nil {
		return false, err
	}
	if !has {
		fmt.Fprintln(out, "clio is not registered; nothing to do.")
		return false, nil
	}
	if err := claudeconfig.RemoveServer(cfgPath, mcpServerName); err != nil {
		return false, err
	}
	fmt.Fprintln(out, "Removed clio MCP server from ~/.claude.json.")
	return true, nil
}
