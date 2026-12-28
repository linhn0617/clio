package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/ingest"
	"github.com/linhn0617/clio/internal/lock"
	"github.com/linhn0617/clio/internal/model"
	"github.com/linhn0617/clio/internal/registry"
	"github.com/linhn0617/clio/internal/sessions"
)

// forgetListed bounds how many sessions are listed before the question.
const forgetListed = 20

type forgetOpts struct {
	id, project, undo         string
	list, dryRun, yes, vacuum bool
}

func newForgetCmd() *cobra.Command {
	var o forgetOpts
	cmd := &cobra.Command{
		Use:   "forget [session-uuid-or-prefix]",
		Short: "Delete chosen sessions from the index and keep them out",
		Long: `Delete one session, or every indexed session of a project, from clio's index,
together with its subagents, and keep it from being indexed again. Transcripts are
never touched. Later sessions in the same project are indexed as usual.

Deleted text can stay in the database file until it is rebuilt: add --vacuum, or run
'clio forget --vacuum' on its own afterwards. That needs free disk space of up to about
twice the size of the index.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				if strings.TrimSpace(args[0]) == "" {
					return sessions.ErrEmptyID
				}
				o.id = args[0]
			}
			if cmd.Flags().Changed("project") && strings.TrimSpace(o.project) == "" {
				return errors.New("--project needs a path")
			}
			if cmd.Flags().Changed("undo") && o.undo == "" {
				return errors.New("--undo needs a full session id")
			}
			modes := 0
			for _, on := range []bool{o.id != "", o.project != "", o.undo != "", o.list} {
				if on {
					modes++
				}
			}
			if modes > 1 || modes == 0 && !o.vacuum {
				return errors.New("give one of: a session id, --project, --undo, --list")
			}
			if (o.list || o.undo != "") && (o.dryRun || o.yes || o.vacuum) || modes == 0 && o.dryRun {
				return errors.New("--dry-run, --yes and --vacuum go with a session id or --project")
			}
			return runForget(cmd.Context(), o, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&o.project, "project", "", "Forget every indexed session of this project path (and anything beneath)")
	cmd.Flags().BoolVar(&o.dryRun, "dry-run", false, "List what would be deleted; delete nothing")
	cmd.Flags().BoolVarP(&o.yes, "yes", "y", false, "Do not ask")
	cmd.Flags().BoolVar(&o.vacuum, "vacuum", false, "Rebuild the database file so that no deleted conversation text stays in it")
	cmd.Flags().BoolVar(&o.list, "list", false, "List the ids of forgotten sessions")
	cmd.Flags().StringVar(&o.undo, "undo", "", "Let this session (full id) be indexed again")
	return cmd
}

// forgetLockError refuses while an MCP server runs: one from an older version does not
// know the forgotten list and would index the session again.
func forgetLockError() error {
	lockPath, err := config.LockPath()
	if err != nil {
		return fmt.Errorf("cannot determine the index lock path (%w); nothing was changed", err)
	}
	if lock.IsHeld(lockPath) {
		return errors.New("clio mcp holds the index lock — stop Claude Code (or the clio MCP server) and try again; nothing was changed")
	}
	return nil
}

func runForget(ctx context.Context, o forgetOpts, out io.Writer) error {
	readOnly := o.dryRun || o.list
	if !readOnly {
		if err := forgetLockError(); err != nil {
			return err
		}
	}
	// Catches up first: a session of the project that is not indexed yet would
	// otherwise turn up right after.
	database, err := openAndCatchUp()
	if err != nil {
		return err
	}
	defer database.Close()
	ing := ingest.NewWithBuiltinSources(database, discardLogger())

	switch {
	case o.list:
		return printForgotten(ctx, ing, out)
	case o.undo != "":
		ok, err := ing.Unforget(ctx, o.undo)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("no forgotten session has that id (see `clio forget --list`; the full id is needed)")
		}
		fmt.Fprintln(out, "The session will be indexed again by the next `clio index`, if its transcript still exists.")
		return nil
	case o.id == "" && o.project == "":
		return vacuumForgotten(ctx, database, out)
	}

	// Which sessions belong together must be known before any is listed.
	if err := ing.BackfillOrigins(ctx); err != nil {
		if strings.Contains(err.Error(), "no such column") || strings.Contains(err.Error(), "readonly") {
			return errors.New("the index was made by an older clio and is in use: stop Claude Code (or the clio MCP server) and try again; nothing was changed")
		}
		return err
	}
	targets, unsure, err := forgetTargets(ctx, database, o)
	if err != nil {
		return err
	}
	if len(unsure) > 0 {
		printForgetUnsure(out, unsure)
	}
	if len(targets) == 0 {
		return errors.New("no other indexed session belongs to this project; nothing was deleted")
	}
	if len(unsure) > 0 {
		fmt.Fprintln(out, "To delete:")
	}
	onDisk := printForgetTargets(out, targets)
	if o.dryRun {
		fmt.Fprintln(out, "dry run: nothing was deleted")
		return nil
	}
	if !o.yes {
		ok, err := confirmForget(ctx, out, fmt.Sprintf("Delete %s from the clio index?", countNoun(len(targets), "session")))
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(out, "nothing was deleted")
			return nil
		}
		// The question can stay open for long.
		if err := forgetLockError(); err != nil {
			return err
		}
	}
	for i, t := range targets {
		// Deleted by now with another of them, or by another process: that is the aim.
		if err := ing.Forget(ctx, t.UUID); err != nil && !errors.Is(err, ingest.ErrNotIndexed) {
			return fmt.Errorf("deleted %d of %d, then stopped: %w", i, len(targets), err)
		}
	}
	fmt.Fprintf(out, "Forgot %s.\n", countNoun(len(targets), "session"))
	if onDisk > 0 {
		fmt.Fprintf(out, "%s still on disk; clio does not delete them (for Claude Code: `claude purge`).\n", countNoun(onDisk, "transcript"))
		fmt.Fprintln(out, "To index a session again: `clio forget --undo <id>` (ids: `clio forget --list`).")
	}
	if o.vacuum {
		if err := vacuumForgotten(ctx, database, out); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(out, "Deleted text can stay in the database file until it is rebuilt: `clio forget --vacuum`.")
	}
	if n := len(unsure); n > 0 {
		verb := "were"
		if n == 1 {
			verb = "was"
		}
		fmt.Fprintf(out, "%s %s left alone, as listed above.\n", countNoun(n, "session"), verb)
	}
	if o.project != "" || targets[0].Source == model.SourceCodex {
		var pending int
		if err := database.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE source=? AND project_recorded IS NULL`, model.SourceCodex).Scan(&pending); err != nil {
			return err
		}
		if pending > 0 {
			fmt.Fprintf(out, "Could not verify the parent of %s. These may be subagents of forgotten sessions. clio will check again on the next index run.\n", countNoun(pending, "Codex session"))
		}
	}
	return nil
}

func forgetTargets(ctx context.Context, database *db.DB, o forgetOpts) (targets, unsure []sessions.ForgetTarget, err error) {
	if o.id != "" {
		s, err := sessions.ResolvePrefix(ctx, database, o.id, registry.All)
		if err != nil {
			return nil, nil, resolveError(err)
		}
		t, err := sessions.NewForgetTarget(ctx, database, s)
		return []sessions.ForgetTarget{t}, nil, err
	}
	path, err := filepath.Abs(o.project)
	if err != nil {
		return nil, nil, err
	}
	if path == filepath.Dir(path) {
		return nil, nil, errors.New("--project cannot be the root folder: that is the whole index")
	}
	targets, unsure, err = sessions.ProjectForgetTargets(ctx, database, path)
	if err == nil && len(targets)+len(unsure) == 0 {
		err = fmt.Errorf("no indexed session belongs to %s", path)
	}
	return targets, unsure, err
}

// printForgetUnsure lists the sessions of a project that are not deleted with it. All
// of them, since each has to be forgotten by its id.
func printForgetUnsure(out io.Writer, unsure []sessions.ForgetTarget) {
	var noID, noProof []sessions.ForgetTarget
	for _, t := range unsure {
		if t.UUID == "" {
			noID = append(noID, t)
		} else {
			noProof = append(noProof, t)
		}
	}
	if len(noProof) > 0 {
		fmt.Fprintln(out, "Left alone, as nothing recorded confirms that they belong to this project (forget them by id if they do):")
		printForgetLines(out, noProof, len(noProof))
	}
	if len(noID) > 0 {
		fmt.Fprintln(out, "Left alone, as the transcript has no id, so it cannot be forgotten:")
		printForgetLines(out, noID, len(noID))
	}
}

func printForgetLines(out io.Writer, targets []sessions.ForgetTarget, limit int) {
	for _, t := range targets[:min(len(targets), limit)] {
		s := t.Session
		s.SubagentCount = t.Subagents
		label := ""
		if l := registry.Label(s.Source); l != "" {
			label = l + " "
		}
		fmt.Fprintln(out, "  "+label+formatSessionLine(s))
	}
	if n := len(targets) - limit; n > 0 {
		fmt.Fprintf(out, "  … and %d more\n", n)
	}
}

// printForgetTargets lists the sessions and returns how many transcripts, those of
// subagents included, are still on disk.
func printForgetTargets(out io.Writer, targets []sessions.ForgetTarget) (onDisk int) {
	subagents, gone := 0, 0
	for _, t := range targets {
		subagents += t.Subagents
		gone += t.Gone
	}
	printForgetLines(out, targets, forgetListed)
	if subagents > 0 {
		fmt.Fprintf(out, "Includes %s.\n", countNoun(subagents, "subagent session"))
	}
	if gone > 0 {
		fmt.Fprintf(out, "No transcript on disk any more for %d of them: clio has the only copy, and deleting it cannot be undone.\n", gone)
	}
	return len(targets) + subagents - gone
}

func printForgotten(ctx context.Context, ing *ingest.Ingester, out io.Writer) error {
	list, err := ing.Forgotten(ctx)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") { // opened read-only, not migrated yet
			list = nil
		} else {
			return err
		}
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "no forgotten sessions")
		return nil
	}
	for _, f := range list {
		fmt.Fprintf(out, "%s  %s\n", formatTS(f.At), oneLine(f.UUID, 100))
	}
	return nil
}

// vacuumForgotten rewrites the database without the deleted text, then empties the
// write-ahead log, which holds old pages of its own.
func vacuumForgotten(ctx context.Context, database *db.DB, out io.Writer) error {
	fmt.Fprintln(out, "rebuilding the database file…")
	// First, as FTS5 keeps deleted terms until its segments are merged.
	if err := optimizeFTS(ctx, database); err != nil {
		return fmt.Errorf("the full-text index could not be rebuilt, so deleted text may remain in the file: %w", err)
	}
	if _, err := database.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("the database could not be rebuilt, so deleted text may remain in the file: %w", err)
	}
	var busy, logPages, moved int
	if err := database.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logPages, &moved); err != nil {
		return fmt.Errorf("the write-ahead log could not be emptied, so deleted text may remain in it: %w", err)
	}
	if busy != 0 {
		return errors.New("another clio process is using the index, so deleted text may remain in its write-ahead log; run `clio forget --vacuum` again")
	}
	fmt.Fprintln(out, "done: no deleted conversation text is left in the database file")
	return nil
}

// confirmForget asks on the terminal; a variable so tests can answer.
var confirmForget = func(ctx context.Context, out io.Writer, question string) (bool, error) {
	if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false, errors.New("no terminal to ask on; nothing was deleted (use --yes to delete without asking)")
	}
	return askYesNo(ctx, os.Stdin, out, question)
}

// askYesNo reads one line. The read runs apart because Execute turns Ctrl-C into a
// cancelled ctx, which does not end a read; on cancel it is left behind, as the
// command is about to exit.
func askYesNo(ctx context.Context, in io.Reader, out io.Writer, question string) (bool, error) {
	fmt.Fprint(out, question+" [y/N] ")
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(in).ReadString('\n')
		got <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(out)
		return false, errors.New("interrupted; nothing was deleted")
	case a := <-got:
		if a.err != nil {
			return false, errors.New("no answer; nothing was deleted (use --yes to delete without asking)")
		}
		yes := strings.ToLower(strings.TrimSpace(a.line))
		return yes == "y" || yes == "yes", nil
	}
}

func countNoun(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}
