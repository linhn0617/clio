## Why

clio keeps a session after its transcript is deleted. That is its purpose, but it also
means that deleting a conversation in Claude Code (`claude purge`, or by hand) leaves a
searchable copy in clio. The only way to remove it is `clio index --purge-missing`, which
drops every retained session at once. There is no way to remove one session or one
project, and none at all while the transcript still exists: the next index run would read
it back in.

## What Changes

- **cli-surface**: new `clio forget <session-id>` and `clio forget --project <path>`.
  They list what would be deleted and ask first; `--yes` skips the question and
  `--dry-run` only lists.
- **session-ingest**: a forgotten session is remembered by id, so no index run brings it
  back, `--full` included. `clio forget --undo <session-id>` lifts that; the session
  returns with the next index run if its transcript still exists.
- clio still never deletes or changes a transcript.

## Design

- **What is stored.** A new table holds the forgotten session id and the time. No title,
  path or text, so the record itself gives nothing away beyond the id.
- **Subagents** go with their parent, including one whose transcript appears later.
- **Projects.** `--project` matches a path and what lies beneath it, as `clio list` does,
  and forgets the sessions indexed at that moment. A later session in the same folder is
  indexed as usual. Excluding a folder for good is a different feature and not included.
- **Running `clio mcp`.** The command refuses, as `--purge-missing` does: a server from an
  older version does not know the table and would index the session again.
- **Bytes on disk.** Deleted rows stay in free pages of the database file until it is
  vacuumed. The command says so, and `--vacuum` does it right away, as in `prune-raw`.
  It needs free disk space of about the size of the index.

## Not covered

- Text from the session that another session quotes, for example a recall digest or the
  output of a `clio search` run by an agent. It belongs to that other session.
- The transcript itself. The output points to `claude purge` when it still exists.
- Usage totals: they drop by what the forgotten sessions used.

## Impact

- New migration (one table, no rewrite of existing rows).
- New: `internal/cli/forget.go`. Changed: `internal/ingest`, `internal/cli/root.go`,
  `docs/USAGE.md`, both READMEs, `CHANGELOG.md`.
