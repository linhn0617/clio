## ADDED Requirements

### Requirement: Antigravity CLI transcripts are discovered by their exact layout

The system SHALL ingest Google Antigravity CLI (`agy`) transcripts from
`~/.gemini/antigravity-cli/brain/<conversation_id>/.system_generated/logs/transcript_full.jsonl`.
The `antigravity` adapter SHALL own exactly the files whose path below the `brain` root has
that shape and no others, and the session uuid SHALL be the `<conversation_id>` directory
name. The other `.jsonl` files of a conversation, `logs/transcript.jsonl` and everything under
`logs/chunks/`, SHALL NOT be indexed by any adapter. The source SHALL be registered only when the `brain` directory exists;
its absence is not an error. The source SHALL be opt-in on read surfaces through the source
registry, with `claude-code` remaining the default.

#### Scenario: A conversation is indexed once

- **WHEN** a conversation directory holds `transcript_full.jsonl`, `transcript.jsonl`,
  `chunks/transcript/00000000.jsonl` and `chunks/transcript_full/00000000.jsonl`
- **THEN** exactly one session SHALL be indexed, with `source` `antigravity` and the
  conversation directory name as its uuid, from `transcript_full.jsonl`
- **AND** no session named `transcript`, `transcript_full` or `00000000` SHALL exist

#### Scenario: Other files below the root are not claimed

- **WHEN** a `.jsonl` file exists elsewhere below the `brain` root
- **THEN** no adapter SHALL index it

#### Scenario: Antigravity is not installed

- **WHEN** `~/.gemini/antigravity-cli/brain` does not exist
- **THEN** the source SHALL NOT be registered with the ingester and indexing SHALL proceed
  without an error or warning

#### Scenario: Antigravity sessions are opt-in

- **WHEN** a read command runs without `--source` over an index holding Antigravity sessions
- **THEN** no Antigravity session SHALL be returned, and `--source antigravity` SHALL return them

### Requirement: Antigravity transcripts are replayed as whole files

The `antigravity` adapter SHALL be a whole-file-replay source: that `agy` only ever appends to a
transcript has been seen once but not established, so a changed file SHALL be re-read from offset 0 and
its rows replaced. Each complete line SHALL be handled independently, in file order: a line
that is not valid JSON, exceeds the line cap, or has an unrecognised step `type` SHALL be
skipped and counted as unparsed without affecting the other lines. A repeated `step_index`
SHALL be logged and its text kept, never silently dropped.

A file's starting step is the first `step_index` read, less one for each line before it that
has none. When messages are already indexed for the session and the file starts later than the
one they were indexed from, or no line has a `step_index`, the pass SHALL fail without changing
any stored row or the file's stored offset, so the file stays visible to `doctor`. When nothing
is indexed for the session yet, the available steps SHALL be indexed and a warning logged, and
later versions of the file with the same starting step SHALL be accepted.

#### Scenario: A continued conversation

- **WHEN** a conversation is indexed, then continued so its transcript gains further steps
- **THEN** its rows SHALL equal a from-scratch ingest of the final file, with no duplicates

#### Scenario: An earlier step is rewritten

- **WHEN** an already indexed transcript is rewritten so an earlier step's text differs
- **THEN** the indexed text SHALL be the new text and the old text SHALL NOT remain searchable

#### Scenario: A transcript that lost its beginning does not erase history

- **WHEN** an indexed transcript is replaced by one whose first step has `step_index` 40
- **THEN** every previously indexed message SHALL remain searchable, on an incremental and on a
  full re-index, and `doctor` SHALL report the file as not reconciled

#### Scenario: A first line without a step index

- **WHEN** an indexed transcript is replaced by one whose first line is `{}` and whose next has
  `step_index` 40, or by one with no readable step
- **THEN** every previously indexed message SHALL remain

#### Scenario: A conversation first indexed without its beginning

- **WHEN** a transcript starting at `step_index` 40 is indexed and then grows
- **THEN** the new steps SHALL be indexed, and a later version starting after step 40 SHALL be
  refused

#### Scenario: An unknown step type stays visible

- **WHEN** a transcript contains a step whose `type` is not one of the recognised types
- **THEN** the step SHALL be counted in `unparsed_lines` and every other step SHALL be indexed

### Requirement: Antigravity steps map to clio roles

The system SHALL map steps as follows: `USER_INPUT` with `source` `USER_EXPLICIT` to a user
message; `PLANNER_RESPONSE` to a thinking message from `thinking`, an assistant message from
`content`, and one tool-use message per `tool_calls` entry, in that order and each only when
non-empty; `GENERIC`, whatever its `status`, to one tool-result message from `content`, or from
`error` when `content` is empty. Tool results SHALL be stored in file order and SHALL NOT be
attributed to a particular call. A `USER_INPUT` step with any other `source` SHALL be treated as an unrecognised step.
A `SYSTEM_MESSAGE` step SHALL be stored as one tool-result message only when its
`<SYSTEM_MESSAGE>` element contains a `[Message]` line with
`sender=<conversation_id>/task-<digits>`, where `<conversation_id>` is the session's own id, and
the words `finished with result:`; the stored text SHALL be what follows `content=` up to
`</SYSTEM_MESSAGE>`. Every other `SYSTEM_MESSAGE` step SHALL be skipped. No `SYSTEM_MESSAGE`
step SHALL be counted as unparsed or as a turn.

A user message SHALL contain only the text inside the `<USER_REQUEST>` element, ending at the
last `</USER_REQUEST>` in the step; everything after it, including `<ADDITIONAL_METADATA>` and
`<USER_SETTINGS_CHANGE>`, SHALL be dropped. A step with no `<USER_REQUEST>` opener SHALL lose
only complete `<ADDITIONAL_METADATA>` and `<USER_SETTINGS_CHANGE>` elements and keep the rest;
an opener without a closer SHALL keep all text after the opener. A user step that is empty
after this SHALL NOT produce a message or count as a turn. Unwrapping SHALL run after
`<private>` removal and before secret redaction, and SHALL NOT alter `raw_json`.

A tool result whose first two lines are `Created At: <RFC 3339 time>` and
`Completed At: <RFC 3339 time>` SHALL be stored without those two lines; the rest, including the
exit-code line and any truncation notice written by `agy`, SHALL be kept as written. A result that
starts any other way SHALL be kept whole. The system SHALL NOT read the
`.system_generated/steps/<step_index>/output.txt` files.

#### Scenario: Wrapper and metadata are not indexed as user text

- **WHEN** a user step wraps `change the file` in `<USER_REQUEST>` followed by
  `<ADDITIONAL_METADATA>` and `<USER_SETTINGS_CHANGE>` elements
- **THEN** the user message content SHALL be exactly `change the file`

#### Scenario: A request ending where a secret would follow

- **WHEN** the text inside `<USER_REQUEST>` ends with `token:` or `password=` and metadata
  elements follow the wrapper
- **THEN** the user message SHALL contain none of the metadata

#### Scenario: The user's own text mentions a tag

- **WHEN** the text inside `<USER_REQUEST>` itself contains `</USER_REQUEST>` or
  `<ADDITIONAL_METADATA>`
- **THEN** that text SHALL be kept in the user message

#### Scenario: A system message is not a user turn

- **WHEN** a transcript contains a `SYSTEM_MESSAGE` step that is not a background task report
- **THEN** no message SHALL be stored for it, and `turn_count` and `unparsed_lines` SHALL NOT
  increase

#### Scenario: A background command reports its output

- **WHEN** a `run_command` call is followed by a `GENERIC` step with `status` `RUNNING`, and a
  later `SYSTEM_MESSAGE` from `<conversation_id>/task-2` says it finished with output
  `done-long`
- **THEN** the `RUNNING` step SHALL be stored as a tool result, the task report SHALL be stored
  as a second tool result containing `done-long`, and `turn_count` SHALL NOT increase

#### Scenario: A task report naming another conversation

- **WHEN** a `SYSTEM_MESSAGE` step carries a `sender` whose conversation id is not the
  session's own
- **THEN** no message SHALL be stored for it

#### Scenario: A successful command result

- **WHEN** a `GENERIC` step's `content` is the two time lines, `Command exited with code 0.`, a
  blank line, `Command output:` and the output
- **THEN** the stored tool result SHALL start with `Command exited with code 0.` and contain the
  output, and `raw_json` SHALL still contain the time lines

#### Scenario: Output shortened by Antigravity is recognisable

- **WHEN** a tool result contains `agy`'s notice that the output was truncated and its
  `<truncated … bytes from the middle of the output>` line
- **THEN** both SHALL be part of the stored message, and the missing middle SHALL NOT be fetched

#### Scenario: Several calls in one step

- **WHEN** a `PLANNER_RESPONSE` has two tool calls followed by two `GENERIC` steps
- **THEN** two tool-use messages and then two tool-result messages SHALL be stored in file order

#### Scenario: A failed tool step is kept

- **WHEN** a `GENERIC` step has `status` `ERROR`
- **THEN** its text SHALL be indexed as a tool result

#### Scenario: A result after an unreadable line

- **WHEN** a line cannot be read (over the cap, not JSON, or a field of the wrong type) and
  `GENERIC` steps follow before the next readable `PLANNER_RESPONSE` or `USER_INPUT`
- **THEN** those results SHALL NOT be indexed, since the line may have been a call to clio

#### Scenario: A clio call that runs in the background

- **WHEN** a dropped result opens, after its time lines, with `Tool is running as a background
  task with task id: <conversation_id>/task-<n>` and a task report from that task follows
- **THEN** the report SHALL NOT be indexed

#### Scenario: A clio result quotes a task notice

- **WHEN** a dropped result holds that sentence anywhere but at its opening
- **THEN** reports of the quoted task SHALL be indexed

#### Scenario: The line after a clio call cannot be read

- **WHEN** a clio call is followed by a line that cannot be read or is not understood, before the
  next `PLANNER_RESPONSE` or `USER_INPUT`
- **THEN** a later report whose task was not seen starting in an indexed result SHALL NOT be
  indexed

### Requirement: Antigravity project path and title come from the summaries database

The system SHALL read a conversation's `workspace_uris` and `title` from the
`conversation_summaries` table of `~/.gemini/antigravity-cli/conversation_summaries.db`. The
project path SHALL be the first `file://` URI that decodes to an absolute path on the running
platform. The session title SHALL be the database `title` when it is non-empty and no user
step of the transcript contains a `<private>` element and the whole transcript was read: no
line skipped or not understood, no unfinished last line, and the first readable step is step 0.
Otherwise it SHALL be derived from the first user message. When the database file exists but
cannot be read and none of those conditions applies, a title already stored for the session
SHALL be kept, redacted again. When there is no database file the title SHALL be derived from
the first user message. A database title SHALL be redacted before it is stored.

A session SHALL be indexed even when the database is missing, unreadable, has an unexpected
schema, or has no row for it. In that case a project path already stored for the session SHALL
be kept, and otherwise it SHALL be left empty; it SHALL NOT be guessed from tool arguments. An
ingest pass over all sources SHALL retry the lookup for indexed Antigravity sessions that have
no project path, even when their transcripts are unchanged; it need not copy the database
again while the database and its `-wal` file are unchanged since it last answered for those
sessions.

#### Scenario: Project path is resolved

- **WHEN** the conversation's row has `workspace_uris` `["file:///Users/dev/my%20app"]`
- **THEN** the session's project path SHALL be `/Users/dev/my app`

#### Scenario: Summaries database is unavailable on first ingest

- **WHEN** a transcript is ingested while the database cannot be read
- **THEN** its messages SHALL be searchable and its project path SHALL be empty

#### Scenario: A later failure does not erase a known project path

- **WHEN** a session with a stored project path is replayed while the database cannot be read
- **THEN** the stored project path SHALL be unchanged

#### Scenario: A later failure does not rename a session

- **WHEN** a session titled from the database is replayed while the database cannot be read
- **THEN** its title SHALL be unchanged

#### Scenario: No database

- **WHEN** there is no database file and the first user message has changed
- **THEN** the title SHALL follow the message

#### Scenario: Part of the transcript was not read

- **WHEN** the transcript ends in an unfinished line, or does not start at step 0
- **THEN** neither the database title nor a stored one SHALL be used

#### Scenario: A skipped line rules out the database title

- **WHEN** a line of the transcript cannot be parsed and the database title is non-empty, or
  an earlier database title is stored
- **THEN** the title SHALL be derived from the private-stripped transcript text

#### Scenario: A session that never gets a path

- **WHEN** a session has no project path and the database has not changed since it last
  answered for it
- **THEN** a full pass SHALL NOT copy the database

#### Scenario: The summary row arrives after the transcript

- **WHEN** a session was indexed without a project path, its transcript has not changed since,
  and its summary row now exists
- **THEN** the next full pass SHALL fill in the project path

#### Scenario: A private span never reaches the title

- **WHEN** a user step contains `<private>…</private>` and the database title is non-empty
- **THEN** the title SHALL be derived from the private-stripped transcript text

### Requirement: The Antigravity summaries database is never modified or blocked

The system SHALL NOT open `conversation_summaries.db` or its `-wal` file through SQLite and
SHALL NOT open either for writing. To read them it SHALL copy the database and, when present,
its `-wal` file into a private directory under clio's own data directory (directory mode
`0700`, files `0600`) and query the copy. It SHALL compare the size and modification time of
both source files before and after copying; when either changed it SHALL discard the copy and
copy once more, and when either changed again the lookup SHALL be unavailable for that pass. At
most one copy SHALL be made per ingest pass, and only when a session of that pass needs a
lookup. The copy directory SHALL be removed when the pass ends, whether it succeeded or failed,
and a copy directory left by an earlier run SHALL be removed at the start of a full pass, and
before any copy is made. A copy directory in use by a running process SHALL NOT be removed,
and one that is not in use SHALL be removed even if its owner's process id has been reused
(on platforms without file locks, once it is 24 hours old). Indexing a single file of another
source SHALL NOT touch the copy directories. When the
two source files together exceed 64 MiB the system SHALL NOT copy them and the lookup SHALL be
unavailable.

#### Scenario: Antigravity is not running

- **WHEN** the database has no `-wal` file and a lookup runs
- **THEN** the file list of the Antigravity directory and the bytes of every file in it SHALL
  be identical before and after

#### Scenario: Antigravity is writing

- **WHEN** another connection has committed a row that is still only in the `-wal` file
- **THEN** the lookup SHALL see that row, the file list of the Antigravity directory SHALL be
  unchanged, and that connection SHALL be able to commit and checkpoint while the lookup runs

#### Scenario: The database changes while it is copied

- **WHEN** a source file's size or modification time differs before and after both copy
  attempts
- **THEN** the lookup SHALL be unavailable, the session SHALL still be indexed, and no copy
  SHALL remain on disk

#### Scenario: A crashed run left a copy behind

- **WHEN** a copy directory from an earlier run exists as a full pass starts
- **THEN** it SHALL be removed before a new copy is made

### Requirement: Antigravity tool calls produce activity targets

The system SHALL extract activity targets from each Antigravity tool call at ingest time:
`write_file`, `edit_file` and `read_file` SHALL produce a `file` target from `Path`;
`run_command` SHALL produce a `command` target from `CommandLine`; every tool call SHALL produce a `tool` target.
The tool-use message SHALL contain the tool name and that path or command, and SHALL NOT
contain file contents or replacement text. Values SHALL be redacted before they are truncated.
For a `call_mcp_tool` call the tool-use message SHALL name its `ServerName` and `ToolName` and
SHALL NOT contain its `Arguments`. A `call_mcp_tool` call whose `ServerName` is `clio` SHALL produce no message and no target, and
`GENERIC` steps between such a call and the next `PLANNER_RESPONSE` or `USER_INPUT` step SHALL
NOT be indexed.

#### Scenario: clio's own search is not indexed

- **WHEN** a step calls `call_mcp_tool` with `ServerName` `clio` and `ToolName` `search`, and
  the next step is a `GENERIC` result
- **THEN** neither the call nor that result SHALL be stored, and no target SHALL be recorded

#### Scenario: Another MCP server

- **WHEN** a step calls `call_mcp_tool` with `ServerName` `github` and `ToolName` `list_issues`
- **THEN** the tool-use message SHALL name `github` and `list_issues`, and a `tool` target
  `call_mcp_tool` SHALL be recorded

#### Scenario: A file write

- **WHEN** a `write_file` call with `Path` `/repo/a.txt` is ingested
- **THEN** a `tool` target `write_file` and a `file` target `/repo/a.txt` SHALL be recorded

#### Scenario: A file read

- **WHEN** a step calls `read_file` twice, with `Path` `/repo/a.txt` and `/repo/b.txt`
- **THEN** each call SHALL record a `tool` target `read_file` and a `file` target with its path

#### Scenario: A denied command is still an attempted command

- **WHEN** a `run_command` call with `CommandLine` `ls -la` is followed by an `ERROR` step
- **THEN** a `command` target `ls -la` SHALL be recorded, as for the other sources, which
  record calls and not outcomes

#### Scenario: An unknown tool

- **WHEN** a tool call names a tool other than the four above
- **THEN** only a `tool` target SHALL be recorded

#### Scenario: A secret in a command is redacted

- **WHEN** a `run_command` call's `CommandLine` contains a secret pattern
- **THEN** neither the target nor the tool-use message SHALL contain the secret

## MODIFIED Requirements

### Requirement: Ingestion routes through pluggable source adapters

The system SHALL ingest sessions through registered source adapters, each of which owns
its root directories, file ownership, canonical session id, and whole-file parse and
metadata aggregation. The shared ingest machinery — change classification, the
message-insert transaction, `ingest_state`, FTS, cross-source collision handling, and
secret redaction — SHALL remain format-agnostic and apply to every source. Byte-offset/
fingerprint incremental resume SHALL be the default, but an adapter MAY declare that it is
reconstructed by **whole-file replay** instead; for such a source the orchestrator SHALL
parse the file from offset 0 and commit a full re-ingest whenever the file has changed,
using the stored byte offset only to detect change (skip when unchanged), never as a resume
point. Exactly one adapter SHALL own any discovered file, an adapter SHALL only own paths
under its declared roots, and registered roots SHALL be disjoint. In particular the
`claude-code` fallback SHALL NOT claim a file that lies under another registered source's root
but is not owned by that source.

#### Scenario: Claude Code remains the default source

- **WHEN** a `~/.claude/projects/**/<uuid>.jsonl` file is ingested
- **THEN** it SHALL be handled by the `claude-code` adapter and indexed exactly as before,
  using byte-offset incremental resume unchanged

#### Scenario: A file owned by no adapter is not ingested

- **WHEN** a discovered file is not owned by any registered source adapter
- **THEN** it SHALL be skipped (not indexed) and reported as unowned by diagnostics

#### Scenario: A whole-file-replay source re-ingests its whole file on change

- **WHEN** a file owned by a whole-file-replay adapter changes (grows or is rewritten)
- **THEN** the orchestrator SHALL re-read it from offset 0 and commit a full re-ingest (its
  prior rows replaced), rather than resuming from the stored byte offset
- **AND WHEN** that file is unchanged since the last pass
- **THEN** it SHALL be skipped with no reparse

#### Scenario: The fallback does not claim another source's leftovers

- **WHEN** a `.jsonl` file under a non-default source's root is not owned by that source
- **THEN** the `claude-code` adapter SHALL NOT ingest it, on a full scan or from the watcher

### Requirement: Parsers extract token usage per source
Ingest SHALL extract token usage during normal indexing for every source, each producing a
deterministic aggregate from complete state: Claude Code runs a dedicated usage pass over the
session's **original source file** (extracting only outer uuid, `message.id`,
`message.model`, and `message.usage`; deduplicated by `message.id`, or by outer uuid when
there is no string `message.id`, with the later line winning; grouped by model) — the
filtered `messages` table MUST NOT be used as the usage source, because the parser excludes
clio-MCP tool-use events that still carry usage; Codex takes the latest cumulative
`total_token_usage` observed in the session's rollout file (one rollout file is one session —
no cross-file summing) and always writes the `(mixed)` model sentinel; Antigravity sums the
`input_tokens`, `cache_read_tokens` and `output_tokens` of the `PLANNER_RESPONSE` steps read in
the same whole-file replay, counted once per `response_id` with the later step winning, and
grouped by the step's `model`. An Antigravity `PLANNER_RESPONSE` step without a `response_id`
or without token fields SHALL be counted in `usage_skipped` and not summed, and SHALL NOT
replace the counts of another step with the same `response_id`. The Claude usage scan SHALL run outside the write
transaction, SHALL cover exactly the committed complete-line watermark `[0, newOffset)` with
the same complete-line and line-cap semantics as text ingest, and the aggregate replacement
SHALL execute inside the commit transaction after message inserts and before commit — on the
main commit path only: the cross-source-conflict early-exit path SHALL be a usage no-op. A
usage scan that fails mid-pass SHALL be an atomic no-op: no replace, no delete, existing rows
retained. Codex `rate_limits` payloads SHALL be captured into quota
snapshots with the event timestamp as `observed_at` under the timestamp-guarded upsert.

#### Scenario: Claude duplicate uuids count once
- **WHEN** a Claude session file contains the same message uuid on multiple JSONL lines
- **THEN** the session's usage aggregate counts that uuid's usage exactly once, using the later
  line's values

#### Scenario: One response written as several lines counts once
- **WHEN** several assistant lines with different uuids carry the same `message.id`
- **THEN** that message's usage is counted exactly once, using the later line's values

#### Scenario: A usage-less line removes only its own uuid
- **WHEN** a later line repeats a uuid without usage and another line of the same
  `message.id` still carries usage
- **THEN** the message is still counted, from that other line

#### Scenario: Claude usage on parser-excluded events still counted
- **WHEN** a Claude session contains an assistant event whose only content block is a clio MCP
  tool call (which produces zero message rows in the text index)
- **THEN** that event's `message.usage` is still included in the session's aggregate

#### Scenario: Claude incremental tail yields full-session totals
- **WHEN** a pre-existing indexed Claude session receives new messages via incremental ingest
- **THEN** the recomputed aggregate covers the entire source file, not only the new tail

#### Scenario: Codex cumulative counter not double-summed
- **WHEN** a Codex rollout contains successive `token_count` events with growing cumulative
  totals
- **THEN** the aggregate equals the latest cumulative value, not the sum of all events

#### Scenario: Codex tail without token events is a no-op
- **WHEN** an incremental read of a Codex rollout tail contains no `token_count` events
- **THEN** the session's existing usage row is left untouched

#### Scenario: Full rebuild without usage deletes stale row
- **WHEN** a full rebuild of a session file finds no usage events but a stale usage row exists
- **THEN** the stale row is deleted

#### Scenario: Cross-source conflict leaves usage untouched
- **WHEN** a file from a different source carrying usage is rejected as a session-UUID
  conflict (the early-exit commit path)
- **THEN** the existing session's `session_usage` rows are completely unchanged

#### Scenario: Uncommitted tail line not counted
- **WHEN** a Claude session file ends in an incomplete line beyond the committed watermark
- **THEN** the usage scan does not count it; it is picked up once text ingest commits it

#### Scenario: Failed scan is an atomic no-op flagged stale
- **WHEN** the usage pass encounters a hard mid-scan read error during a full rebuild
- **THEN** the session's previous usage rows are retained — neither partially replaced nor
  deleted — and the file's `usage_stale` flag is set until a successful rescan

#### Scenario: Oversized line skipped, scan continues
- **WHEN** a Claude session file contains a historical line exceeding the line cap
- **THEN** the usage scan skips it, counts it in `usage_skipped`, and later appends to the
  same file still update the usage aggregate

#### Scenario: Antigravity steps are summed per model
- **WHEN** an Antigravity transcript has `PLANNER_RESPONSE` steps from two models
- **THEN** one usage row per model exists, each the sum of that model's steps

#### Scenario: Antigravity continuation yields full-session totals
- **WHEN** an indexed Antigravity conversation is continued and re-ingested
- **THEN** its usage rows cover every step of the file, each counted once

### Requirement: Usage diagnostics persist per file
`ingest_state` SHALL gain `usage_skipped` and `usage_unmapped` counters whose update semantics
follow the scope of the extraction pass: whole-file passes (Claude usage scan,
Antigravity replay, any full ingest) SHALL replace the counters with that pass's result; only tail-scoped
extraction (Codex incremental) accumulates. Surfaced by `clio doctor` alongside
`unparsed_lines`.

#### Scenario: Whole-file pass replaces counters
- **WHEN** a Claude file containing one malformed usage line receives three successive
  incremental appends (each triggering a whole-file usage scan)
- **THEN** `usage_skipped` remains 1, not 3

#### Scenario: Full re-ingest replaces counters
- **WHEN** a file with malformed usage events is fully re-ingested
- **THEN** its `usage_skipped` value reflects that run alone (replace, not accumulate)

### Requirement: User-marked private content is not indexed

The ingester SHALL remove every `<private>…</private>` element, including its
content, from user and assistant text before persisting, so that the text appears in
neither the searchable `content`, the stored `raw_json`, nor the derived session
title. Matching SHALL be case-insensitive on the tag name, SHALL tolerate attributes
and surrounding whitespace, SHALL treat nested elements as one span (an inner `<private>` never ends the
outer element early; two sibling blocks in one message remove exactly two spans), and
SHALL leave an unterminated `<private>` opening tag's text in
place (no silent loss of the rest of the message), and SHALL NOT treat a self-closing
`<private/>` as an opener. Removal SHALL apply to the same
text fields the secret redaction already walks, SHALL happen before redaction and before
any JSON-aware splitting of the text (a private block whose content is a JSON object or
array is removed whole), SHALL be block-local (an element that opens in one top-level content
block and closes in another is not recognised; the joined text of a tool_result's nested
blocks counts as one block for `content`, while `raw_json` keeps the halves), SHALL apply
to every source clio ingests (Claude Code, Codex, Antigravity), and SHALL never modify the
source JSONL. Tool inputs and tool results SHALL be walked the
same way when they are strings or string leaves. Removal SHALL run in time linear in
the length of the text, however many `<private>` openers it contains (thousands of
nested or unclosed openers on one line included), with exactly the same output as a
quadratic or cubic search would give.

#### Scenario: Private block in a user prompt

- **WHEN** a user message contains `plan the migration <private>the customer is
  Acme, contract value 2M</private> by Friday`
- **THEN** the stored `content` and `raw_json` SHALL read `plan the migration  by
  Friday` (the element and its content gone) and a search for `Acme` SHALL not find
  the message

#### Scenario: Private block containing JSON

- **WHEN** a message contains `<private>{"customer":"Acme"}</private>`
- **THEN** the whole element SHALL be removed from `content` and `raw_json`, and `Acme`
  SHALL not be searchable

#### Scenario: Block spanning two content blocks

- **WHEN** `<private>` opens in one text block of an event and `</private>` sits in the
  next block
- **THEN** both blocks SHALL be stored unchanged apart from normal redaction (documented
  non-support)

#### Scenario: Block spanning a tool_result's nested blocks

- **WHEN** a tool_result's `content` array holds `head <private>alpha` and
  `beta</private> tail` as two text blocks
- **THEN** the stored `content` (the joined text) SHALL have the element removed and
  keep `head`/`tail`, and `raw_json` SHALL keep both halves (documented asymmetry of
  the unsupported form)

#### Scenario: Message that is only a private block

- **WHEN** a user message, or a tool input value, is nothing but
  `<private>secret</private>`
- **THEN** no message row (and no activity fact) SHALL be stored for it, so it never
  counts as a turn

#### Scenario: Applies to other sources

- **WHEN** a Codex transcript message contains `<private>sample</private>`
- **THEN** the stored `content` SHALL not contain `sample`

#### Scenario: Nested private blocks

- **WHEN** a message contains `<private>alpha <private>beta</private> gamma</private>`
- **THEN** the whole outer element SHALL be removed and neither `alpha`, `beta` nor
  `gamma` SHALL be stored

#### Scenario: Two blocks in one message

- **WHEN** a message contains two separate `<private>` elements
- **THEN** exactly those two spans SHALL be removed and the text between them kept

#### Scenario: Unterminated tag

- **WHEN** a message contains `<private>` with no closing tag
- **THEN** the message SHALL be stored unchanged apart from normal redaction

#### Scenario: Stray opener before a complete element

- **WHEN** a message contains a lone `<private>` (no closer) and, later in the same
  message, a complete `<private>secret</private>`
- **THEN** the lone opener SHALL stay as literal text and the complete element SHALL
  still be removed, so `secret` is never stored

#### Scenario: Thousands of nested openers

- **WHEN** a single line holds 2000 `<private>` openers followed by one `</private>`
  (about 18 KB)
- **THEN** removal SHALL complete in well under a second (the earlier search took several
  seconds) and SHALL leave the same text as before: every opener but the last stays as
  literal text and the innermost complete element is removed

#### Scenario: Self-closing tag

- **WHEN** a message contains `x <private/> y <private>s</private> z`
- **THEN** only the second element SHALL be removed and `y` SHALL be kept

#### Scenario: Long private block in a tool input

- **WHEN** a tool call's `command` contains a `<private>` block longer than the
  200-byte summary cut
- **THEN** the stored tool summary SHALL contain none of the block's content

#### Scenario: Title never contains private content

- **WHEN** the first user message of a session opens with a `<private>` block
  followed by real text
- **THEN** the derived `sessions.title` SHALL come from the real text only

#### Scenario: Previously indexed sessions

- **WHEN** a session was indexed by a clio version without this rule
- **THEN** its stored text is unchanged until `clio index --full` re-ingests it; the
  README SHALL state this and that Claude Code's own transcript file is never edited

### Requirement: The set of source names comes from a source registry

The system SHALL maintain a source registry — a compile-time static-seeded list of the
registered sources' names, display labels, and root availability — that is the single
source of truth for the set of source names. Surfaces that enumerate or branch on sources —
CLI `--source` validation and help, the CLI bootstrap source-availability check, the MCP
read tools' `source` enum and defaults, the `doctor` per-source report, the TUI source
labels, and the database source-filter default — SHALL derive their values from this
registry rather than from hardcoded literals or per-source-name branches. With only
`claude-code` and `codex` seeded, every derived value SHALL be identical to the previously
hardcoded `{claude-code, codex, all}` values and the `[codex]` label, so behavior is
unchanged. The seed SHALL contain `claude-code`, `codex` and `antigravity`, in that order; a
registry entry MAY also declare which files below its root are transcripts, and the ingest
adapter and `doctor` SHALL both use that declaration. Ingest semantics, incremental behavior, the `Source` interface, and the schema
SHALL be unchanged by this requirement.

#### Scenario: A source added to the seed appears without editing each surface

- **WHEN** a new source entry is added to the registry seed
- **THEN** its name SHALL become a valid `--source` and MCP `source` value and SHALL be
  labeled in the TUI and reported by `doctor`, without editing the CLI, MCP, TUI, or
  doctor source lists individually

#### Scenario: The default and enum are unchanged for the current two sources

- **WHEN** only `claude-code` and `codex` are seeded
- **THEN** the derived `--source`/MCP enum SHALL be exactly `claude-code`, `codex`, `all`
  with default `claude-code`, and the TUI SHALL label codex rows `[codex]` as before

#### Scenario: The registry is static within a process

- **WHEN** the MCP server has advertised its tools' `source` enum
- **THEN** the set of accepted source names SHALL NOT change for the life of the process,
  because the registry is seeded at compile time rather than registered at runtime

#### Scenario: Antigravity is seeded

- **WHEN** the shipped registry is used
- **THEN** the `--source`/MCP enum SHALL be exactly `claude-code`, `codex`, `antigravity`,
  `all` with default `claude-code`, and the TUI SHALL label Antigravity rows `[antigravity]`

### Requirement: Every ingest path applies the raw retention window
The write-time raw_json drop of the raw-json-retention capability SHALL apply to every
ingest path — `clio index`, `clio index --full`, the CLI read catch-up, the MCP
leader's startup catch-up and read catch-up, the watcher, and `install-mcp` — and to
every source (Claude Code, Codex, Antigravity). The setting SHALL be read once per `IngestAll` or
`IngestFile` call. The retention sweep SHALL run only in the `clio index` command and
once at the end of the MCP leader's startup catch-up; the catch-ups that run before
reads (MCP per call, CLI commands), the watcher, and `install-mcp` SHALL NOT sweep. Activity facts (`tool_calls`,
`tool_targets`) SHALL come from the parsed events, so a row stored without raw_json
loses none, and the activity repair pass SHALL tolerate such rows.

#### Scenario: Read catch-ups do not sweep
- **WHEN** retention is set and an aged session written with raw_json is unchanged on
  disk, and the MCP per-call catch-up and the CLI read catch-up run
- **THEN** its raw_json is kept, and a later `clio index` blanks it

#### Scenario: Codex rollouts follow the window
- **WHEN** retention is `14d` and a Codex rollout older than 14 days is ingested
- **THEN** its rows store `raw_json = ''`

#### Scenario: Repair pass over blanked rows
- **WHEN** a session was ingested with its raw_json dropped and `RepairActivity` runs
- **THEN** it succeeds and the session's tool targets are unchanged
