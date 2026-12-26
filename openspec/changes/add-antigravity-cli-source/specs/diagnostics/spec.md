## MODIFIED Requirements

### Requirement: Diagnostics are source-partitioned

`clio doctor` SHALL report ingest health per source **by iterating the registered sources
from the source registry**, not by special-casing any source by name, distinguishing a
source that is healthy and reconciled from one whose rows are preserved because its root is
currently unavailable (purge skipped). A source whose root is optional and absent (for
example a tool that is not installed) SHALL NOT be reported as a failure, and `doctor` SHALL
print no root line for it. It SHALL report any cross-source uuid conflicts recorded in `source_conflicts`,
and SHALL report files found under a registered source root that no adapter owns. For a
source whose registry entry declares which files are transcripts, ingest coverage SHALL
compare only those files with the tracked ones; other `.jsonl` files below that root SHALL be
reported as a count and SHALL NOT fail the check. The `codex` entry declares rollout files. A
tracked row for a file below such a root that the source does not accept SHALL be counted as
ignored by source reconciliation and index freshness and SHALL NOT fail either.

#### Scenario: A missing source root is reported as preserved, not healthy

- **WHEN** a source's root is unavailable and its rows are retained
- **THEN** `doctor` SHALL report that source's rows as preserved (root unavailable), not as fully reconciled

#### Scenario: Source conflicts are surfaced

- **WHEN** a `source_conflicts` row exists
- **THEN** `doctor` SHALL report the unindexed file and the conflicting sources

#### Scenario: Per-source health is driven by the registry

- **WHEN** `doctor` runs with `claude-code` and `codex` registered
- **THEN** it SHALL report each source's health by iterating the registry, producing the
  same per-source output as before, apart from the count of ignored files for `codex`, without
  a codex-specific branch

#### Scenario: Files a source deliberately ignores do not fail coverage

- **WHEN** every Antigravity `transcript_full.jsonl` is tracked and each has an untracked sibling
  `transcript.jsonl` and untracked files under `logs/chunks/`
- **THEN** ingest coverage SHALL pass, and its detail SHALL state how many other `.jsonl` files
  were ignored

#### Scenario: An untracked transcript still fails coverage

- **WHEN** an Antigravity `transcript_full.jsonl` on disk is not tracked
- **THEN** ingest coverage SHALL fail for that source

#### Scenario: A stray file under the Codex root

- **WHEN** a `.jsonl` that is not a rollout lies under the Codex sessions root, whether new or
  indexed by an earlier version and changed since
- **THEN** ingest coverage, source reconciliation and index freshness SHALL NOT fail for it, and
  SHALL count it as ignored where they list it
