package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/linhn0617/clio/internal/search"
)

func newSearchCmd() *cobra.Command {
	var (
		since     string
		project   string
		role      string
		limit     int
		asJSON    bool
		inclTools bool
		touched   string
		tool      string
		ran       string
		source    string
	)
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Full-text search across all conversations",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSource(source); err != nil {
				return err
			}
			sinceTS, err := parseSince(since)
			if err != nil {
				return err
			}
			database, err := openAndCatchUp()
			if err != nil {
				return err
			}
			defer database.Close()

			results, relaxed, capped, err := search.SearchRelaxed(cmd.Context(), database, search.Options{
				Query:             strings.Join(args, " "),
				Since:             sinceTS,
				ProjectPrefix:     project,
				Role:              role,
				Limit:             limit,
				IncludeToolOutput: inclTools,
				Touched:           touched,
				Tool:              tool,
				Ran:               ran,
				Source:            source,
			})
			if err != nil {
				return err
			}

			return printSearchResults(os.Stdout, os.Stderr, results, relaxed, capped, asJSON)
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "Only results since this time (e.g. 7d, 2026-05-01)")
	cmd.Flags().StringVar(&project, "project", "", "Filter by project path prefix")
	cmd.Flags().StringVar(&role, "role", "", "Filter by role (user|assistant)")
	cmd.Flags().IntVar(&limit, "limit", 20, "Maximum number of results")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	cmd.Flags().BoolVar(&inclTools, "include-tool-output", false, "Include tool output in results")
	cmd.Flags().StringVar(&touched, "touched", "", "Only sessions whose tool calls touched this path prefix")
	cmd.Flags().StringVar(&tool, "tool", "", "Only sessions that used this tool (exact name)")
	cmd.Flags().StringVar(&ran, "ran", "", "Only sessions that ran a command containing this substring")
	addSourceFlag(cmd, &source)
	return cmd
}

const relaxedNotice = "no message contains all the terms; showing partial matches"

const cappedNotice = "results may be incomplete: words under 3 characters were matched only in the newest messages; add --since or --project, or use words of 3+ characters"

// printSearchResults keeps --json output a bare array, as scripts expect, so
// there the notices go to errOut.
func printSearchResults(out, errOut io.Writer, results []search.Result, relaxed, capped, asJSON bool) error {
	notices := out
	if asJSON {
		notices = errOut
	}
	if relaxed {
		fmt.Fprintln(notices, relaxedNotice)
	}
	if capped {
		fmt.Fprintln(notices, cappedNotice)
	}
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(results)
	}
	if len(results) == 0 {
		fmt.Fprintln(out, "no results")
		return nil
	}
	for _, r := range results {
		fmt.Fprintln(out, formatSearchResult(r))
	}
	return nil
}
