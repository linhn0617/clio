Order matters: sections 1–7 can merge without exposing the source. Section 9 waits for
section 8.

## 1. Fixtures

- [x] 1.1 Create `internal/ingest/testdata/antigravity/brain/<conversation_id>/.system_generated/logs/`
  from the five captured conversations, with `transcript_full.jsonl`, `transcript.jsonl` and, for
  the second batch, `chunks/`. Add the snapshot of `5a7b4999` from before `--continue` outside
  `brain/`. Shorten the long output of `a70993e1` but keep its notice and `<truncated …>` line.
  Replace the home directory path with `/Users/dev` everywhere, including inside
  `file://` links, tool arguments and tool results, and the bare user name, which also appears as
  the file owner in the `ls -la` output of `a3cc19a0`. Replace the `response_id` values with
  made-up unique ones, consistently.
  *Acceptance:* a test fails if any file below `testdata/antigravity` contains `/Users/` followed
  by anything but `dev`; every line still parses as JSON; a manual search for the capturing
  user's name finds nothing.
- [x] 1.2 Do **not** commit the captured `conversation_summaries.db`: its `raw_summary` blob also
  holds the path and prompt. Build the database in a test helper from the observed
  `CREATE TABLE` statement, with rows for the fixture conversations.
- [x] 1.3 Put synthesized transcripts in the test source, each commented as synthesized and
  naming what has not been observed.

## 2. Source identity (not yet exposed)

- [x] 2.1 Add `model.SourceAntigravity = "antigravity"` and `config.AntigravityBrainDir()`, with a
  config test.
- [x] 2.2 Add the optional `IsTranscript func(root, path string) bool` field to `registry.Entry`
  and the Antigravity path predicate. Do not add the `Seed` entry yet.
  *Acceptance:* table test covering the exact path, the sibling `transcript.jsonl`, both
  `chunks/` files, a deeper and a shallower path, a file outside the root, and an empty root.

## 3. Shared routing and coverage

- [x] 3.1 In `Ingester.sourceFor` (`internal/ingest/source.go`), return nil for a file that lies
  under a non-default source's root but is owned by none of them.
  *Acceptance:* tests through both `IngestAll` and `IngestFile`: a stray `.jsonl` below an extra
  root creates no session and no `ingest_state` row. Existing Claude Code and Codex tests pass
  unchanged.
- [x] 3.2 Make `coverageBySource` (`internal/doctor/doctor.go`) count only files accepted by the
  entry's `IsTranscript`, and state the number of ignored files.
  *Acceptance:* passes with tracked `transcript_full.jsonl` plus the three untracked files, and
  reports 3 ignored;
  fails when a `transcript_full.jsonl` is untracked; output for sources without the field is
  unchanged. The Codex entry declares the field too, so its line gains an ignored count, and
  reconciliation and freshness count stray rows as ignored.
- [x] 3.3 Let a source limit the watched directories, and apply it in `addDirsRecursive`
  (`internal/watcher/watcher.go`), which also handles newly created directories.
  *Acceptance:* `steps/<n>` and `chunks` are never added, at startup or when created later; a new
  conversation is ingested before the backstop walk, also when `logs` is created after its
  parents; Claude Code and Codex watching is unchanged.

## 4. Parser (`internal/ingest/antigravity.go`)

- [x] 4.1 `antigravitySource` with `Name`, `Owns`, `SessionIDFromPath`, `Roots`, and
  `WholeFileReplay` returning true.
- [x] 4.2 `ParseFile` using `readCappedLine`, with the step mapping of `design.md` §3.
  *Acceptance:* golden tests on all five fixtures assert the full list of (seq, role, content),
  `turn_count` (2 for the two continued ones, else 1), start and end times, and zero unparsed
  lines.
- [x] 4.3 User text unwrapping. *Tests:* wrapper with metadata; both tags mentioned inside the
  request; an unknown trailing element; no wrapper; opener without closer; metadata only (no
  turn); a private-only request (no turn); a secret inside the request.
- [x] 4.4 Conservative paths. *Tests:* unknown `type`, `USER_INPUT` with another `source`,
  malformed line and over-cap line are each counted once while the other steps are indexed;
  `SYSTEM_MESSAGE` is not counted; a background task report (fixture from sample `3ea644d0`) is stored as a tool result, while the restart notice, a report with another conversation's id and a report without `finished with result:` are skipped; a repeated `step_index` keeps both texts; a trailing partial
  line is left for the next pass.
- [x] 4.5 Tool calls: messages, targets and the guard on `call_mcp_tool` with `ServerName`
  `clio`. *Tests:* the four known tools, a `call_mcp_tool` to another server (server and tool
  named, `Arguments` absent from the message), an unknown tool, a missing or non-string argument, several calls in one step, a secret
  crossing the 200-byte summary cut, no file content in the message, and a clio call whose
  results are dropped up to the next model step.
- [x] 4.6 Tool results. *Tests:* the time lines are removed from `content` but kept in `raw_json`;
  only one of them, a wrong order or an unparsable time leaves the text whole; the exit-code line,
  the notice and the `<truncated …>` line are kept; a non-zero `exit_code` with either `status` is
  stored (synthesized); an `output.txt` with a marker word beside the transcript is never indexed.
- [x] 4.7 Lost beginning: a first `step_index` above 0 fails the pass when the session has
  messages, and is indexed with a warning when it has none.
  *Acceptance:* covered for incremental and forced ingest; rows, usage and `ingest_state` are
  unchanged after the failure; `doctor` source reconciliation reports the file.

## 5. Usage

- [x] 5.1 Sum usage during the replay with `usageAcc`, passing only `*_tokens` keys, and
  `finish(…, true)`.
  *Tests:* fixture totals checked against hand-computed numbers written in the test; two models;
  a repeated `response_id`; a missing `response_id`; missing token fields; an unknown
  `*_tokens` key; `step_index` never in `categories_json`; ingesting twice gives identical rows.

## 6. Project path and title

- [x] 6.1 Lookup function that copies and reads the copy, as in `design.md` §6. Derive the
  database path from the adapter's root (`conversation_summaries.db` beside `brain`) and the
  copy directory from clio's data directory, so tests never reach the real home directory.
  *Tests, with the repository's SQLite driver:* with no `-wal`, the source directory's file list
  and file bytes are identical before and after; with a second connection holding a row only in
  `-wal`, the lookup sees it, the source file list is unchanged, and that connection can still
  commit and checkpoint; a source file changed between the two stats on both attempts returns
  "unavailable" and leaves no copy; a leftover copy directory is removed at the start of a pass;
  the copy directory is removed after a pass that fails; sources over the size limit are not
  copied; missing file, missing table, missing column and a non-database file all return
  "unavailable" without an error reaching the caller.
- [x] 6.2 URI decoding. *Tests:* percent-encoding, several entries, a non-`file` scheme first, an
  empty array, invalid JSON, a relative result.
- [x] 6.3 Keep the stored `project_path` when the lookup is unavailable.
  *Acceptance:* ingest with the database, remove it, append a step, ingest: path unchanged.
- [x] 6.4 Title rules, including redaction of a database title and the `<private>` exception.
- [x] 6.5 Retry for sessions without a project path at the end of `IngestAll`.
  *Acceptance:* fills the path of an unchanged transcript; does not overwrite an existing path;
  does not open the database when no session needs it.

## 7. Verification

- [x] 7.1 Replay: go from the `5a7b4999` snapshot to the full file, rewrite an earlier step, and
  remove steps from the end. Each time the rows
  equal a from-scratch ingest, and old text is no longer found by search.
- [x] 7.2 Lifecycle, with the source added through `AddSource`: a deleted transcript is retained
  and marked; `--purge-missing` removes it; a missing `brain` root preserves rows; a new
  conversation is ingested by the watcher; raw retention blanks an old session's `raw_json` and
  a full reindex restores it with retention off.
- [x] 7.3 A uuid already owned by another source is refused and recorded in `source_conflicts`.
- [x] 7.4 Measure replay cost on a synthetic 5,000-step transcript, then continuous appending
  under the watcher's replay limit (`design.md` §4): 200 appends, one every 2 s. Record the
  results and the hardware in `measurements.md`. Gate, as decided by the maintainer on
  2026-12-26: (a) watcher replays take at most 20% of the session's wall time; (b) every
  appended step is indexed within 45 s at one append per 2 s or slower; (c) the final index
  equals a from-scratch ingest; (d) `fts bloat` ends under `doctor`'s 2.0. Each holds only under
  the conditions `measurements.md` states. A writer that appends several times a second without
  pausing is indexed only when it pauses (1 m 55 s behind at one append per 200 ms); the
  maintainer accepted this as a known limit (`design.md` §4), not a failure of the gate.
- [x] 7.5 `gofmt -l .` is empty; `go vet ./...` and `go test -race -timeout 20m ./...` pass;
  `openspec validate add-antigravity-cli-source --strict` passes.

## 8. SHIP GATE: real samples

**The source is not registered, released, announced as supported, or this change archived, until
8.1–8.9 are done.** 8.1–8.8 were taken on `agy` 1.6.4, macOS arm64, on 2026-12-26; 8.9 needs the
parser. Add a cleaned fixture (rules of 1.1) for each shape.

- [x] 8.1 Interactive session with several turns: `a98d8632` (four turns, TUI). Same shapes as
  headless. A command cancelled while waiting for approval: `adb32913` (`GENERIC`, `CANCELED`).
  An edited turn was not sampled.
- [x] 8.2a A `run_command` that succeeds: `a3cc19a0` (`design.md` §10).
- [x] 8.2b A `run_command` that exits non-zero: `cc77c385` (`DONE`, `exit_code` 1). One that runs
  past `WaitMsBeforeAsync`: `3ea644d0` (`RUNNING`, output later in a `SYSTEM_MESSAGE`).
- [x] 8.3 A long tool result: `a70993e1`. Shortened by `agy`, marked only in the text.
- [x] 8.4 One model step with several tool calls: `5a7b4999`. Results follow in call order.
- [x] 8.5a A `--continue` compared before and after: `5a7b4999`. The old file is a byte prefix.
- [x] 8.5b Append-only check on live transcripts: `24c1c2dc` (headless, 66 copies) and `a98d8632`
  (interactive, 11 sizes). Every copy is a byte prefix of the next and ends on a full line.
- [x] 8.6 Summaries database: `-shm` and `-wal` exist only while `agy` runs. `title` is empty for
  headless sessions and a model-written summary for interactive ones. When the row appears
  relative to the last step was not measured; the retry of 6.5 covers a late row.
- [x] 8.7 MCP calls are `call_mcp_tool` with `ServerName`, `ToolName`, `Arguments`: `ca1373b0`.
- [x] 8.8 A conversation with three chunk files: `04458ac0`. Chunks are 102,400-byte slices; joined,
  they equal the main file, which starts at step 0 and keeps growing.
- [x] 8.9 Compare 8.1–8.8 with the specs, correct specs and code where they differ, and confirm
  that all samples give zero unexplained unparsed lines.
- [ ] 8.10 (does not block) A subagent conversation, an image attachment, another `agy` version,
  Windows or Linux. Record what is found; anything beyond v1 is a new change.

## 9. Expose the source

- [x] 9.1 In one commit, add the `registry.Seed` entry (`Label` `[antigravity]`, `RootLabel`
  `antigravity brain dir`) and the registration in `NewWithBuiltinSources`.
- [x] 9.2 Update tests that pin the two-source list: `internal/registry/registry_test.go`,
  `internal/cli/common_test.go`, `internal/mcp/server_test.go`. Check that the CLI help, all five
  MCP `source` enums, the TUI label and the `doctor` root line include the source with no
  per-surface edits.
- [x] 9.3 End to end, with `HOME` and `XDG_DATA_HOME` pointing at a scratch directory holding
  copied transcripts: `clio index`, `search`, `list`, `show`, `activity --by file`, `usage` and
  `doctor`, each with `--source antigravity` where accepted. Default commands show no
  Antigravity rows.

## 10. Documentation

- [x] 10.1 `README.md` and `README_zh-TW.md`, kept in sync: the opt-in `--source antigravity`
  example, the paths clio reads, and that it never writes there.
- [x] 10.2 `docs/USAGE.md` (bilingual): the usage definition, and the known limits: tested on
  macOS with the versions from section 8, the middle of long tool outputs not searchable (and
  where `agy` keeps the full text), subagents not linked, project path empty when the
  summaries database has no row.
- [x] 10.3 `CHANGELOG.md`: the new source, the Codex stray-file change (§3.1), and that no
  reindex is needed.
- [x] 10.4 Update comments that list the sources as Claude Code and Codex only:
  `internal/model/model.go`, `internal/ingest/source.go` (including the note that no built-in
  source uses `WholeFileReplay`) and `internal/ingest/ingest.go`.
