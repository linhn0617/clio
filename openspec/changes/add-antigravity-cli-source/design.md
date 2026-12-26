# Design: add the Antigravity CLI source

## 1. What is known, and what is not

**Observed** in two headless conversations, `agy` 1.6.4, macOS arm64, 2026-12-26:

- One JSON object per line, each file ending in a newline. Fields on every line: `step_index`,
  `source`, `type`, `status`, `created_at` (RFC 3339, UTC, whole seconds).
- `type` is `USER_INPUT` (`source` `USER_EXPLICIT`), `PLANNER_RESPONSE` (`MODEL`), `GENERIC`
  (`MODEL`) or `SYSTEM_MESSAGE` (`SYSTEM`). `status` is `DONE`, or `ERROR` on one `GENERIC` step
  that also has an `error` field.
- Every `PLANNER_RESPONSE` has `model`, `input_tokens`, `cache_read_tokens`, `output_tokens`
  and a `response_id`, unique in the samples. `content`, `thinking` and `tool_calls` are
  optional. In these samples a step has either `content` or `tool_calls`, never both.
- Tool calls are `{name, args}` with **no call id**. No step had more than one call, and the
  result was always the next `GENERIC` step.
- Tools seen: `write_file` (`Path`, `Content`, `Overwrite`), `edit_file` (`Path`, `Target`,
  `Replacement`), `run_command` (`CommandLine`, `WaitMsBeforeAsync`, `toolSummary`).
- `--continue` added steps 5–9 to the same file. `step_index` runs from 0 without gaps.
- `conversation_summaries.db` is in WAL mode (file header bytes 18–19 are `02 02`). In both rows
  `title` is empty, `preview` equals the first user request and `workspace_uris` has one
  `file://` URI. Both rows have `non_top_level = 1` with an empty `parent_conversation_id`, so
  `non_top_level` does not identify a subagent.

**Not observed.** Nothing below may be assumed in code:

- whether earlier bytes are ever rewritten (§4);
- interactive mode, a successful `run_command`, long or truncated output, several tool calls in
  one step, subagents, image attachments, MCP tool names;
- a non-empty `title`, several workspaces, percent-encoded or non-`file` URIs;
- whether `agy` keeps the summaries database open while running, and whether the row is written
  before or after the transcript's last step;
- any other `agy` version or operating system.

`docs/superpowers/specs/2026-06-19-clio-cross-tool-ingestion-design.md` calls this file
"append-only JSONL". It gives no evidence, and this change does not rely on it.

## 2. Discovery and ownership

**Root:** `config.AntigravityBrainDir()` returns `~/.gemini/antigravity-cli/brain`, not its
parent. The parent holds databases and caches clio does not read, and the watcher adds every
directory below a root. As with `addCodexSource`, a missing directory means the source is not
registered.

**Ownership:** exactly `<root>/<conversation_id>/.system_generated/logs/transcript_full.jsonl`.
A suffix match is not enough: it would also accept a copy the agent wrote elsewhere under
`brain/`. The session id is the first path component below the root. No UUID format is
enforced, because two samples do not establish one.

**Why `transcript_full.jsonl`:** both files hold the same steps in the samples, but
`transcript.jsonl` encodes each tool argument a second time as a JSON string and has no
`response_id`, which usage deduplication needs.

**Problem: skipping `transcript.jsonl` is not enough today.** `claudeCodeSource.Owns` accepts
any `.jsonl`, and `WalkSessionFiles` returns every `.jsonl` below every root. Running the
current binary on the samples, placed under a scratch Codex root, produced sessions with uuid
`transcript` and `transcript_full`, project path `/logs`, source `claude-code` and no messages.
All conversations collapse onto those two ids, and `doctor` warns about orphan sessions.

| Option | Assessment |
|---|---|
| Fallback never claims a file under another registered source's root | **Chosen.** One check in `Ingester.sourceFor`, so it covers full scans and the watcher's direct `IngestFile` calls. It enforces what the spec already requires. |
| Adapter owns every `.jsonl` below its root and returns nothing for the others | Rejected. No shared code changes, but `Owns` stops meaning "will index", and the files are reopened on every pass. |
| Skip the file name in `WalkSessionFiles` | Rejected. The watcher queues changed files without walking, so the phantom session would still appear. |

Rollout files under `~/.codex/sessions` route as before. A stray `.jsonl` there stops being
indexed as an empty Claude Code session. Rows already stored for one are left alone.

**`doctor` coverage.** `coverageBySource` compares every `.jsonl` below a root with the tracked
files, so N conversations would show `2N on disk, N tracked` and fail for good. `registry.Entry`
therefore gets one optional field, `IsTranscript func(root, path string) bool`, where nil means
every `.jsonl`. The Antigravity entry sets it, `antigravitySource.Owns` calls the same function,
and coverage counts matching files only, reporting the rest as an ignored count. The function
belongs in `registry` because `doctor` and `ingest` can both import that package, while
`registry` cannot import `ingest`: `internal/db` imports `registry`, and `ingest` imports `db`.

## 3. Step mapping

| Step | Stored as |
|---|---|
| `USER_INPUT` + `USER_EXPLICIT` | user message, unwrapped |
| `PLANNER_RESPONSE` | `thinking`, then `content` as assistant, then one tool-use message per call |
| `GENERIC` | tool result: `content`, or `error` if `content` is empty |
| `SYSTEM_MESSAGE` | nothing; not counted as unparsed |
| anything else, including `USER_INPUT` from another `source` | nothing; counted as unparsed |

- **Unknown types are counted, not guessed.** `doctor` then reports unparsed lines, which is
  how a format change becomes visible. The cost is a warning for every `agy` user if interactive
  mode has a harmless extra type. The ship gate is there to find that before release.
- **`GENERIC` as tool result** is the cautious reading of an uninformative name: search excludes
  tool output by default, so a wrong guess does not surface as something a person said.
- **Tool results keep their text as written**, including the `Created At:` / `Completed At:`
  lines. Removing them would be a formatting rule based on four examples.
- **All messages from one line share that line's redacted `raw_json`**, as for Claude Code.

**User text.** Take what follows the opening `<USER_REQUEST>` up to the **last**
`</USER_REQUEST>`, and drop the rest. This removes metadata elements clio has never seen, and
keeps a request that itself mentions the tags. If there is no wrapper, which interactive mode
might produce, remove only complete `<ADDITIONAL_METADATA>` and `<USER_SETTINGS_CHANGE>` elements
and keep everything else. Indexing some metadata is a smaller error than losing what the user
wrote.

The order is `redactString`, then unwrap, then trim, then the emptiness check, matching
`Parser.ParseLine`. `redactString` also removes `<private>` elements, so a prompt that was only
a private block does not become an empty turn. `stripHarnessWrappers` is not reused: its tags
are Claude Code's.

## 4. Whole-file replay or incremental

| | Whole-file replay | Append-only incremental |
|---|---|---|
| If an earlier step is rewritten | Correct | Can keep stale text. The fingerprints cover the first 512 bytes and the 512 bytes before the stored offset, so a change between them goes unnoticed |
| Usage | Summed in the same pass | Needs a separate whole-file scan, as Claude Code has, because steps carry per-step counts |
| Tool results | The preceding call is always in view | A result can arrive without its call, and there is no call id to link them |
| Cost per change | Grows with conversation length, and rewrites that session's FTS rows | Grows with the new bytes |
| Changing later | Safe to replace with incremental | Moving to replay needs `clio index --full` to repair rows |

**Recommendation: whole-file replay for v1.** Its failure mode is slowness, which can be
measured. The failure mode of incremental is stale text that nothing reports. The mechanism
exists and is tested (`wholefilereplay_test.go`).

The cost is real. The watcher batches events every 500 ms, so an active long conversation is
rewritten repeatedly, and repeated FTS rewrites leave tombstones, which `doctor`'s `fts bloat`
check exists to catch. Task 7.4 measures this on a synthetic 5,000-step transcript. If the median
replay exceeds the 500 ms batch window, replay cannot keep up with an active session and the
choice must be revisited before release.

**When to switch.** All of: byte-prefix snapshots of a live interactive session, a `--continue`
and an edited or cancelled turn (if `agy` offers one) show no earlier byte changing; the replay
cost is shown to matter; and usage gets its own whole-file scan. That is a separate change.

Replay also replaces history. If `agy` ever shortens a transcript, the removed steps leave
clio's index as well. The existing sources already behave this way when a file shrinks.

**Repeated `step_index`.** Not seen. Gemini turned out to re-emit a message under the same id,
so it is plausible, but it could equally mean a rewind, and the two need opposite handling. v1
keeps both texts in file order and logs a warning: duplicate text is recoverable, lost text is
not. Usage is still counted once, by `response_id`.

## 5. Project path and title

**Project path** is the first `file://` entry of `workspace_uris`, percent-decoded, accepted only
if `filepath.IsAbs` holds. If there are several workspaces, clio's single `project_path` takes
the first. There is no fallback to tool-argument paths: those name files, not projects, and a
wrong project is worse than none for `--project` filtering.

**A failed lookup must not erase a known path.** A replay commits as `changeFull`, and
`upsertSession` then overwrites `project_path`, with NULL if the parse found none. So when the
database cannot be read or has no row, `ParseFile` reads the stored `project_path` from clio's
own `sessions` row and returns that.

**A late summary row must still be picked up.** clio may ingest within 500 ms of the last step.
If the row appears after that, the transcript never changes again and the session is skipped
forever. This is most likely for one-shot `agy -p` runs. `IngestAll` therefore ends with one
query for Antigravity sessions without a project path and, only if there are any, one database
lookup for them. It fills `project_path` only when empty and touches nothing else. This goes
behind a small optional interface that only this adapter implements, so `Source` stays as is.

**Title:** the database `title` if non-empty, else `titleFrom` on the first user message.

> **Differs from the instruction** to use `title`/`preview`: `preview` is not used. In both
> samples it is just the first user request, which the transcript already provides. Whether
> `agy` shortens it is unknown, and a shortened preview could cut off a closing `</private>`,
> which would put private text in the title.

For the same reason the database `title` is ignored when any user step contains a `<private>`
element: a generated title may paraphrase the private text, and no filter can detect that. A
title that changes without a transcript change is picked up on the next change or by
`clio index --full`.

## 6. Reading a database another program is writing

**Decision (maintainer, 2026-12-26): copy, then read the copy.** clio never opens `agy`'s
database through SQLite. It opens `conversation_summaries.db` and, if present,
`conversation_summaries.db-wal` with plain read-only file opens, copies them into a private
directory, and queries the copy. clio's README promises that it is read-only against the data
it indexes; this is the only way to keep that promise in every race.

How a pass uses it:

1. On the first lookup of an ingest pass, stat both files, copy them to a new `0700` directory
   under clio's own data directory (files `0600`), and stat them again. `-shm` is not copied;
   SQLite rebuilds it from the copied `-wal`.
2. If size or modification time of either file changed between the two stats, discard the copy
   and try once more. If it changed again, the lookup is "unavailable" for this pass.
3. Open the copy, run primary-key queries for the sessions of this pass, close it, and remove
   the directory when the pass ends, on success or failure.
4. At the start of a pass, remove any leftover copy directory from a crashed run.
5. If the two files together exceed 64 MiB, do not copy; the lookup is "unavailable". The
   sample database is 45 KiB for two conversations.

Any error, a row whose `conversation_id` is not the one asked for, or an unreadable copy counts
as "unavailable", and the retry in §5 covers it.

Why the stat check matters: a checkpoint between copying the database and copying the `-wal`
would pair an old database with a newer log. A checkpoint rewrites the database file, so the
second stat sees it.

**Checked** with the `sqlite3` 3.51 command-line shell on a scratch database: with a writer
holding a row that exists only in `-wal`, a copy of the database and `-wal` returns that row, a
copy of the database alone does not, and the source directory's file list and file hashes are
identical before and after. It has **not** been run with the repository's driver
(`modernc.org/sqlite`); `tasks.md` 6.1 does that.

Costs, accepted: one copy per pass that needs a lookup, and a short-lived second copy of the
titles and first prompts on disk, inside clio's own data directory.

**Rejected: reading in place.** Measured on a copy of the sample database with
`modernc.org/sqlite` v1.64.0:

| Situation | `mode=ro` | `mode=ro&immutable=1` |
|---|---|---|
| No writer, no `-wal`/`-shm` | Reads, but **creates `-wal` and `-shm` files and leaves them** | Reads, creates nothing |
| Row committed but only in `-wal` | Sees it | **Does not see it** |
| Writer commits during an open read | Commit succeeds | Not affected, takes no locks |
| Checkpoint during an open read | `PASSIVE` ran only partly, `RESTART` returned busy | Not affected |
| Writer closes during an open read | `-wal` and `-shm` stay behind, data intact | Not tested |

Neither mode is right in both states. Choosing per lookup still leaves a race in which
`mode=ro` creates empty `-wal` and `-shm` files in `agy`'s directory, and `mode=ro` can make a
checkpoint wait.

## 7. Token usage

- Columns: `input_tokens` → input, `cache_read_tokens` → cache read, `output_tokens` → output.
  Any other numeric `*_tokens` key goes to `categories_json` and `usage_unmapped`, as elsewhere.
  Only `*_tokens` keys are passed to `addCategories`; otherwise `step_index` would be counted.
- **`input_tokens` excludes cache reads.** In the sample, step 3 has 2,568 input and 9,826 cache
  read tokens, so the second cannot be part of the first. Their sum, 12,394, is close to the
  previous step's input plus output, 12,371. The total is therefore input + output + cache read,
  the derived sum Claude Code uses (`finish(…, true)`).
- Rows are per model. A step with no `model` uses `(unknown)`.
- Steps are deduplicated by `response_id`, with the later one winning. A `PLANNER_RESPONSE`
  without a `response_id` or token fields counts in `usage_skipped` and is not summed, following
  the Claude Code rule for events without a uuid.
- Whether `output_tokens` includes thinking tokens is unknown, and the docs will not claim it.

## 8. Activity targets and clio's own calls

`write_file` and `edit_file` give a `file` target from `Path`, and `run_command` a `command`
target from `CommandLine`. The argument names differ from those in `activityField` and
`toolUseSummaryMemo`, so the adapter has its own mapping, as Codex does. File contents are not in
the tool-use message, but they remain, redacted, in `raw_json`, as for Claude Code.

A denied command is recorded like any other. The other sources also record calls, not outcomes.

Calls with clio's MCP prefix (`mcp__clio__`) are dropped. Results have no call id, so every
`GENERIC` step up to the next `PLANNER_RESPONSE` or `USER_INPUT` is dropped with them. In a mixed
step this loses an unrelated result, which is better than clio indexing its own output. How `agy`
names MCP tools is **unverified**. If the prefix differs, the guard does nothing, so the gate
checks it.

## 9. Other platforms

Recommendation: no platform switch, and no support claim beyond macOS. The root is built from
the home directory on every system, as for Codex. If `agy` stores data elsewhere on Windows or
Linux, the directory does not exist and nothing happens. If the layout matches, transcripts are
indexed. On Windows, a URI such as `file:///C:/x` decodes to `/C:/x`, which `filepath.IsAbs`
rejects there, so the project path stays empty rather than wrong. Drive-letter conversion waits
for a real sample.

## 10. Ship gate

The registry entry and the call in `NewWithBuiltinSources` land together, last. Merging the
parser earlier is safe because nothing reaches it, and a release cut from `main` cannot expose a
half-verified source by accident.

**Blocks release.** Needs a person to run `agy`:

| Sample | Until then | Question to answer |
|---|---|---|
| Interactive session, several turns | Unknown types counted, unwrapped user text kept | Same step types and wrapper? Is `step_index` still unique? |
| Successful `run_command` | `GENERIC` stored as is | Is output in `GENERIC.content`? What does an async command look like? |
| Tool output over 64 KiB | Shared `truncateForFTS` and line cap | Does `agy` shorten it, and does it mark that? |
| Several tool calls in one step | One tool-use message per call | How do results follow the calls? |
| Byte-prefix snapshots of a live session | Whole-file replay | Are earlier bytes ever rewritten? |
| Summaries database while `agy` runs | Copy per pass, with retry | Does `-wal` exist? When is the row written? What does `title` hold? Does the stat check ever fail twice? |
| A call to clio's MCP server from `agy` | Guard on `mcp__clio__` only | What is the tool name? |

If `agy` cannot call MCP servers in this setup, record that and drop the last row.

**Does not block release**, but is listed as a known limit in the docs: subagent conversations
(indexed flat, no parent link), image attachments, other `agy` versions, Windows and Linux.

A sample that contradicts this design changes the specs in this change first, then the code.

**If a mapping is wrong after release**, unchanged transcripts are skipped, so a fix needs
`clio index --full`, and the changelog must say so. If the source is ever removed, migration
`0014_drop_gemini.sql` is the template. Keeping the adapter in one file, with one registry entry
and one registration call, keeps that removal small.

## 11. Rejected

- **Deriving the project from `cache/last_conversations.json`.** It records only the latest
  conversation per directory.
- **Reading `conversations/<id>.db`.** The protobuf schema is undocumented, and nothing v1 needs
  is only there.
- **Reviving the Gemini adapter.** The format differs: no `$set` log, no id upserts. Only the
  whole-file replay mechanism carries over.
