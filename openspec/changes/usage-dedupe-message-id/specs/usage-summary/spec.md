## MODIFIED Requirements

### Requirement: Aggregates are deterministic replacements
Each source's usage aggregate SHALL be a deterministic function of complete state — Claude:
recomputed by a dedicated usage pass over the session's **original source file** (not the
filtered messages table), deduplicated by `message.id` (outer uuid when there is none) with
the later line in the file winning; Codex: the latest observed cumulative `total_token_usage` of the session's single
rollout file. Aggregate writes SHALL be limited to
replace, delete (when complete state yields no usage), and no-op (Codex tail without token
events); no delta accumulation is stored for aggregates (per-file diagnostic counters follow
their pass-scope semantics: whole-file passes replace, Codex incremental accumulates). A
session retained after its source file was deleted SHALL keep its aggregate.

#### Scenario: Repeated ingest is idempotent
- **WHEN** the same session is indexed twice (incremental tail or full)
- **THEN** its `session_usage` rows are identical after both runs

#### Scenario: Session deletion removes usage
- **WHEN** a session's rows are purged (`clio index --purge-missing` on a deleted source
  file), or a full-commit rewrite completes with a completed usage scan result
- **THEN** its previous `session_usage` rows are deleted (or replaced) in the same transaction

#### Scenario: Retained session keeps usage
- **WHEN** a session's source file is deleted and reconciliation only marks it retained
- **THEN** its `session_usage` rows SHALL be kept

### Requirement: Stale usage is distinguishable from current
A failed usage scan SHALL set a per-file `usage_stale` flag (cleared on the next successful
scan). Doctor SHALL report stale-usage file counts, and every surface presenting session usage
(CLI, TUI, MCP) SHALL mark values from stale files as stale rather than presenting retained old
totals as current.

A `claude-code` total that an older usage algorithm computed may be overstated and SHALL be
marked stale on the same surfaces, including when read from a database not yet migrated. Doctor
SHALL count such sessions, warning only for those the next index can recompute: the transcript
exists under an indexed directory and holds a complete line, which doctor checks itself.

Staleness SHALL propagate to aggregates: any grouped row or subtotal (project, model,
per-source) that includes at least one stale session SHALL be marked stale and carry the count
of stale sessions it contains; stale sessions are included in (not excluded from) the totals.

#### Scenario: Retained totals marked stale
- **WHEN** a usage scan fails and the previous aggregate is retained
- **THEN** `clio usage` and MCP responses mark that session's usage as stale until a successful
  rescan clears the flag

#### Scenario: Stale propagates to grouped rows
- **WHEN** `clio usage --by project` aggregates a project containing one stale session
- **THEN** that project row is marked stale with its stale-session count, and the per-source
  subtotal covering it carries the same marking

#### Scenario: Old total of a deleted transcript
- **WHEN** a session's transcript was deleted before its usage was recomputed
- **THEN** its total is marked stale, and doctor reports it without failing, even if only
  `clio index` ran since the deletion

#### Scenario: Old total of a transcript no index can read again
- **WHEN** the transcript was emptied, or lies outside the indexed directories
- **THEN** its total is marked stale, and doctor reports it without failing

#### Scenario: Other sources are unaffected
- **WHEN** Codex or Antigravity usage rows carry the default algorithm version
- **THEN** they are not marked stale
