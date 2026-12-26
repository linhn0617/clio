## Why

Issue #83 asks clio to index Google Antigravity CLI (`agy`), the successor of the Gemini CLI
whose adapter was removed in `2026-10-17-remove-gemini-cli-source`. The maintainer has replied
that support is planned.

`agy` writes a plain JSONL transcript per conversation, with the model and token counts on
every model step. That is close to the shape clio already reads. Three things do not fit the
existing two adapters:

- Each conversation directory holds **two** `.jsonl` renderings of the same steps. Today the
  `claude-code` fallback owns any `.jsonl` it is handed, so the second one would be indexed as
  an empty session named `transcript` (reproduced, `design.md` §2).
- The project path is not in the transcript. It is in a SQLite database that `agy` keeps
  writing to, which clio must neither modify nor block.
- Whether the transcript is strictly append-only is unknown.

**Evidence base, and its limits.** Everything about the format comes from two short headless
conversations (`agy -p`, one of them continued) on `agy` 1.6.4, macOS arm64, captured
2026-12-26. The Gemini adapter was first built on a sample that did not contain an assistant
reply, and its replay model turned out to be wrong. This change therefore parses only shapes
seen in the samples, counts everything else visibly, and does not ship until the missing
samples in `design.md` §10 have been checked.

## What Changes

- **Added** the `antigravity` source, opt-in like Codex: `model.SourceAntigravity`,
  `config.AntigravityBrainDir()`, one `registry.Seed` entry, and an adapter in
  `internal/ingest/antigravity.go`, registered only when
  `~/.gemini/antigravity-cli/brain` exists. `--source`, the MCP `source` enums, the TUI label
  and the `doctor` root line follow from the registry entry.
- **Added** transcript parsing of `transcript_full.jsonl`: user text without its
  `<USER_REQUEST>` wrapper and trailing metadata, assistant text, thinking, tool calls and tool
  results. `SYSTEM_MESSAGE` steps are not indexed.
- **Added** token usage per model, summed from the per-step counts, and activity targets for
  `write_file`, `edit_file` and `run_command`.
- **Added** a lookup of project path and title in `conversation_summaries.db`. clio copies the
  database and reads the copy, so it never opens `agy`'s files through SQLite. If the lookup
  fails, the session is still indexed, without a project path, and a later pass retries.
- **Changed** source routing: the `claude-code` fallback no longer claims files under another
  registered source's root. The existing spec already says an adapter owns only paths under
  its own roots; the code did not enforce it.
- **Changed** `doctor` ingest coverage: a source can declare which files are transcripts, so
  the ignored `transcript.jsonl` does not leave coverage permanently failing.
- The adapter uses the existing `WholeFileReplay()` mechanism, which has had no built-in user
  since the Gemini removal. No schema migration and no new dependency.

## Capabilities

### Modified Capabilities

- `session-ingest`: Antigravity discovery, replay, role mapping, project path and title,
  database access rules, activity targets and usage; the fallback routing rule; the registry
  seed; and the source lists in the private-content and raw-retention requirements.
- `usage-summary`: how the Antigravity aggregate and its `total_tokens` are defined.
- `diagnostics`: coverage counts only files a source declares as transcripts.
- `raw-json-retention`: names the Antigravity transcript as a restore source.

`cli-surface`, `mcp-server`, `tui`, `fts-search` and `file-watcher` need no delta: their
requirements are already stated in terms of the registry or of every registered root.

## Non-goals

- The protobuf blobs in `conversations/<id>.db`.
- Data directories of the Antigravity desktop app and IDE.
- Linking subagent conversations to their parent. No sample has one. If a subagent writes its
  own conversation directory, it is indexed as an ordinary session.
- Registering clio's MCP server or hooks with `agy`. `clio recall` and `clio file-history`
  stay Claude Code only.
- Claiming Windows or Linux support (`design.md` §9).

## Impact

- **Users without `agy`**: no change, except that a stray non-rollout `.jsonl` under
  `~/.codex/sessions` is no longer indexed as an empty Claude Code session, and `doctor`
  coverage reports it instead.
- **Users with `agy`**: conversations are indexed on the next run and hidden by default. The
  index grows with their history.
- **Release**: the parser may merge early, but the registry entry and adapter registration
  land last, after the ship gate (`tasks.md` §8 and §9).
