package cli

import (
	"context"
	"errors"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"github.com/linhn0617/clio/internal/tui"
)

func newTUICmd() *cobra.Command {
	var source string
	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Browse and search history in an interactive dashboard",
		Long: "Launch a full-screen dashboard over your indexed history: live search, all " +
			"sessions, an activity overview, and question-answering, each with a session preview " +
			"pane. Read-only. Switch tabs with Tab/Shift-Tab and quit with Ctrl-C from any " +
			"tab, or with Esc when there is nothing to go back from; on the Browse and Activity tabs " +
			"you can also jump with 1-4 and quit with q (on Search and Ask those keys are query " +
			"text). PgUp and PgDn scroll the right pane. / on Browse filters by project, and " +
			"Enter on Activity and Ask opens the selected entry or conversation. Ctrl-R quits and prints " +
			"the command that reopens the selected session in its own tool.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSource(source); err != nil {
				return err
			}
			database, err := openAndCatchUp()
			if err != nil {
				return err
			}
			defer database.Close()

			// Cancel any in-flight view queries once the UI exits, so the deferred
			// Close doesn't block on a query still running on a large index.
			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()

			p := tea.NewProgram(tui.New(ctx, database, source),
				tea.WithContext(ctx),
				tea.WithAltScreen())
			final, err := p.Run()
			cancel()
			if err != nil && !errors.Is(err, tea.ErrProgramKilled) {
				return err
			}
			if m, ok := final.(tui.Model); ok && m.Resume() != "" {
				fmt.Fprintln(cmd.OutOrStdout(), m.Resume())
			}
			return nil
		},
	}
	addSourceFlag(cmd, &source)
	return cmd
}
