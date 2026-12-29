package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/linhn0617/clio/internal/sessions"
	"github.com/linhn0617/clio/internal/termsafe"
)

const defaultShowMessages = 100000

func resolveShowFormat(format string, jsonFlag bool) string {
	if jsonFlag {
		return "json"
	}
	return format
}

func newShowCmd() *cobra.Command {
	var (
		format           string
		noToolOutput     bool
		jsonFlag         bool
		limit            int
		includeSubagents bool
		source           string
		output           string
	)
	cmd := &cobra.Command{
		Use:   "show <session-uuid-or-prefix>",
		Short: "Print a full session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			if err := validateSource(source); err != nil {
				return err
			}
			format = resolveShowFormat(format, jsonFlag)
			if !slices.Contains([]string{"markdown", "", "html", "json", "raw"}, format) {
				return fmt.Errorf("invalid --format %q (markdown|html|json|raw)", format)
			}
			database, err := openAndCatchUp()
			if err != nil {
				return err
			}
			defer database.Close()

			sess, err := sessions.ResolvePrefix(cmd.Context(), database, args[0], source)
			if err != nil {
				return resolveError(err)
			}
			// An unreadable setting only drops the retention hint from the note.
			_, retention, rerr := database.RawRetention(cmd.Context())
			if rerr != nil {
				retention = ""
			}
			if limit <= 0 {
				limit = defaultShowMessages
			}
			msgs, more, err := sessions.GetMessages(cmd.Context(), database, sess.UUID, 0, limit, !noToolOutput, true)
			if err != nil {
				return err
			}
			// This session's subagents (its Task-tool children), if any.
			children, err := sessions.ListSessions(cmd.Context(), database, sessions.ListFilter{ParentSession: sess.UUID})
			if err != nil {
				return err
			}

			// Best effort: a failed lookup only leaves the command out.
			resume, rerr := sessions.ResumeCommand(cmd.Context(), database, sess.UUID)
			if rerr != nil {
				resume = ""
			}

			// With --output the whole output is built first, so that a failure leaves
			// an existing file as it was. clio writes the bytes itself: a shell's ">"
			// may re-encode them.
			out := io.Writer(os.Stdout)
			if output != "" {
				var buf bytes.Buffer
				out = &buf
				defer func() { err = finishOutput(output, &buf, err) }()
			}

			switch format {
			case "json":
				type subagentOut struct {
					sessions.Session
					Messages []jsonMessage `json:"messages,omitempty"`
				}
				rawPruned := anyPruned(msgs)
				subs := make([]subagentOut, 0, len(children))
				for _, c := range children {
					so := subagentOut{Session: c}
					if includeSubagents {
						// includeRaw=true to match the parent's messages and `show <agent-id>`.
						cm, _, err := sessions.GetMessages(cmd.Context(), database, c.UUID, 0, limit, !noToolOutput, true)
						if err != nil {
							return err
						}
						so.Messages = toJSONMessages(cm)
						rawPruned = rawPruned || anyPruned(cm)
					}
					subs = append(subs, so)
				}
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(struct {
					Session   sessions.Session `json:"session"`
					Messages  []jsonMessage    `json:"messages"`
					Subagents []subagentOut    `json:"subagents,omitempty"`
					RawPruned bool             `json:"raw_pruned,omitempty"`
					Resume    string           `json:"resume,omitempty"`
				}{sess, toJSONMessages(msgs), subs, rawPruned, resume})
			case "raw":
				sawPruned, err := writeRaw(out, msgs)
				if err != nil {
					return err
				}
				if sawPruned {
					prunedNote(os.Stderr, shortID(sess.UUID), retention)
				}
				if includeSubagents {
					for _, c := range children {
						cm, _, err := sessions.GetMessages(cmd.Context(), database, c.UUID, 0, limit, !noToolOutput, true)
						if err != nil {
							return err
						}
						sp, err := writeRaw(out, cm)
						if err != nil {
							return err
						}
						if sp {
							prunedNote(os.Stderr, shortID(c.UUID), retention) // per-session, not one aggregate note
						}
					}
				}
				return nil
			case "markdown", "":
				writeShowMarkdown(out, sess, msgs, children, resume)
				if includeSubagents {
					for _, c := range children {
						cmsgs, _, err := sessions.GetMessages(cmd.Context(), database, c.UUID, 0, limit, !noToolOutput, true)
						if err != nil {
							return err
						}
						fmt.Fprintf(out, "---\n\n# ↳ subagent %s (%s)\n\n", shortID(c.UUID), termsafe.Strip(orPlaceholder(c.AgentType, "subagent")))
						writeMarkdownMessages(out, cmsgs)
					}
				}
				return nil
			case "html":
				// Best effort: without it the project is left out.
				var recorded bool
				_ = database.QueryRowContext(cmd.Context(), `SELECT COALESCE(project_recorded, 0) FROM sessions WHERE uuid = ?`, sess.UUID).Scan(&recorded)
				page := newHTMLPage(sess, recorded, htmlTranscriptOf(sess, msgs, more, limit))
				page.ToolsOmitted, page.SubagentsOmitted = noToolOutput, !includeSubagents
				slices.SortStableFunc(children, func(a, b sessions.Session) int { return cmp.Compare(a.StartedAt, b.StartedAt) })
				for _, c := range children {
					var transcript *htmlTranscript
					if includeSubagents {
						cm, cmore, err := sessions.GetMessages(cmd.Context(), database, c.UUID, 0, limit, !noToolOutput, false)
						if err != nil {
							return err
						}
						t := htmlTranscriptOf(c, cm, cmore, limit)
						transcript = &t
					}
					page.addSubagent(c, transcript)
				}
				if err := writeShowHTML(out, page); err != nil {
					return err
				}
				htmlShareNote(os.Stderr)
				return nil
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "markdown", "Output format (markdown|html|json|raw); html is one file to share, read it first: not every secret is masked")
	cmd.Flags().BoolVar(&noToolOutput, "no-tool-output", false, "Omit tool output")
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Output JSON (alias for --format json)")
	cmd.Flags().IntVar(&limit, "limit", defaultShowMessages, "Maximum messages to render")
	cmd.Flags().BoolVar(&includeSubagents, "include-subagents", false, "Inline the transcripts of this session's subagents")
	cmd.Flags().StringVarP(&output, "output", "o", "", "Write to this file instead of the terminal; on macOS and Linux only you can read it")
	addSourceFlag(cmd, &source)
	return cmd
}

// writeShowMarkdown renders the human-readable `show` view of one session.
func writeShowMarkdown(w io.Writer, sess sessions.Session, msgs []sessions.Message, children []sessions.Session, resume string) {
	fmt.Fprintf(w, "# %s\n\n_%s · %s · %d turns_\n\n",
		termsafe.Strip(orPlaceholder(sess.Title, "(untitled session)")), termsafe.Strip(sess.ProjectPath), formatTS(sess.StartedAt), sess.TurnCount)
	if note := subagentNote(sess); note != "" {
		fmt.Fprintf(w, "_%s_\n\n", note)
	}
	if resume != "" {
		fmt.Fprintf(w, "Resume: %s\n\n", resume)
	}
	writeMarkdownMessages(w, msgs)
	if sec := formatSubagentsSection(children); sec != "" {
		fmt.Fprintf(w, "%s\n", sec)
	}
}

func writeMarkdownMessages(w io.Writer, msgs []sessions.Message) {
	for _, m := range msgs {
		fmt.Fprintf(w, "## %s\n\n%s\n\n", termsafe.Strip(m.Role), termsafe.Strip(m.Content))
	}
}

// writeRaw prints each message's raw_json, collapsing only runs of consecutive
// identical lines (a session-ingest line expands into adjacent messages that
// share its raw_json). Non-adjacent identical lines are kept distinct. Pruned
// messages (empty raw_json, blanked by `clio prune-raw`) are skipped; sawPruned
// reports whether any were, so the caller can note the pruned raw form.
func writeRaw(w io.Writer, msgs []sessions.Message) (sawPruned bool, err error) {
	have := false
	var last string
	for _, m := range msgs {
		if m.RawJSON == "" {
			sawPruned = true
			continue
		}
		if have && m.RawJSON == last {
			continue
		}
		if _, err := fmt.Fprintln(w, m.RawJSON); err != nil {
			return sawPruned, err
		}
		last, have = m.RawJSON, true
	}
	return sawPruned, nil
}

// prunedNote prints a per-session note that a session's raw form was pruned and
// how to restore it. With a raw retention window set, --full alone keeps old
// sessions blank, so the hint turns retention off first.
func prunedNote(w io.Writer, sessionID, retention string) {
	if retention == "" {
		fmt.Fprintf(w, "note: raw form of session %s was pruned to save space — restore it with `clio index --full`\n", sessionID)
		return
	}
	fmt.Fprintf(w, "note: raw form of session %s was pruned to save space (raw retention is %s) — restore it with `clio config raw-retention off`, then `clio index --full`\n", sessionID, retention)
}

// anyPruned reports whether any message has a blanked (pruned) raw_json.
func anyPruned(msgs []sessions.Message) bool {
	for _, m := range msgs {
		if m.RawJSON == "" {
			return true
		}
	}
	return false
}

// jsonMessage renders a message for --format json with raw_json as null when
// pruned (rather than an empty string), so a pruned raw form is unambiguous.
// Keys match the pre-existing default marshaling of sessions.Message (Go field
// names) so the JSON shape is unchanged except RawJSON becoming nullable.
type jsonMessage struct {
	Seq     int     `json:"Seq"`
	TS      int64   `json:"TS"`
	Role    string  `json:"Role"`
	Content string  `json:"Content"`
	RawJSON *string `json:"RawJSON"`
}

func toJSONMessages(msgs []sessions.Message) []jsonMessage {
	out := make([]jsonMessage, 0, len(msgs))
	for _, m := range msgs {
		jm := jsonMessage{Seq: m.Seq, TS: m.TS, Role: m.Role, Content: m.Content}
		if m.RawJSON != "" {
			rj := m.RawJSON
			jm.RawJSON = &rj
		}
		out = append(out, jm)
	}
	return out
}

func orPlaceholder(s, ph string) string {
	if s == "" {
		return ph
	}
	return s
}

// finishOutput writes what was built to path, unless building it failed: the file
// that was there is then left as it was.
func finishOutput(path string, built *bytes.Buffer, err error) error {
	if err != nil {
		return err
	}
	return writePrivateFile(path, built.Bytes())
}

// writePrivateFile replaces path with data, through a temporary file beside it, so
// that the file is either the old one or the whole new one. Only the owner can read it.
func writePrivateFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".clio-show-*") // created 0600
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
