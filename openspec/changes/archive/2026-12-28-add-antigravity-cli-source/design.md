# Design: add the Antigravity CLI source

## 1. What is known, and what is not

**Observed** in five short headless conversations, `agy` 1.6.4, macOS arm64, 2026-12-26. The
first batch is `3aa3a3ef` and `e18d3964`; the second is `a3cc19a0`, `a70993e1` and `5a7b4999`:

- One JSON object per line, each file ending in a newline. Fields on every line: `step_index`,
  `source`, `type`, `status`, `created_at` (RFC 3339, UTC, whole seconds). `step_index` runs from
  0 without gaps.
- `type` is `USER_INPUT` (`source` `USER_EXPLICIT`), `PLANNER_RESPONSE` (`MODEL`), `GENERIC`
  (`MODEL`) or `SYSTEM_MESSAGE` (`SYSTEM`). `status` is `DONE`, or `ERROR` on one `GENERIC` step
  that also has an `error` field.
- Every `PLANNER_RESPONSE` has `model`, `input_tokens`, `cache_read_tokens`, `output_tokens`
  and a `response_id`, unique across all 13 such steps. `content`, `thinking` and `tool_calls`
  are optional. In these samples a step has either `content` or `tool_calls`, never both.
- Tool calls are `{name, args}` with **no call id**, and results name no call. One step held two
  calls (`5a7b4999`); its two results followed directly, in call order.
- Tools seen: `write_file` (`Path`, `Content`, `Overwrite`), `edit_file` (`Path`, `Target`,
  `Replacement`), `read_file` (`Path`), `run_command` (`CommandLine`, `WaitMsBeforeAsync`,
  `toolSummary`).
- All 8 `GENERIC` steps start with a `Created At:` and a `Completed At:` line. A successful
  `run_command` also has the field `exit_code` (0), and its text continues with
  `Command exited with code 0.`, a blank line and `Command output:` (`a3cc19a0`).
- **Long output is shortened by `agy` even in `transcript_full.jsonl`.** An output file of 128,957
  bytes became 10,318 characters of `content` (`a70993e1`): the start and the end, a notice after
  the two time lines that links the full `output.txt`, and
  `<truncated 119069 of 128957 bytes from the middle of the output>` at the cut. No field says
  so. Only `transcript.jsonl` has `truncated_fields`, and its text is shorter still.
- `.system_generated/steps/<step_index>/output.txt` holds the output without the time lines. It
  exists for both successful commands and an `edit_file`, but **not** for the two `read_file` steps.
- `.system_generated/logs/` also has `chunks/transcript/00000000.jsonl` and
  `chunks/transcript_full/00000000.jsonl`, byte-identical to the two main files. Each
  conversation therefore has **four** `.jsonl` files.
- `--continue` added steps to the same file in both conversations that used it, each time with
  one `SYSTEM_MESSAGE`. For `5a7b4999` a copy taken before continuing (2,155 bytes) is an exact
  prefix of the file afterwards (4,126 bytes).
- `conversation_summaries.db` (first batch) is in WAL mode (file header bytes 18–19 are
  `02 02`). In both rows `title` is empty, `preview` equals the first user request and
  `workspace_uris` has one `file://` URI. Both rows have `non_top_level = 1` with an empty
  `parent_conversation_id`, so `non_top_level` does not identify a subagent.

**Not observed.** Nothing below may be assumed in code:

- whether the main file is ever shortened, for example if `agy` compacts a very long
  conversation (seen only up to three chunks, about 280 KB; §2);
- whether earlier bytes are ever rewritten outside that one `--continue` (§4);
- interactive mode, a command that exits non-zero, a command that continues in the background,
  subagents, image attachments, MCP tool names;
- whether results of parallel calls always follow call order;
- the length at which `agy` shortens output, whether it also shortens other fields, and how long
  `output.txt` is kept;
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
enforced, because five samples do not establish one.
The second batch does not change this rule: the chunk files are deeper and named differently, and
`steps/` holds no `.jsonl`.

**Why `transcript_full.jsonl`:** both files hold the same steps in the samples, but
`transcript.jsonl` encodes each tool argument a second time as a JSON string and has no
`response_id`, which usage deduplication needs.

**Problem: not owning the other three files is not enough today.** `claudeCodeSource.Owns` accepts
any `.jsonl`, and `WalkSessionFiles` returns every `.jsonl` below every root. Running the
current binary on the second batch, placed under a scratch Codex root, produced three sessions
with source `claude-code` and no messages: `transcript`, `transcript_full` and `00000000`. All
conversations collapse onto those ids, and `doctor` warns about orphan sessions.

| Option | Assessment |
|---|---|
| Fallback never claims a file under another registered source's root | **Chosen.** One check in `Ingester.sourceFor`, so it covers full scans and the watcher's direct `IngestFile` calls. It enforces what the spec already requires. |
| Adapter owns every `.jsonl` below its root and returns nothing for the others | Rejected. No shared code changes, but `Owns` stops meaning "will index", and the files are reopened on every pass. |
| Skip the file name in `WalkSessionFiles` | Rejected. The watcher queues changed files without walking, so the phantom session would still appear. |

Rollout files under `~/.codex/sessions` route as before. A stray `.jsonl` there stops being
indexed as an empty Claude Code session. Rows already stored for one are left alone.

No source reads such a file any more, so the rest of clio treats it as ignored rather than
broken. The Codex registry entry declares `IsTranscript`, the same function `codexSource.Owns`
uses. `doctor` counts rows for files below a root that its source does not accept as `ignored`
in source reconciliation and index freshness, without failing. `clio index --full` does not
report their pruned `raw_json` as unrestored, and `prune-raw` and raw retention no longer prune
them, since no re-index could bring it back.

**`doctor` coverage.** `coverageBySource` compares every `.jsonl` below a root with the tracked
files, so N conversations would show `4N on disk, N tracked` and fail for good. `registry.Entry`
therefore gets one optional field, `IsTranscript func(root, path string) bool`, where nil means
every `.jsonl`. The Antigravity entry sets it, `antigravitySource.Owns` calls the same function,
and coverage counts matching files only, reporting the rest as an ignored count. The function
belongs in `registry` because `doctor` and `ingest` can both import that package, while
`registry` cannot import `ingest`: `internal/db` imports `registry`, and `ingest` imports `db`.
The ignored count is then 3N; a different ratio is not an error, since more chunks may appear.

**The watcher must not follow `steps/`.** It adds every directory below a root, and `agy` can
create one directory per step. On macOS, fsnotify opens every watched directory and every file in
it: watching 200 such step directories took 406 file descriptors in a test. A large history would
use tens of thousands, against a per-process limit of 92,160 on the test machine. The watcher
therefore asks the source which directories can lead to a transcript. For Antigravity these are
the root, `<conversation_id>`, `.system_generated` and `logs`; `steps` and `chunks` are skipped.
Sources that do not answer are watched as today. The 60-second full walk still covers missed
events.

**Chunks are byte slices of the main file, and the main file stays complete** (sample `04458ac0`,
seventh batch). Each chunk file is exactly 102,400 bytes, the last one holds the remainder, and
the cut does not fall on a line boundary: the first chunk ends in the middle of a JSON line. The
chunks joined in name order are byte-identical to the main file, at 141,172 bytes (two chunks)
and again after a `--continue` at 282,634 bytes (three chunks), and the first 141,172 bytes did
not change. `transcript.jsonl` follows the same rule. Earlier samples had one chunk only because
they were under 100 KiB.

- **Chunk files are not read.** A single chunk is not valid JSONL, and the main file has
  everything.
- **Lost beginning is still refused**, as a guard for what was not observed (a conversation far
  larger than 280 KB, or one that `agy` compacts). A file's starting step is the first
  `step_index` read, less one for each line before it that has none (unreadable, `{}`, `null`).
  If clio already holds messages for the session and the file starts later than the one they
  were indexed from, or has no line with a `step_index`, `ParseFile` returns an error. Nothing
  is committed, the old rows stay, and `doctor` keeps reporting the file. If clio holds nothing
  yet, it indexes what is there and logs a warning, and the conversation keeps being indexed as
  it grows. The starting step is kept as `step:N` in `ingest_state.head_fingerprint`, which only
  incremental resume reads and a whole-file-replay source never does, so no migration is
  needed. A row without the mark counts as starting at step 0. Known limit: the guard looks only
  at where a file starts, so one that starts at the same step but holds less is accepted and
  replaces what was indexed.

## 3. Step mapping

| Step | Stored as |
|---|---|
| `USER_INPUT` + `USER_EXPLICIT` | user message, unwrapped |
| `PLANNER_RESPONSE` | `thinking`, then `content` as assistant, then one tool-use message per call |
| `GENERIC` | tool result: `content`, or `error` if `content` is empty |
| `SYSTEM_MESSAGE` reporting a finished background task (see below) | tool result |
| any other `SYSTEM_MESSAGE` | nothing; not counted as unparsed |
| anything else, including `USER_INPUT` from another `source` | nothing; counted as unparsed |

- **Background task reports are the one `SYSTEM_MESSAGE` that is indexed** (maintainer decision,
  2026-12-26). A command that outlives `WaitMsBeforeAsync` leaves a `GENERIC` step with `status`
  `RUNNING` that is never rewritten, and its output appears only in a later `SYSTEM_MESSAGE`
  (sample `3ea644d0`). A step is a task report when its `<SYSTEM_MESSAGE>` element holds a
  `[Message]` line with `sender=<this conversation's id>/task-<digits>` and the words
  `finished with result:`. The stored text is what follows `content=` up to
  `</SYSTEM_MESSAGE>`, redacted and capped like any tool result. It is not a turn. This relies on
  text that is not a documented format and was seen once. If it stops matching, the step is
  skipped like every other `SYSTEM_MESSAGE`, so the failure mode is missing output, never
  indexed noise. The restart notice inserted on `--continue` does not match and stays skipped.
- **Unknown types are counted, not guessed.** `doctor` then reports unparsed lines, which is
  how a format change becomes visible. The cost is a warning for every `agy` user if interactive
  mode has a harmless extra type. The ship gate is there to find that before release.
- **`GENERIC` as tool result** is the cautious reading of an uninformative name: search excludes
  tool output by default, so a wrong guess does not surface as something a person said.
- **Tool results lose only their two time lines.** If the first line is `Created At: ` and the
  second `Completed At: `, each followed by an RFC 3339 time, both are removed. They opened all 8
  results seen, across all four tools and the failed step, and would otherwise match searches and
  fill snippets while repeating the step's own timestamp. Any other start is kept as written.
  `raw_json` keeps everything.
- **`Command exited with code N.` and `Command output:` stay.** The first is worth searching, and
  it is the only place the code reaches `content`: `exit_code` is not stored separately, since
  clio has no column for it and no other source provides one. Removing the second alone would
  gain nothing.
- **Results are not matched to calls.** clio stores no such link for any source, so each result is
  its own message in file order. Guessing by position would add a claim that one sample cannot
  support. The only place that depends on the grouping is the guard in §8, which drops the whole
  group.
- **All messages from one line share that line's redacted `raw_json`**, as for Claude Code.

**Output that `agy` shortened.** v1 indexes the shortened text and does not read `output.txt`:

- It is not reliably there: the `read_file` steps have none, and how long it is kept is unknown.
- The gain is limited. `truncateForFTS` keeps 64 KiB, so the middle of the 128,957-byte sample
  would be lost anyway, for about six times the indexed text of each long result.
- Change detection, `raw_json` restore and retention all work on one source file. Text from a
  second file would escape all three, and a late or deleted `output.txt` would go unnoticed.
- It would copy more command output, the likeliest place for secrets, into the index. Redaction
  is pattern-based and would not catch everything.
- Search excludes tool output by default, so few searches would benefit.

**Making the gap visible.** `agy`'s notice and its `<truncated …>` line are kept in the stored
message, so anyone reading the result with `clio show` or `read_session` sees that text is missing
and where the full output was. clio does not parse the notice, so a wording change breaks nothing.
`docs/USAGE.md` states that the middle of long outputs cannot be found by search. `doctor` does
not report it: nothing is wrong with the index, and the user could not fix it.

**User text.** Take what follows the opening `<USER_REQUEST>` up to the **last**
`</USER_REQUEST>`, and drop the rest. This removes metadata elements clio has never seen, and
keeps a request that itself mentions the tags. If there is no wrapper, which interactive mode
might produce, remove only complete `<ADDITIONAL_METADATA>` and `<USER_SETTINGS_CHANGE>` elements
and keep everything else. Indexing some metadata is a smaller error than losing what the user
wrote.

The order is: remove `<private>` elements, unwrap, redact, trim, then the emptiness check.
Redaction cannot run first: its patterns allow line breaks after `token:` or `password=`, so a
request ending that way would have the closing tag taken for the secret and agy's metadata
indexed as the user's words. Removing `<private>` first means a prompt that was only a private
block does not become an empty turn. `stripHarnessWrappers` is not reused: its tags
are Claude Code's.

## 4. Whole-file replay or incremental

| | Whole-file replay | Append-only incremental |
|---|---|---|
| If an earlier step is rewritten | Correct | Can keep stale text. The fingerprints cover the first 512 bytes and the 512 bytes before the stored offset, so a change between them goes unnoticed |
| Usage | Summed in the same pass | Needs a separate whole-file scan, as Claude Code has, because steps carry per-step counts |
| clio's own calls | The call is always in view, so its results can be dropped (§8) | A result can arrive in a later pass than its call, with no id to link them |
| Cost per change | Grows with conversation length, and rewrites that session's FTS rows | Grows with the new bytes |
| Changing later | Safe to replace with incremental | Moving to replay needs `clio index --full` to repair rows |

**Recommendation: whole-file replay for v1.** Its failure mode is slowness, which can be
measured. The failure mode of incremental is stale text that nothing reports. The mechanism
exists and is tested (`wholefilereplay_test.go`).

The byte-prefix check on `5a7b4999` does not change this. It supports append-only for one
headless `--continue`, compared before and after. Later batches add: live copies during a headless run and during a four-turn
interactive session, and across a second and third chunk file, were each a byte prefix of the
next. Editing a turn, other `agy` versions and compaction were not sampled. The usage and MCP rows above would favour
replay even if append-only were certain.

The cost is real. The watcher batches events every 500 ms, so an active long conversation would
be rewritten back to back, and repeated FTS rewrites leave tombstones, which `doctor`'s `fts
bloat` check exists to catch. On a synthetic 5,000-step transcript one replay took a median of
2.5 to 3.2 s (`measurements.md`), far over the batch window.

**Decision (maintainer): keep whole-file replay and limit how often it runs.** The limit is in
the watcher, only for sources whose `WholeFileReplay` is true, and its state is in memory:

- A replay under **250 ms** (half the batch window) is not limited.
- After a slower one, the next read of that file waits **5 times** as long as it took, which
  aims at about a sixth of the time spent replaying it. Measured: 17.1 to 18.0% with appends
  every 2 s on a simulated clock, not counting full passes.
- The wait is at most **30 s**, below the 60 s backstop. Beyond a 6 s replay this cap wins and
  the share rises. The cap bounds how far the index lags only while replays commit (below).
- A replay is given up, indexing nothing, when the file changed while it was read. The watcher
  keeps the file and tries again after 500 ms, up to **3** times in a row; after that each such
  read is followed by the usual wait. A file appended to more often than reading and parsing it
  takes is not indexed until the writer pauses, whatever the schedule: at one append per 200 ms
  for 3 minutes the longest wait was 1 m 55 s (`measurements.md`).
- A deferred file is read when due, whether or not it changed again, so the index ends up
  complete. Full passes (`IngestAll`: the backstop, `clio index`, catch-up) are not limited. At
  shutdown nothing is flushed; the next start's catch-up reads what was waiting.

Claude Code and Codex read only new bytes and are unaffected. Known limit: what the watcher
remembers about a file's pace is not removed when the transcript is deleted; it stays in memory
until the watcher stops.

**When to switch.** All of the following, as a separate change:

- repeated snapshots *during* an interactive session, not only before and after, are each a byte
  prefix of the next, including across a cancelled or edited turn if `agy` offers one;
- the same holds when a second chunk file appears;
- it holds on at least one other `agy` version;
- task 7.4 or real use shows that replay cost matters;
- usage gets its own whole-file scan, and dropping results of clio's own calls works across
  passes.

Replay also replaces history. If `agy` removes steps from the end of a transcript, they leave
clio's index as well, as with the existing sources when a file shrinks. A transcript that lost its
beginning is refused instead (§2).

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
own `sessions` row and returns that. The title is kept the same way (below).

**A late summary row must still be picked up.** clio may ingest within 500 ms of the last step.
If the row appears after that, the transcript never changes again and the session is skipped
forever. This is most likely for one-shot `agy -p` runs. `IngestAll` therefore ends with one
query for Antigravity sessions without a project path and, only if there are any, one database
lookup for them. Some sessions never get a path, so the process remembers the size and
modification time of the database and `-wal` it last answered from, with the sessions it asked
about; while both are unchanged and no other session lacks a path, nothing is copied. A lookup
that could not be answered is not remembered. It fills `project_path` only when empty and touches nothing else. This goes
behind a small optional interface that only this adapter implements, so `Source` stays as is.

**Title:** the database `title` if non-empty, else `titleFrom` on the first user message.

> **Differs from the instruction** to use `title`/`preview`: `preview` is not used. In both
> rows seen it is just the first user request, which the transcript already provides. Whether
> `agy` shortens it is unknown, and a shortened preview could cut off a closing `</private>`,
> which would put private text in the title.

For the same reason the database `title` is ignored when any user step contains a `<private>`
element: a generated title may paraphrase the private text, and no filter can detect that. It
is ignored for the same reason when any line of the transcript was skipped or not understood
(the lines counted as unparsed), since that line may have held one. In both cases a stored title
is not kept either, because it may be an earlier database title.

The database title is likewise not used, fresh or stored, when the file ends in a line still
being written, or its first readable step is not step 0 (or no line has a `step_index`): what
was not read may have held a `<private>` element. An unfinished line is not counted as
unparsed, or `doctor` would report every conversation in progress.

Otherwise, when the database is there but cannot be read (the copy failed, it is over the size
limit, or opening or querying it failed), the stored title is kept, redacted again, so that a
failed copy does not rename sessions and a later pass rename them back. "No row" is an answer,
and so is no database file: the title is then derived from the first user message. Keeping a
stored title without a database would also keep text the user has since removed from that
message, or that newer redaction rules cover, and no `index --full` would clear it. While a
database is unreadable the title does not follow a rewritten first message. A
title that changes without a transcript change is picked up on the next change or by
`clio index --full`.

## 6. Reading a database another program is writing

**Decision (maintainer, 2026-12-26): copy, then read the copy.** clio never opens `agy`'s
database through SQLite. It opens `conversation_summaries.db` and, if present,
`conversation_summaries.db-wal` with plain read-only file opens, copies them into a private
directory, and queries the copy. clio's README promises that it is read-only against the data
it indexes; this is the only way to keep that promise in every race.

How a pass uses it:

1. On the first lookup of an ingest pass, stat both files, lock a file in a new `0700`
   directory under clio's own data directory, copy them into that
   directory (files `0600`), and stat them again. `-shm` is not copied;
   SQLite rebuilds it from the copied `-wal`.
2. If size or modification time of either file changed between the two stats, discard the copy
   and try once more. If it changed again, the lookup is "unavailable" for this pass.
3. Open the copy, run primary-key queries for the sessions of this pass, close it, and remove
   the directory when the pass ends, on success or failure.
4. At the start of a full pass, and before the first copy of any pass, remove leftover copy
   directories from crashed runs. Indexing a file of another source does not look. A directory
   is in use while its owner holds the `flock` on its `lock` file, whatever its pid now names.
   Where there is no lock file to ask (Windows), it is removed when its pid is not running, or
   when it is more than 24 hours old. Only directories named like a copy, directly inside an
   absolute clio data directory, are removed.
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
  the Claude Code rule for events without a uuid. Such a step does not replace the counts of an
  earlier step with the same id.
- Whether `output_tokens` includes thinking tokens is unknown, and the docs will not claim it.

## 8. Activity targets and clio's own calls

`write_file`, `edit_file` and `read_file` give a `file` target from `Path`, and `run_command` a
`command` target from `CommandLine`. Reads count as touching a file because Claude Code's `Read`
does too (`activityField`); the `tool` target tells them apart. The argument names differ from
those in `activityField` and `toolUseSummaryMemo`, so the adapter has its own mapping, as Codex does. File contents are not in
the tool-use message, but they remain, redacted, in `raw_json`, as for Claude Code.

A denied command is recorded like any other. The other sources also record calls, not outcomes.

`agy` does not give each MCP tool its own name. Every MCP call is the tool `call_mcp_tool` with
arguments `ServerName`, `ToolName` and `Arguments` (sample `ca1373b0`, where clio was registered
against an empty index). For any server, the tool-use message names the server and the tool and
leaves `Arguments` out, and the `tool` target is `call_mcp_tool`.

Calls whose `ServerName` is `clio` are dropped. Results have no call id, so every `GENERIC` step
up to the next `PLANNER_RESPONSE` or `USER_INPUT` is dropped with them. In a mixed step this
loses an unrelated result, which is better than clio indexing its own output. The same applies
after a line that cannot be read, since it may have been the call. A dropped result that reports
a background task also drops that task's later report. Only the sentence the result opens with,
after its time lines, counts (`Tool is running as a background task with task id:
<conversation_id>/task-<n>`): clio's own search results can quote it. If a line that cannot be
read or is not understood follows a clio call, before the next `PLANNER_RESPONSE` or
`USER_INPUT`, it may have been that sentence, so for the rest of the file a report is kept only
when its task was seen starting in a kept result.
No clio call running in the background has been observed. Two limits: the
server name is whatever the user chose in `agy mcp add`, so clio registered under another name
is not recognised; and before its first MCP call `agy` reads
`~/.gemini/antigravity-cli/mcp/<server>/instructions.md` and `<tool>.json` with `read_file`,
which are indexed like any other file read. They hold clio's tool descriptions, not search
results. Known limit: what is dropped for clio's sake is not counted anywhere, so `doctor` does
not show how far the dropping reached. Known limit: when both the line of a clio call and the
task notice right after it cannot be read, nothing says a clio call was made, so the later
report of clio's background call can be indexed.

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

**Answered by the second batch:**

| Question | Sample | Answer |
|---|---|---|
| Successful `run_command` | `a3cc19a0` | Output is in the next `GENERIC` step's `content`, after an exit-code line; `exit_code` field added |
| Long tool output | `a70993e1` | Shortened in the middle, marked only in the text; handled in §3 |
| Several tool calls in one step | `5a7b4999` | One `GENERIC` step per call, directly after, in call order (one case) |
| Does `--continue` append? | `5a7b4999` | Yes, byte for byte (one case); not enough to change §4 |
| A command that exits non-zero | `cc77c385` (third batch) | Still `GENERIC` with `status` `DONE` and no `error`; only `exit_code` (1) and the exit-code line differ |
| Are earlier bytes rewritten during a headless run? | `24c1c2dc` (third batch) | No: 66 copies taken 0.4 s apart, 4 distinct sizes, each a prefix of the next and each ending on a full line (one headless conversation) |
| A command that runs past `WaitMsBeforeAsync` | `3ea644d0` (fourth batch) | The result step is `GENERIC` with `status` `RUNNING` and no `exit_code`, and is never rewritten. The output arrives later in a `SYSTEM_MESSAGE` step whose text names `sender=<conversation_id>/task-<n>` |
| Interactive session, several turns | `a98d8632` (fifth batch, TUI driven by `expect`) | Same step types, wrapper and fields as headless; `step_index` unique; no `SYSTEM_MESSAGE` between turns |
| Are earlier bytes rewritten during an interactive session? | `a98d8632` | No: 11 distinct sizes over four turns, each a prefix of the next, each ending on a full line (one conversation) |
| A command left waiting for approval when `agy` exits | `adb32913` | `GENERIC` with `status` `CANCELED`, content `Step was canceled`; stored like any other `GENERIC` |
| What does `title` hold? | `a98d8632`, `adb32913` | Interactive sessions get a model-written summary title, and `preview` equals it; headless sessions have an empty `title` |
| A call to clio's MCP server from `agy` | `ca1373b0` (sixth batch) | The tool name is `call_mcp_tool`, with `ServerName`, `ToolName` and `Arguments`; the result is an ordinary `GENERIC` step |
| A conversation with a second chunk file | `04458ac0` (seventh batch) | Chunks are 102,400-byte slices; joined, they equal the main file, which stays complete and keeps growing (up to three chunks) |
| Summaries database while `agy` runs | third batch | `-shm` and `-wal` appear when `agy` starts (`-wal` 0 bytes, later 20,632) and are removed when it exits; `title` is empty in all 7 rows |

**Decided after the fourth batch:** background task reports are indexed, other system messages
are not (§3).

**Blocks release:** nothing is left on this list. Every sample the first version of this gate
asked for has been taken, all on `agy` 1.6.4, macOS arm64, by one person on one day. The
fixtures in `tasks.md` §1 are built from them.

**Does not block release**, but is listed as a known limit in the docs: subagent conversations
(indexed flat, no parent link), image attachments, conversations beyond three chunks or after a
compaction, other `agy` versions, Windows and Linux.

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
