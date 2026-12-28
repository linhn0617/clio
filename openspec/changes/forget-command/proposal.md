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
  returns with the next index run if its transcript still exists. `--list` prints the
  forgotten ids, as nothing else shows them any more.
- `clio doctor` counts forgotten transcripts apart, so that they are not reported as a
  gap in the index.
- clio still never deletes or changes a transcript.

## Design

- **What is stored.** A new table holds the requested id, the ids of its Codex subagents linked to it, and the time. No title,
  path or text, so the record itself gives nothing away beyond the id.
- **Subagents** go with their parent, including one whose transcript appears later. For
  Codex this needs both `source.subagent` and `parent_thread_id`, which ingest now records; the next
  index pass fills it in for sessions indexed before. As these are linked by content
  alone, their ids are recorded under the forgotten session, and undo lifts them with it.
- **Projects.** `--project` matches a path and what lies beneath it, as `clio list` does,
  and forgets the sessions indexed at that moment. A later session in the same folder is
  indexed as usual. Excluding a folder for good is a different feature and not included.
- **Is the project known?** A Claude Code transcript that names no folder is filed under a
  guess from its directory name, which can be another project's. A new column records
  whether the path was named or guessed; `--project` leaves the guessed ones alone.
- **Running `clio mcp`.** The command refuses, as `--purge-missing` does: a server from an
  older version does not know the table and would index the session again.
- **Bytes on disk.** Deleted rows stay in free pages of the database file until it is
  vacuumed. The command says so, and `--vacuum` does it right away; `clio forget
  --vacuum` alone does it later. Unlike `prune-raw`, it fails if the full-text index or
  the write-ahead log could not be cleaned, as either can hold deleted text. It needs
  free disk space of up to about twice the size of the index.

## Not covered

- Ids of the session's calls to clio's own MCP tools (`excluded_tool_uses`) and the
  account's last quota reading (`quota_snapshots`). Neither table records a session, and
  neither holds conversation text.
- A clio older than this command, which does not know the list and would index the
  session again.

- Text from the session that another session quotes, for example a recall digest or the
  output of a `clio search` run by an agent. It belongs to that other session.
- The transcript itself. The output points to `claude purge` when it still exists.
- Usage totals: they drop by what the forgotten sessions used.

## Impact

- New migration (one table, one nullable column, a parent index and a trigger to flag lost Codex links).
- New: `internal/cli/forget.go`. Changed: `internal/ingest`, `internal/cli/root.go`,
  `internal/doctor`,   `docs/USAGE.md`, both READMEs, `CHANGELOG.md`.
