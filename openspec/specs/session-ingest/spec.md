# session-ingest Specification

## Purpose
TBD - created by archiving change add-cli-and-mcp-foundation. Update Purpose after archive.
## Requirements
### Requirement: Scan and ingest Claude Code session files

The system SHALL scan `~/.claude/projects/**/*.jsonl` and ingest each session's events into SQLite.

#### Scenario: Full ingest of a project directory

- **WHEN** `clio index` runs against `~/.claude/projects/`
- **THEN** the system SHALL walk every `.jsonl` file, parse each line as an event, and UPSERT one row per session into `sessions` and one row per message into `messages`, populating the FTS index for searchable content

### Requirement: Project path derived from event cwd

The system SHALL determine a session's project path from the first event containing a `cwd` field, NOT by decoding the encoded directory name.

#### Scenario: Path with underscores and hyphens

- **WHEN** a session file lives under `-Users-lin-Herd-cli-project-COMPLETE` and its events contain `"cwd":"/Users/lin/Herd/cli_project_COMPLETE"`
- **THEN** the system SHALL store `project_path` as `/Users/lin/Herd/cli_project_COMPLETE`, using the directory name only as a fallback when no event carries `cwd`

### Requirement: Incremental append-aware ingest

The system SHALL re-ingest only newly appended content using a last-complete-newline
offset plus head and tail fingerprint checks, SHALL stream the unread tail with bounded
memory, and SHALL never silently drop a complete line it cannot parse.

#### Scenario: File grew by a partial line

- **WHEN** a `.jsonl` file has grown since last ingest and its tail ends mid-line
- **THEN** the system SHALL parse only up to the last complete newline, persist that
  offset as `last_byte_offset`, and leave the partial trailing bytes for the next run

#### Scenario: Same-size rewrite detected

- **WHEN** a file's size and mtime suggest no change but its tail fingerprint differs
  from the stored fingerprint
- **THEN** the system SHALL treat the file as changed and re-ingest

#### Scenario: Pre-watermark rewrite detected by head fingerprint

- **WHEN** a file is rewritten so that its leading bytes differ from the stored head
  fingerprint, even if the tail bytes at the stored offset are unchanged
- **THEN** the system SHALL fall back to a full reingest rather than resuming an append

#### Scenario: Large unread tail is read with bounded memory

- **WHEN** the unread tail between the watermark and EOF is large
- **THEN** the system SHALL stream complete lines without loading the entire tail into
  memory at once, while preserving single-transaction-per-file commit

#### Scenario: Complete line that cannot be parsed

- **WHEN** ingest reads a complete (newline-terminated) line that fails to parse
- **THEN** the system SHALL skip that line, increment a persistent per-source
  `unparsed_lines` counter, and still advance the watermark so the failure does not
  block later lines in the same file

### Requirement: Secret redaction during ingest

The system SHALL redact secret patterns before persisting content, covering both
free-text values (via shape patterns, including `Authorization: Basic`,
`Authorization: token` and `Cookie`/`Set-Cookie` headers) and structured JSON (via
key-name matching, including the `authorization` and `cookie` keys), and SHALL ensure
no secret reaches the session title. Each redaction rule MAY be gated by a cheap
necessary-condition check, but the stored output SHALL be exactly what running every
rule would produce.

The shape patterns SHALL include, besides the long-standing set (PEM private keys,
AWS/Google/GitHub/Slack/OpenAI-style/Stripe keys, JWTs, `Bearer` tokens, `KEY=value`
lines, credentialed connection strings): GitLab `glpat-` tokens, npm `npm_` tokens,
Hugging Face `hf_` tokens, Stripe webhook `whsec_` secrets, Slack incoming-webhook URLs,
PGP private key blocks, and `Authorization: token <x>` headers. A connection string
MAY have an empty user (`redis://:pass@host`) and passwords containing `/`, `:` or
`@`, ending at the last `@` before the host. Connection strings SHALL run after
existing token/header/key rules and consume any prior redaction markers whole,
so query tails and adjacent Authorization headers cannot expose secrets.
A `KEY=value` line SHALL redact PASSPHRASE, `_PWD`, and `_PASS` with a
credential-context prefix: DB, MYSQL, SMTP, REDIS, ADMIN, ROOT, USER, MAIL, FTP,
SSH, LDAP, PG or POSTGRES, optionally preceded by another underscore-separated
prefix (MY_DB_PASS, APP_ROOT_PWD). The same restrictions SHALL apply to structured
keys. OLD_PWD and PROJECT_PWD SHALL remain unchanged. Bare PWD and computation-stage names such as first_pass,
FIRST_PASS, RENDER_PASS, SECOND_PASS, TEST_PASS, NUM_PASS and PASS_THROUGH SHALL
remain unchanged. BYPASS, COMPASS and ENCOMPASS SHALL remain unchanged.

Four shapes are intentionally out of scope: a quoted password containing spaces (only its
first word is redacted), `curl -u user:pass`, `.netrc` `password` lines and Docker
`auths` blocks. They are recorded as a `debt:` in the rule table. Truncated PEM/PGP blocks without
an END fence remain debt, to address if a truncated private key is ever found in
the index.

#### Scenario: Shape-pattern secret in free text

- **WHEN** a message body contains a recognizable secret (e.g. `sk-…`, a JWT, an AWS
  access key id, a `Bearer <token>`, or a `KEY=value` env line)
- **THEN** the system SHALL replace it with a `[REDACTED:<type>]` marker in both the
  searchable `content` and the stored `raw_json`

#### Scenario: Basic auth header in free text

- **WHEN** content contains an `Authorization: Basic <base64>` header (or a bare
  `Basic <base64>` credential)
- **THEN** the system SHALL replace the credential with `Basic [REDACTED:token]`,
  leaving the prose word "basic" untouched

#### Scenario: Cookie header value

- **WHEN** content contains a `Cookie:` or `Set-Cookie:` header line
- **THEN** the system SHALL replace its value with `[REDACTED:cookie]`, leaving a
  sentence that merely mentions the word "cookie" untouched

#### Scenario: Connection string with embedded credentials

- **WHEN** content contains a credentialed connection string such as
  `postgres://user:pass@host/db`
- **THEN** the system SHALL replace it with `[REDACTED:connstring]`, while leaving
  credential-less URLs (e.g. `https://example.com`) untouched

#### Scenario: Newly covered token and key shapes

- **WHEN** content contains `glpat-…` (20+ characters), `npm_` plus 36+ alphanumerics,
  `hf_` plus 34+ alphanumerics, `whsec_…`, a `https://hooks.slack.com/services/T…/B…/…`
  URL, a `-----BEGIN PGP PRIVATE KEY BLOCK-----` block, `Authorization: token <20+ chars>`,
  `redis://:pass@host`, `MYSQL_PWD=…` or `DB_PASS=…`
- **THEN** the system SHALL replace each with its `[REDACTED:<type>]` marker (the header
  name or key name kept where the rule keeps it)

#### Scenario: Ordinary text resembling the new shapes is untouched

- **WHEN** content contains prose such as `Authorization: token required for this endpoint`,
  identifiers such as `npm_config_registry` or `hf_hub_download`, a placeholder like
  `https://hooks.slack.com/services/TXXX/BXXX/xxxx`, a PGP public key block, `PWD=/home/u/p`,
  or `BYPASS_CACHE=enabled-for-all`
- **THEN** the system SHALL leave it unchanged

#### Scenario: Token used as a connection-string password

- **WHEN** content contains `a://u:p@sk-…` (or the same with a GitHub or AWS token)
- **THEN** the system SHALL produce exactly one `[REDACTED:connstring]` marker and no stray
  characters

#### Scenario: Key prefixed with an underscore

- **WHEN** content contains `x_sk-…` (an `sk-` key directly after an underscore)
- **THEN** the system SHALL redact the key and keep the `x_`; while `risk-assessment-…`,
  `disk-usage-…` and `sk-` after any letter or digit SHALL be left unchanged

#### Scenario: Secret key whose first letter is a non-ASCII fold of s

- **WHEN** content has `ſecret=xxxxxx` (U+017F LONG S) at the start of the text or after a
  space
- **THEN** the system SHALL redact the value as it does for `secret=`

#### Scenario: Secret under a structured JSON key

- **WHEN** a session event's JSON contains a string value under a secret-bearing key
  (e.g. `{"apiKey":"…"}`, `{"token":"…"}`, `{"db_password":"…"}`, `{"authorization":"…"}`,
  `{"cookie":"…"}`)
- **THEN** the system SHALL replace that value with `[REDACTED:key]` in the stored
  `raw_json`, regardless of whether the value matches a shape pattern

#### Scenario: Secret embedded as JSON inside a text field

- **WHEN** a message body is (or contains) JSON text such as `{"apiKey":"…"}`
- **THEN** the system SHALL parse that JSON, replace the secret-keyed value with
  `[REDACTED:key]`, and store the redacted form in `content` and `raw_json`

#### Scenario: Embedded-JSON detection does time-bounded work

- **WHEN** a text field is a flood of brackets (for example 18 KB of `[`, or of `{"a":`)
- **THEN** the system SHALL use a linear string/escape-aware pass to record balanced
  bracket spans; mismatched closers terminate candidates. Balanced syntax SHALL
  be checked once bottom-up, without repeated decoding of invalid nested spans.
  Decoder probes SHALL be restricted to balanced, syntactically valid candidates,
  with outermost candidates first and successfully decoded spans skipped.
  There SHALL be no prefix-boundary restriction or failed-probe cap. Span storage SHALL be sparse
  in opener offsets; non-bracket text SHALL NOT require a per-byte span table. Redacted
  positions SHALL cover main commit 165f184, verified by an independent test-only
  oracle over at least 10,000 generated inputs, including every ASCII punctuation
  prefix, random bracket noise, nested secrets, rule-order regressions and every
  token rule crossed with key/header rules, glued and separated.

#### Scenario: Embedded JSON at arbitrary positions

- **WHEN** JSON follows `->`, `<pre>`, `|`, `;`, `**`, `-d`, a word, CJK, accented
  text, 128 stray openers or 130 bracketed log lines
- **THEN** its secret-keyed values SHALL be redacted whole as on main, including
  a token value containing a space and a nested `secret=…` assignment

#### Scenario: Token alphabets and documentation guards

- **WHEN** Stripe webhook secrets contain base64 `+`, `/`, `=`, GitLab tokens end
  in `-`, or Slack webhook hosts have uppercase letters
- **THEN** the complete credential SHALL be redacted up to the token alphabet's
  terminator, with prefilters remaining necessary conditions
- **AND** obvious GitLab placeholders, Slack's official all-X webhook example,
  `Authorization: token YOUR_PERSONAL_ACCESS_TOKEN_HERE`, dotted Hugging Face
  identifiers and ordinary `task_sk-learn-…` words SHALL remain intact, provided
  a guarded word does not contain a later standalone credential that main removed

#### Scenario: AWS key adjacent to a key name

- **WHEN** an AWS access key id immediately precedes `secret=abcdefgh`
- **THEN** both the id and the assigned value SHALL be redacted

#### Scenario: Glued token and following credential

- **WHEN** a token or widened KEY=value match absorbs a following credential key
  or Authorization, Proxy-Authorization, Cookie or Set-Cookie header name
- **THEN** the original key/header removal SHALL still be evaluated and its value
  SHALL remain removed, including when the overlapping removals are coalesced
- **AND** original connection spans SHALL participate in that coverage merge so
  a consumed scheme cannot expose credentials; preserved key-name captures SHALL
  be suppressed where they overlap a connection removal

#### Scenario: Original match context and whole placeholders

- **WHEN** a guarded match depends on a Unicode-adjacent word boundary
- **THEN** the guard and replacement SHALL use original-string submatch indices
  without re-matching a slice
- **AND** a documentation placeholder SHALL be recognized only when its whole
  body after the fixed prefix consists of x/X, underscores and dashes, or an
  uppercase YOUR_..._HERE word sequence; a real body ending in -x SHALL be redacted

#### Scenario: AWS termination and connection port paths

- **WHEN** an AWS-shaped string has more than sixteen body characters without a
  word boundary or a following lowercase key start
- **THEN** it SHALL remain unchanged, including extended all-X and EXAMPLE values
- **AND** connection URLs with numeric ports and paths containing at-signs SHALL
  remain unchanged, including single-label hosts and IPv6; empty-user passwords
  and slash/colon passwords SHALL still be redacted when followed by a host
- **AND** localhost:3000 followed immediately by an at-sign and host SHALL retain
  main's redaction coverage

#### Scenario: Whole value redacted regardless of type under a secret key

- **WHEN** a secret-bearing key holds a non-string value (number, array, or object)
  such as `{"auth_token":{"u":"a"}}` or `{"set-cookie":["a","b"]}`
- **THEN** the system SHALL redact the entire value, not only string leaves

#### Scenario: Session title never contains a raw secret

- **WHEN** the first user message used to derive a session's title contains a secret
- **THEN** the stored `sessions.title` SHALL contain only the redacted form, never the
  raw secret

#### Scenario: raw_json fidelity is display-grade, not byte-exact

- **WHEN** redaction re-serializes an event's JSON for `raw_json`
- **THEN** the system SHALL preserve values including `<`, `>`, `&` and large
  integers, while object key order and insignificant whitespace MAY be normalized
  (raw_json is for display via `clio show --format raw`, not byte-exact replay)

#### Scenario: Prefiltering never changes the output

- **WHEN** a string is redacted with the per-rule necessary-condition prefilter
- **THEN** the result SHALL be byte-for-byte identical to running every redaction rule on it,
  for every input including text with markers from an earlier redaction, word-boundary edges,
  and rules that have no literal feature (which always run)

#### Scenario: Case folding keeps case-insensitive rules exact

- **WHEN** text spells a secret keyword with a rune Go's `(?i)` folds onto an ASCII letter
  (U+212A for `k`, U+017F for `s`, e.g. `API_\u212aEY=supersecretvalue123`), or contains other
  non-ASCII text such as Chinese
- **THEN** the secret SHALL be redacted exactly as without a prefilter, and text with no secret
  feature SHALL still skip the rules that cannot match

#### Scenario: A tool call's input is redacted once for its summary and target

- **WHEN** one tool call's input string feeds both its parameter summary and its activity target
- **THEN** the system SHALL redact that string once and use the same result for both, with
  output identical to redacting twice; passes that would otherwise change output (redaction is
  not idempotent on every input) SHALL NOT be dropped

### Requirement: Exclude clio's own MCP traffic

The system SHALL skip events that are clio's own MCP tool calls to prevent self-pollution.
In Claude Code these are named `mcp__clio__*`, or `mcp__plugin_clio_clio__*` when clio is
installed as a plugin.

#### Scenario: Indexing a session that queried clio

- **WHEN** ingest encounters a `tool_use` or `tool_result` whose server/tool name belongs to clio
- **THEN** the system SHALL NOT write that message into `messages` or the FTS index

### Requirement: Per-message size cap and atomic per-file ingest

The system SHALL cap FTS content per message and commit each file in a single
transaction, and SHALL abort a commit whose source snapshot can no longer be validated.

#### Scenario: Oversized tool output

- **WHEN** a single message's content exceeds 64KB
- **THEN** the system SHALL truncate the FTS-indexed content while preserving the full
  `raw_json`

#### Scenario: Crash mid-file

- **WHEN** ingest of a file is interrupted before commit
- **THEN** the system SHALL leave `ingest_state` unchanged so the next run re-ingests
  that file from its prior offset

#### Scenario: Source changed or unreadable during commit re-validation

- **WHEN** the source file's size or mtime changed since it was read, OR the file can no
  longer be stat'd (removed or replaced) at commit time
- **THEN** the system SHALL abort the commit without writing, leave `ingest_state`
  unchanged, and let a later pass re-ingest the fresh bytes

### Requirement: Structured activity index from tool calls

At ingest the system SHALL extract structured activity facts from each non-clio
tool_use and store them in a `tool_targets` table keyed by message and session.
It SHALL record a `tool` fact (the tool name, including MCP `mcp__server__tool`)
for every tool_use, plus a domain fact where applicable: `file`
(Edit/Write/Read/NotebookEdit/MultiEdit file path), `command` (Bash), `pattern`
(Grep/Glob), or `url` (WebFetch). Stored values SHALL be redacted, and clio's own
MCP tools (`mcp__clio__*`, or `mcp__plugin_clio_clio__*` when installed as a Claude Code
plugin) SHALL be excluded.

#### Scenario: Edit records a tool fact and a file fact

- **WHEN** a session contains an `Edit` tool_use on `/x/auth.ts`
- **THEN** `tool_targets` SHALL contain a `tool` fact (`Edit`) and a `file` fact
  (`/x/auth.ts`) for that message

#### Scenario: Bash records a command fact

- **WHEN** a session contains a `Bash` tool_use running `go test ./...`
- **THEN** `tool_targets` SHALL contain a `command` fact whose value is the
  redacted command

#### Scenario: clio's own tools are excluded

- **WHEN** a tool_use is `mcp__clio__search`
- **THEN** no `tool_targets` row SHALL be created for it

### Requirement: One-time activity backfill

The system SHALL populate missing `tool_targets` for already-indexed Claude Code
messages (including NULL-source sessions) from stored redacted `raw_json` without
re-reading source files. Every read-style CLI catch-up and every `clio index`
invocation SHALL call the idempotent backfill regardless of files ingested.
An unseeded singleton state table SHALL persist the highest message ID examined;
an absent row SHALL mean zero. The read-path pending check SHALL use a messages primary-key
range above that watermark. Both incremental `clio index` and `clio index --full`
SHALL ignore the watermark and run a full-history missing-target pre-check and
repair pass. Backfill SHALL preserve per-event block alignment even
when the watermark splits an event. Targets and progress SHALL commit together;
transaction errors SHALL leave progress unchanged. Examined unfillable rows SHALL advance
progress. With no pending targets, progress SHOULD advance to the snapshot maximum
message ID if larger, using a monotonic best-effort write safe under concurrent
processes. On the read path this attempt SHALL NOT wait for a busy writer or
produce a warning; correctness SHALL NOT depend on its success.
When the maximum ID equals the watermark, backfill SHALL perform no write.

#### Scenario: Existing history is backfilled

- **WHEN** the activity index is added to a database that already contains
  tool_use messages
- **THEN** activity queries SHALL return facts for those historical messages
  without requiring a full re-ingest

#### Scenario: Upgrade with unchanged files

- **WHEN** an upgraded database has historical tool_use messages without targets and no new files
- **THEN** the first read-path catch-up SHALL backfill those messages and persist progress

#### Scenario: Unfillable message is examined once

- **WHEN** a message produces no targets
- **THEN** its ID SHALL still be covered by the committed watermark and subsequent read-path calls SHALL skip it

#### Scenario: Failure retries

- **WHEN** backfill fails after inserting some targets
- **THEN** targets and progress SHALL roll back and the next invocation SHALL retry

#### Scenario: New messages after progress

- **WHEN** messages are added after a successful backfill
- **THEN** read-path backfill SHALL examine only IDs above the watermark for missing targets
- **AND** preceding blocks needed for event alignment SHALL not receive duplicate targets

#### Scenario: Caught-up read

- **WHEN** the highest message ID equals the watermark
- **THEN** backfill SHALL use a primary-key range check and SHALL perform no write

#### Scenario: Index command always backfills

- **WHEN** the user runs `clio index` or `clio index --full` and nothing new is ingested
- **THEN** a full-history repair SHALL still run once regardless of the watermark
- **AND** fillable messages at or below the watermark missing targets SHALL be repaired

#### Scenario: Busy writer during no-pending advancement

- **WHEN** new IDs need no target extraction and another connection holds a write transaction
- **THEN** read-path backfill SHALL return promptly without a warning
- **AND** leaving the watermark unchanged SHALL be safe for a later retry

### Requirement: Subagent transcripts are linked to their parent session

At ingest the system SHALL recognize a Claude Code subagent transcript — a source
file with an ancestor directory named `subagents/` (i.e.
`<project>/<parent-session-uuid>/subagents/agent-<agentId>.jsonl`) — and link it to
its parent conversation instead of indexing it as a standalone top-level session.
The parent session uuid SHALL be taken from the transcript's per-line `sessionId`
field, falling back to the parent directory name when that field is absent, and
stored in `sessions.parent_session`. The subagent's own session uuid SHALL remain
the file's `agent-<agentId>` identifier, and its messages SHALL stay attributed to
it.

#### Scenario: A subagent transcript records its parent link

- **WHEN** a file `<proj>/7ad4.../subagents/agent-a134.jsonl` is ingested and its
  lines carry `sessionId` `7ad4...`
- **THEN** the `agent-a134` session's `parent_session` SHALL be `7ad4...`

#### Scenario: A normal session has no parent link

- **WHEN** an ordinary `<uuid>.jsonl` session file (not under `subagents/`) is
  ingested
- **THEN** its `parent_session` SHALL remain empty

#### Scenario: Parent uuid falls back to the directory name

- **WHEN** a subagent transcript under `.../<parent-uuid>/subagents/` has lines with
  no `sessionId` field
- **THEN** its `parent_session` SHALL be the parent directory name `<parent-uuid>`

### Requirement: Subagent type is recorded

At ingest the system SHALL record the subagent's type in `sessions.agent_type`,
taken from the first non-empty `attributionAgent` value in the transcript (for
example `general-purpose`). When no `attributionAgent` value is present the type
SHALL be empty.

#### Scenario: Type captured from attributionAgent

- **WHEN** a subagent transcript contains an `attributionAgent` value
  `general-purpose`
- **THEN** the session's `agent_type` SHALL be `general-purpose`

#### Scenario: Missing type is empty

- **WHEN** a subagent transcript has no `attributionAgent` value
- **THEN** the session's `agent_type` SHALL be empty (a generic subagent)

### Requirement: Existing subagent sessions are backfilled

The system SHALL reconcile subagent transcripts that were already indexed as orphan
top-level sessions, without requiring a full re-index: the migration SHALL clear the
ingest watermark for files under `subagents/` so the next index pass re-ingests them
in place, populating `parent_session` and `agent_type` on the same session rows
without duplicating rows or changing their uuid.

#### Scenario: Orphans become children after upgrade

- **WHEN** the migration is applied to a database containing orphan `agent-<id>`
  sessions and `clio index` is then run
- **THEN** those sessions SHALL gain their `parent_session` and `agent_type` with no
  change to their uuid and no duplicate rows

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

### Requirement: Codex CLI transcripts are ingested

The system SHALL ingest OpenAI Codex CLI transcripts found under `~/.codex/sessions`
(`rollout-<timestamp>-<uuid>.jsonl`, append-only JSONL). The canonical session id SHALL
be the uuid in the filename and SHALL be verified to equal the `session_meta.payload.id`;
on mismatch the file SHALL be skipped with an error. The project path SHALL be taken
from the transcript's real `cwd`. The conversation SHALL be normalized from the
`response_item` stream: a `message` with role `user` (with `<environment_context>` and
`<*_instructions>` wrapper blocks stripped, dropped when empty) becomes a user message;
`message` role `assistant` becomes an assistant message; `reasoning` with a non-empty
summary becomes a thinking message; `function_call` becomes a tool-use with extracted
activity targets; and `function_call_output` becomes a tool-result. The duplicate
`event_msg` stream, `developer` messages, and non-conversational records SHALL be skipped.

#### Scenario: A Codex session is indexed from its rollout file

- **WHEN** a `~/.codex/sessions/2026/06/19/rollout-2026-06-19T14-19-57-019ede89-...jsonl` file is ingested
- **THEN** a session with `source` `codex`, the filename uuid, and the project path from its `cwd` SHALL be indexed

#### Scenario: The event_msg stream is not double-counted

- **WHEN** a user turn appears in both `response_item/message(role=user)` and `event_msg/user_message`
- **THEN** exactly one user message SHALL be indexed for that turn

#### Scenario: A wrapper-only user record is not a turn

- **WHEN** a `response_item/message(role=user)` contains only an `<environment_context>` wrapper block
- **THEN** it SHALL NOT produce a user message and SHALL NOT count toward `turn_count`

#### Scenario: A filename/metadata id mismatch is rejected

- **WHEN** a Codex rollout file's filename uuid differs from its `session_meta.payload.id`
- **THEN** the file SHALL be skipped with an error and SHALL NOT be indexed

### Requirement: Each session records its source tool

The system SHALL record the originating tool of every session in a `sessions.source`
column. Sessions ingested before this change SHALL be treated as `claude-code`, and a
row SHALL default to `claude-code` when the column is null or empty.

#### Scenario: Existing sessions default to claude-code

- **WHEN** the migration is applied to a database of existing sessions
- **THEN** those sessions SHALL have `source` `claude-code`

#### Scenario: Codex sessions record their source

- **WHEN** a Codex transcript is ingested
- **THEN** its session `source` SHALL be `codex`

### Requirement: Cross-source uuid collisions fail closed

When a session uuid is already owned by a different source, the system SHALL detect the
conflict before writing any message or tool-target rows, SHALL refuse to ingest the
conflicting file with no rows written, and SHALL record the conflict durably in a
`source_conflicts` table that diagnostics reports. The conflict record SHALL be cleared
when that file is later ingested without conflict. A conflict SHALL never silently
overwrite or drop data without a durable record.

#### Scenario: A conflicting file is refused and recorded

- **WHEN** a file's session uuid already belongs to another source
- **THEN** no rows SHALL be written for it and a `source_conflicts` row SHALL record the file, uuid, and the two sources

#### Scenario: A resolved conflict is cleared

- **WHEN** a previously conflicting file is later ingested without a uuid conflict
- **THEN** its `source_conflicts` row SHALL be removed

### Requirement: Activity backfill is source-scoped

The one-time activity backfill SHALL apply only to `claude-code` rows and SHALL skip
rows from other sources. It reparses stored Claude Code raw events to extract tool
activity, which is meaningful only for Claude Code rows; other sources extract their
activity targets at ingest time.

#### Scenario: Backfill skips Codex rows

- **WHEN** the activity backfill runs over a database containing Codex sessions
- **THEN** it SHALL NOT attempt to reparse Codex rows as Claude Code events

### Requirement: Codex tool calls produce activity targets

The system SHALL extract structured activity targets from Codex `function_call` records at
ingest. `exec_command` SHALL produce a `command` target from its `cmd`; `shell` SHALL
produce a `command` target from the script in its `command` argv — the element following
the shell `-c`/`-lc` flag, falling back to the joined argv when no such flag is present;
`view_image` SHALL produce a `file` target from its `path`; and every non-clio Codex tool
call SHALL produce a `tool` target naming the tool. Codex calls to clio's own MCP tools
SHALL produce no targets. Extracted values SHALL be secret-redacted before being
length-capped. Claude Code target extraction SHALL be unchanged.

#### Scenario: exec_command becomes a command target

- **WHEN** a Codex `exec_command` call with `cmd` `"git status --short"` is ingested
- **THEN** a `command` activity target `"git status --short"` SHALL be recorded for that tool-use

#### Scenario: shell command is extracted from the bash -lc argv

- **WHEN** a Codex `shell` call with `command` `["bash","-lc","go test ./..."]` is ingested
- **THEN** a `command` activity target `"go test ./..."` SHALL be recorded, not the wrapper argv

#### Scenario: view_image becomes a file target

- **WHEN** a Codex `view_image` call with `path` `"/repo/diagram.png"` is ingested
- **THEN** a `file` activity target `"/repo/diagram.png"` SHALL be recorded

#### Scenario: clio's own MCP calls produce no Codex targets

- **WHEN** a Codex `function_call` names one of clio's own MCP tools (`mcp__clio__*`)
- **THEN** no activity targets SHALL be recorded for it

#### Scenario: Codex command targets surface in activity queries

- **WHEN** `clio activity --by command --source codex` runs over indexed Codex sessions
- **THEN** the extracted Codex commands SHALL be listed, and SHALL NOT appear under the default `claude-code` source

#### Scenario: A secret in a Codex command is redacted

- **WHEN** a Codex command containing a secret pattern is ingested
- **THEN** the stored `command` target SHALL have the secret redacted

### Requirement: Codex tool-use messages summarize their command

The system SHALL include the executed command or file path in a Codex tool-use message's
summary, so the message content and full-text index show what the tool did rather than only
the tool name. The summarized value SHALL be secret-redacted before truncation. The shared
Claude Code tool-use summary SHALL be unchanged.

#### Scenario: A Codex command appears in the tool-use summary

- **WHEN** a Codex `exec_command` running `"git status --short"` is ingested
- **THEN** the tool-use message content SHALL include `"git status --short"`, not just `"exec_command"`

#### Scenario: The summary redacts secrets before truncation

- **WHEN** a Codex command begins with a secret-bearing prefix longer than the summary cap
- **THEN** the summary SHALL be redacted on the full command before truncation, leaking no partial secret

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

### Requirement: Full reindex backfills usage
`clio index --full` SHALL rebuild `session_usage` for all existing sessions. Incremental ingest
SHALL keep aggregates current for sessions it touches. When `--full` is requested while the MCP
server holds the index lock, the command SHALL exit non-zero with a message naming the lock
holder; it MUST NOT report success without doing the work.

#### Scenario: Backfill on full reindex
- **WHEN** a user upgrades and runs `clio index --full`
- **THEN** sessions indexed before the upgrade have usage aggregates

#### Scenario: Locked full reindex refuses loudly
- **WHEN** `clio index --full` runs while the MCP server holds the index lock
- **THEN** the command exits non-zero and instructs the user to stop the MCP server, and no
  "success/nothing to do" is reported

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

### Requirement: Bounded storage growth and ingest cost
The usage tables SHALL add O(session-model pairs) rows only (bounded by a small constant
factor over sessions in practice). All gates below are measured under the
protocol in design.md (versioned fixture set, fresh DB, `wal_checkpoint(TRUNCATE)` before size
reads, main-DB size as page_count × page_size; two timing layers per design.md — end-to-end
CLI metrics via interleaved fresh-sandbox CLI invocations n≥10, component metrics via
order-counterbalanced Go benchmarks — comparing medians; absolute bounds are defined for the reference hardware class recorded in
perf/measurements.md and MUST be recalibrated proportionally to the measured baseline
in-process tail time on materially different hardware). On the reference fixture set:
post-checkpoint DB growth MUST be < 2%; full-index
wall-clock regression MUST be < 5%; on the 5,000-message long-session Claude reference fixture
the usage pass MUST add < 20 ms absolute to a single in-process tail ingest (the CLI-level
tail delta is recorded as informational — it proved an unstable metric, ~11-15 ms of real cost
plus machine noise over a denominator of mostly fixed command overhead), with write-lock hold
time increase < 10% one-sided measured in alternated pairs (the ~2× fixture
is an informational slope point, not a gate — the scan is O(file) per touch by design, and the
documented escalation path for longer sessions is a per-file usage cursor as its own change;
an in-process RELATIVE bound is unmeetable by construction over a ~3 ms baseline, see design); and the
doctor DB/source ratio MUST stay below the existing 3× warning threshold.

#### Scenario: Growth and throughput measured against numeric gates
- **WHEN** the reference fixture set is indexed with and without usage extraction under the
  measurement protocol
- **THEN** the recorded deltas are documented in the change dir and each is within its numeric
  gate above

#### Scenario: Long-session tail ingest stays within its gate
- **WHEN** a single incremental tail is ingested into the long-session Claude fixture with the
  usage pass enabled
- **THEN** the in-process absolute overhead is < 20 ms and write-lock hold time increase is
  < 10% (one-sided, alternated pairs), with the CLI-level delta and scanned bytes/rows recorded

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

### Requirement: Indexed history outlives its source transcript

Claude Code deletes transcripts older than `cleanupPeriodDays` (default 30). The system SHALL
NOT delete indexed rows merely because a source file disappeared. Reconciliation (catch-up,
MCP startup, watcher backstop) SHALL instead set `ingest_state.source_missing_at` to the
current time for a tracked file confirmed gone (a `not-exist` stat result under an available
source root), leaving its `sessions`, `messages` (and FTS), `tool_calls`, `tool_targets`,
`session_usage` and `ingest_state` rows in place; an existing mark SHALL NOT be overwritten.
A marked file that exists again SHALL be unmarked by the next reconciliation pass, and any
successful ingest commit SHALL clear the mark. When the session row for a vanished file's
uuid now belongs to a different path (the file was moved and re-ingested there), the stale
`ingest_state` row SHALL be dropped instead of marked. Marking is reversible and SHALL NOT be
subject to the mass-disappearance cap that guards deletion. A full re-index
(`clio index --full`) SHALL leave retained sessions and all their rows intact.

#### Scenario: Deleted transcript is retained and marked

- **WHEN** a tracked transcript is deleted and reconciliation runs
- **THEN** its session and messages SHALL remain searchable and its `ingest_state` row SHALL
  carry a non-NULL `source_missing_at`

#### Scenario: Reappearing file is unmarked

- **WHEN** a marked file exists again (with unchanged bytes, so ingest skips it)
- **THEN** the next reconciliation pass SHALL set `source_missing_at` back to NULL

#### Scenario: Successful ingest clears the mark

- **WHEN** a marked file is ingested successfully
- **THEN** its `source_missing_at` SHALL be NULL

#### Scenario: Full re-index keeps retained sessions

- **WHEN** `clio index --full` runs while a session is retained
- **THEN** that session's `sessions`, `messages`, `tool_targets`, `session_usage` and
  `ingest_state` rows SHALL be unchanged and its mark SHALL remain

#### Scenario: Mass disappearance is marked, not deleted

- **WHEN** most tracked files of a large corpus vanish at once
- **THEN** every vanished file SHALL be marked and no rows SHALL be deleted

### Requirement: JSON object keys are redacted like string values

When redaction walks structured JSON, each object key SHALL pass through the same string
redaction as a string value (secret shape patterns and `<private>…</private>` removal), so
a token or a private element used as a key never reaches `content` or `raw_json`.
Whether a key names a secret (and so redacts its whole value) SHALL still be judged on the
original key. When two keys redact to the same name, the entry SHALL collapse to a single
key holding `[REDACTED:key]`, so neither value is kept under a name it never had.

#### Scenario: Token used as a key

- **WHEN** an event's JSON contains `{"ghp_…36 chars…":1}`
- **THEN** the stored form SHALL carry the redaction marker in place of the key and no
  part of the token

#### Scenario: Private element used as a key

- **WHEN** an event's JSON contains `{"<private>x</private>":"v"}`
- **THEN** the element SHALL be removed from the stored key and `x` SHALL not be searchable

#### Scenario: Ordinary keys are unchanged

- **WHEN** an event's JSON contains `{"name":"v"}`
- **THEN** the key SHALL be stored as `name`

#### Scenario: Keys that redact to the same name

- **WHEN** two different token keys in one object both redact to the same marker
- **THEN** the object SHALL hold one entry under that marker whose value is `[REDACTED:key]`

### Requirement: Shared pending activity definition for pruning

Automatic backfill and both prune-raw guards SHALL share the definition of pending:
Claude Code tool-use messages (including NULL-source sessions) above the examined
watermark without targets. Pending queries SHALL use the primary-key range rather
than scan historical messages. Preflight and in-transaction prune validation SHALL
protect raw_json still needed by future automatic backfill. Examined unfillable
messages SHALL NOT block pruning; explicit repair after pruning requires source
restoration with `clio index --full`.

#### Scenario: Examined unfillable history

- **WHEN** automatic backfill examines a message but cannot extract targets
- **THEN** neither prune guard SHALL consider it pending once its watermark commits

#### Scenario: Unexamined message needs raw_json

- **WHEN** a Claude Code tool message above the watermark has no targets
- **THEN** both prune guards SHALL exclude its session from pruning
- **AND** a later backfill SHALL still have its raw_json available

### Requirement: No redundant messages session index

The schema SHALL NOT keep a single-column index on `messages(session_uuid)` alongside the
unique `(session_uuid, seq)` index, whose prefix serves every lookup by session.

#### Scenario: Migration removes the redundant index

- **WHEN** migrations run on a database that still has `idx_messages_session`
- **THEN** that index SHALL be dropped and queries filtering `messages` by `session_uuid`
  SHALL plan onto `idx_messages_session_seq`

### Requirement: Claude Code harness elements are not indexed as user text

The ingester SHALL remove every complete `<system-reminder>`, `<task-notification>`,
`<agent-message …>` and `<local-command-caveat>` element, content included, from Claude
Code user-role text before
storing `content` and deriving the session title. A user message or text block that is
empty after removal SHALL NOT be stored. `raw_json` SHALL NOT change. Assistant text,
tool inputs, tool results and Codex transcripts SHALL NOT be affected.

#### Scenario: Reminder appended to a prompt

- **WHEN** a user message is `please fix the walrus bug` followed by a blank line and a
  `<system-reminder>` element
- **THEN** the stored `content` and the session title SHALL be `please fix the walrus bug`,
  and `raw_json` SHALL still contain the reminder

#### Scenario: Harness-only message

- **WHEN** a user message, or one text block of it, is nothing but a `<task-notification>`,
  `<system-reminder>` or relayed `<agent-message>`
- **THEN** no message row SHALL be stored for it, it SHALL NOT become the session title,
  and its text SHALL NOT be searchable

#### Scenario: Caveat before a local command

- **WHEN** a user message is the one-line `<local-command-caveat>…</local-command-caveat>`
  element, alone or followed by the user's text
- **THEN** no message row SHALL be stored for the caveat alone, the text after it SHALL be
  stored as the message, the caveat wording SHALL NOT be searchable, and `raw_json` SHALL
  still contain it

#### Scenario: Records of local commands are kept

- **WHEN** a user message is `<command-name>…</command-name>`, `<local-command-stdout>…`,
  `<bash-input>…` or `<bash-stdout>…`
- **THEN** the message SHALL be stored unchanged apart from redaction

#### Scenario: Previously indexed sessions

- **WHEN** a session was indexed by an older clio
- **THEN** its harness text SHALL stay in the index until `clio index --full`

### Requirement: Relayed agent messages lose their fixed frame lines

For an `<agent-message>` element, the ingester SHALL also remove the line
`Another Claude session sent a message:` directly before it and the paragraph beginning
`That "other Claude session" is an agent working inside this same session` after it
(blank lines between allowed on either side, trailing spaces, tabs or a CR ignored), each
only on an exact match of Claude Code's fixed text.

#### Scenario: Relayed subagent report

- **WHEN** a user message is the preamble line, an `<agent-message from="…">` element and
  the fixed trailer paragraph
- **THEN** nothing of it SHALL be stored

#### Scenario: CRLF frame with a blank line after the preamble

- **WHEN** the preamble line ends in `\r\n` and a blank line separates it from the element
- **THEN** the preamble SHALL still be removed with the element

#### Scenario: Frame line on its own

- **WHEN** a user message contains `Another Claude session sent a message:` with no
  element after it
- **THEN** the line SHALL be kept

### Requirement: Harness elements are matched exactly and never swallow user text

An element SHALL be recognised only when its opening tag starts a line, its closing tag
ends a line (trailing whitespace allowed), and the lower-case tag name matches exactly.
Elements SHALL nest strictly: a closer SHALL close only the innermost open element. An
unclosed opener SHALL stay as literal text, SHALL NOT remove text after it, and SHALL NOT
shield a later complete element. Removal SHALL run in linear time.

#### Scenario: Tag mentioned in prose

- **WHEN** a user message contains `` `<task-notification>…</task-notification>` `` inside
  a sentence, or a line starting with `<system-reminder>` that is never closed
- **THEN** the message SHALL be stored unchanged

#### Scenario: Unclosed opener before a complete element

- **WHEN** an unclosed `<system-reminder>` line and user text are followed by a complete
  `<system-reminder>` element
- **THEN** the complete element SHALL be removed and the unclosed opener and the user text
  SHALL be kept

#### Scenario: Element between two paragraphs

- **WHEN** a user message is `para one`, a blank line, an element, a blank line and
  `para two` (with `\n` or `\r\n` line ends)
- **THEN** the stored `content` and title SHALL keep exactly one blank line between the
  paragraphs; a removed span SHALL leave no more blank-line separation than either side
  had, and all other text, blank lines included, SHALL be kept byte for byte

#### Scenario: Thousands of unclosed openers

- **WHEN** a user message holds 20,000 unclosed opening tags, or 10,000 nested elements
- **THEN** removal SHALL finish in linear time (well under 500 ms)

### Requirement: Harness removal runs after redaction

Harness element removal SHALL run after secret redaction and `<private>` removal, on the
same block-local text, so it only deletes already-redacted text and cannot expose
anything redaction or a `<private>` element hid.

#### Scenario: Private element across a harness closer

- **WHEN** a `<private>` element opens inside a `<system-reminder>` and closes after its
  closing tag
- **THEN** the private content SHALL NOT be stored

#### Scenario: Secret after a harness element

- **WHEN** a user message is a `<system-reminder>` element followed by a line with a token
- **THEN** the stored `content` SHALL hold the redaction marker and not the reminder

### Requirement: A full re-ingest retries files that change while being read

The system SHALL retry a file during a forced (full) ingest when its commit is aborted
because the file changed on disk since it was read: it SHALL wait until the file has
stayed unchanged for one second and then re-ingest the file from scratch, up to three
retries. Every retry SHALL go through the same commit re-validation. A file that does not
stay unchanged for a second within ten seconds of waiting, or that is still changing
after the last retry, SHALL be counted as skipped and reported by path without a further
re-read. Incremental passes SHALL NOT retry.

#### Scenario: Live file settles

- **WHEN** a full ingest reads a file, the file grows before the commit, and then stops
  growing
- **THEN** the system SHALL re-ingest it from scratch and commit the grown file, and the
  file SHALL count as ingested, not skipped

#### Scenario: File never settles

- **WHEN** the file changes before every commit, including the last retry's
- **THEN** the system SHALL leave its `ingest_state` and rows as they were, count it as
  skipped, and list its path among the files still changing

#### Scenario: File keeps changing through the wait

- **WHEN** the file is still changing when ten seconds of waiting have passed
- **THEN** the system SHALL NOT re-read it, and SHALL count it as skipped and list its
  path among the files still changing

#### Scenario: File removed while waiting

- **WHEN** the file is removed or can no longer be stat'd while the system waits to retry
  it, or is removed during the last retry
- **THEN** the system SHALL count it as skipped, as a single attempt would, and SHALL NOT
  list it among the files still changing

#### Scenario: Retry rebuilds from scratch

- **WHEN** a retried file is long enough that an incremental pass could resume from its
  stored offset
- **THEN** the retry SHALL still re-ingest it from scratch, replacing every row an earlier
  ingest wrote for it

#### Scenario: Summary names the files

- **WHEN** `clio index --full` finishes with files still changing
- **THEN** it SHALL print each such path to stderr with a hint to rerun once the session
  is idle and Claude Code is closed, and SHALL still exit successfully, including when
  such a file belongs to a session pruned by `clio prune-raw` (it is restored by the
  next full reindex, so it is not reported as unrestorable)

#### Scenario: Cancelled while waiting

- **WHEN** the run is cancelled while the system waits to retry a file
- **THEN** the forced ingest SHALL stop and return the cancellation as an error, not
  report the pass as finished

#### Scenario: Incremental pass

- **WHEN** a non-forced pass hits a file that changed before its commit
- **THEN** the system SHALL abort that file's commit without retrying, as before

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

### Requirement: Migration 0018 backfills ended_at the old incremental upsert cleared
Migration `0018_backfill_session_ended_at.sql` SHALL set `sessions.ended_at` to the
session's largest `messages.ts` (both unix seconds from the same line timestamp) for
every session whose `ended_at` is NULL and that has at least one timestamped message,
and SHALL change no other row. It repairs rows written before the fix to incremental
`upsertSession`, where a batch without a timestamp stored `ended_at = NULL` for a
timestamped session (SQLite's multi-argument `MAX` returns NULL when any argument is
NULL), so retention aged it by `started_at`. For Codex, and for any session whose newest timestamped line
produced no message (e.g. an `event_msg`), the backfilled value is a lower bound of the
original `ended_at`. Decided 2026-11-07.

#### Scenario: NULL ended_at with timestamped messages is backfilled
- **WHEN** a session has `ended_at` NULL and messages with timestamps, and migration
  0018 runs
- **THEN** its `ended_at` equals the largest message `ts`, for Claude Code, Codex, and
  rows without a source alike

#### Scenario: Other sessions are left alone
- **WHEN** migration 0018 runs over a session whose `ended_at` is already set (even if a
  message is newer), a session whose messages carry no timestamp, and a session with no
  messages
- **THEN** each keeps its stored `ended_at` (the last two stay NULL)

#### Scenario: Re-running the migration changes nothing
- **WHEN** migration 0018 is applied a second time to the same database
- **THEN** every session's `ended_at` is identical to the result of the first run

### Requirement: Messages typed while Claude Code is busy are indexed
The system SHALL index an `attachment` event whose payload is a `queued_command` with
`origin.kind` `human`, `commandMode` `prompt` and no true `isMeta` as a user message,
with the same redaction, `<private>` removal, harness element removal, size cap and
session title handling as a user event. Its `seq` SHALL follow its place in the
transcript and its `ts` SHALL be the event's timestamp, which may be earlier than that
of the preceding message. A queued command of any other origin, or with none, SHALL NOT
be indexed.

#### Scenario: Queued message with no user event
- **WHEN** a transcript holds a human queued command between a tool call and a prompt
- **THEN** it is stored as a user message between the two, and search finds it

#### Scenario: Queued command from a machine
- **WHEN** a queued command comes from a task notification, another agent, a
  coordinator, an unclassified origin or no origin
- **THEN** nothing of it is stored

### Requirement: A queued message is stored once
The system SHALL NOT store a user event that follows a queued message of the same
session when its stored text is identical and either its `uuid` equals the queued
`source_uuid` or its `sentAtMs` is within 100 ms of the queued timestamp. Text alone
SHALL NOT merge two messages, and one queued message SHALL absorb at most one user
event. When identity cannot be established both rows SHALL be kept: this includes a
user event written before its attachment, and a queued row whose `raw_json` was pruned
before the user event was read by a later pass.

#### Scenario: Same message recorded twice
- **WHEN** a user event with the queued message's identity and text follows it, in the
  same ingest pass or a later one
- **THEN** one row is stored

#### Scenario: Same words typed again
- **WHEN** a second message has the same text but neither that `uuid` nor that send time
- **THEN** both are stored

### Requirement: Outdated Claude usage is recomputed without rewriting messages
Each `session_usage` row SHALL record the usage algorithm version that computed it, with a
default meaning the oldest, so that rows written by an older binary are recognised. An ingest
pass that finds nothing new to index in the Claude file owning a session that has any
`claude-code` row of an older version, or whose file is flagged `usage_stale`, SHALL recompute that session's aggregate from the
committed region of the file, without rewriting messages. A failed or raced scan SHALL leave
the rows, or the flag, for a later pass. Rows of other sources SHALL NOT be considered. `clio index` SHALL
report how many sessions were recomputed this way, when any.

#### Scenario: Aggregates from before the upgrade are recomputed
- **WHEN** an index holding uuid-deduplicated totals is upgraded and an ingest pass runs
- **THEN** sessions whose transcript exists hold `message.id`-deduplicated totals, and pruned
  `raw_json` stays pruned

#### Scenario: An older binary writes after the upgrade
- **WHEN** an older clio process rewrites a session's usage after it was recomputed
- **THEN** the next ingest pass of the new version recomputes it again

#### Scenario: Flag left by a failed scan
- **WHEN** a file is flagged `usage_stale` and has not changed since
- **THEN** the next ingest pass scans it again and clears the flag if the scan succeeds

#### Scenario: Transcript ending in a partial line
- **WHEN** an outdated session's file has grown only by a line without its newline
- **THEN** its aggregate is still recomputed

#### Scenario: Deleted transcripts keep their totals
- **WHEN** a session's transcript no longer exists
- **THEN** its totals are kept at their old version

### Requirement: Forgotten sessions are not indexed again

The system SHALL keep the ids of forgotten sessions and SHALL skip their transcripts, and
those of their subagents, in every index pass, including `--full` and the file watcher.
Deleting the rows and recording the id SHALL happen in one transaction. The record SHALL
hold no title, path or text. A subagent belongs to a session when it names it as its
parent or when its Claude Code transcript lies anywhere beneath that session's `subagents` folder. A
Codex link requires both `payload.source.subagent` and `payload.parent_thread_id` in a first-line `session_meta`. It extends to
the parent's ancestors. An empty id SHALL never be recorded or matched.

The system SHALL record, for each session, the parent of a Codex subagent and whether the
transcript names the project path. For sessions indexed by an earlier version it SHALL fill
these in on the next pass without indexing the transcripts again.

#### Scenario: Transcript still exists

- **WHEN** a session was forgotten and its transcript is still on disk or grows
- **THEN** no index run SHALL add it back

#### Scenario: Interrupted

- **WHEN** the command is killed before it finishes
- **THEN** each session SHALL be either fully indexed or fully forgotten

#### Scenario: Late or temporarily unreadable parent

- **WHEN** a forgotten conversation's Codex child is identified after its own descendants were indexed
- **THEN** the system SHALL remove the branch and record its ids under the forgotten id atomically, regardless of file order
- **AND** undo SHALL release that branch while preserving independent forget requests
- **AND** unavailable roots and cleared Codex links SHALL be retried without rescanning known headers or waiting for a writer during read catch-up

#### Scenario: First cwd arrives later

- **WHEN** an append first identifies a Claude Code session's folder
- **THEN** the recorded folder SHALL replace the guess and later cwd changes SHALL leave it intact

#### Scenario: Another conversation has a subagent file of the same name

- **WHEN** two conversations each hold a subagent transcript of the same name and one of them is forgotten
- **THEN** the other's SHALL stay indexed, or be indexed when it appears, in any file order

#### Scenario: Transcript grew between the last pass of an older version and the first of this one

- **WHEN** the added lines name another folder than the first one in the transcript
- **THEN** the session's project SHALL be the first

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

