## MODIFIED Requirements

### Requirement: Parsers extract token usage per source
Ingest SHALL extract token usage during normal indexing for both sources, each producing a
deterministic aggregate from complete state: Claude Code runs a dedicated usage pass over the
session's **original source file** (extracting only outer uuid, `message.id`,
`message.model`, and `message.usage`; deduplicated by `message.id`, or by outer uuid when
there is no string `message.id`, with the later line winning; grouped by model) — the
filtered `messages` table MUST NOT be used as the usage source, because the parser excludes
clio-MCP tool-use events that still carry usage; Codex takes the latest cumulative
`total_token_usage` observed in the session's rollout file (one rollout file is one session —
no cross-file summing) and always writes the `(mixed)` model sentinel. The Claude usage scan SHALL run outside the write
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

## ADDED Requirements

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
