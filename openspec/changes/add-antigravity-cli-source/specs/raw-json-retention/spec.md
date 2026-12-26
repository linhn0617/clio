## MODIFIED Requirements

### Requirement: pruned raw_json is restorable and restore failure is visible
Pruning SHALL be reversible for every eligible (restorable) session: a
subsequent `clio index --full` re-derives and re-stores `raw_json` from the
source file (Claude re-parse, Codex rollout, Antigravity transcript). With a raw retention window set,
`--full` keeps sessions older than the window blank; the restore path is
`clio config raw-retention off` followed by `clio index --full`, and the help text
of `prune-raw` and `index --full` SHALL say so. Because
full reindex logs per-file failures and continues, `clio index --full` SHALL,
after a full run, report and exit non-zero if any session still has pruned
`raw_json`, so an unrestored prune is never silent. A session whose source file
the full run skipped as still changing is excepted: the run names that file
instead, and the next full reindex restores it. A session older than the run's
retention cutoff is also excepted, because the window keeps it blank on purpose; a
session with neither `ended_at` nor `started_at` is never excepted this way.
The prune command SHALL print the restore path on completion, and with a window set
that path SHALL be `clio config raw-retention off` followed by `clio index --full`.

#### Scenario: Full reindex restores pruned raw_json for both sources
- **WHEN** Claude and Codex sessions are each pruned and then `clio
  index --full` runs with their source files present
- **THEN** each session's `raw_json` is repopulated

#### Scenario: Unrestored prune is surfaced
- **WHEN** after `clio index --full` some pruned session was not restored (e.g.
  its file became unreadable)
- **THEN** the command reports that session and exits non-zero

#### Scenario: Pruned session whose file is still changing
- **WHEN** after `clio index --full` a pruned session was not restored only
  because its source file kept changing during the run
- **THEN** the command names that file as still changing, does not report the
  session as unrestored, and exits successfully

#### Scenario: Session blank by retention is not a residual
- **WHEN** `clio index --full` runs with retention `14d` and a session older than 14
  days ends with blank raw_json
- **THEN** the command does not report it and exits successfully, while a pruned
  session inside the window is still reported

#### Scenario: Blank undated session is still a residual
- **WHEN** `clio index --full` runs with retention set and a session with neither
  `ended_at` nor `started_at` still has blank raw_json
- **THEN** the command reports it and exits non-zero

#### Scenario: Retention off restores
- **WHEN** the user runs `clio config raw-retention off` and then `clio index --full`
- **THEN** raw_json is restored for every session whose source file exists

#### Scenario: prune-raw restore hint with retention set
- **WHEN** retention is `14d` and `clio prune-raw --older-than 14d` prunes a session
- **THEN** its closing hint names `clio config raw-retention off`, then
  `clio index --full`, and with retention off the hint stays `clio index --full`
