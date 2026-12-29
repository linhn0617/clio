## ADDED Requirements

### Requirement: doctor reports compressed transcripts
`clio doctor` SHALL report the transcripts below an available source root that exist only in
a compressed form the source's registry entry declares and clio does not read. The `codex`
entry declares `rollout-*.jsonl.zst`. A file whose transcript is not in the index, or
whose modification time differs from the one recorded when it was last indexed, SHALL fail
the check, and the detail SHALL give the number, one path and how to index it. The other
files SHALL be counted without failing the check. A file with its
uncompressed transcript beside it, a file whose session is indexed from another path, a file
whose name holds the id of a forgotten session and any other file SHALL NOT be reported.
Control codes in a printed path SHALL be removed. The check SHALL NOT be printed when there is nothing to report.

#### Scenario: A conversation compressed before clio indexed it

- **WHEN** a `rollout-*.jsonl.zst` lies below the Codex sessions root, without its `.jsonl`,
  and that `.jsonl` was never indexed
- **THEN** `doctor` SHALL warn, name the file and say how to index it

#### Scenario: A conversation compressed after clio indexed it

- **WHEN** the `.jsonl` was indexed, did not change afterwards, and Codex has since replaced it with `rollout-*.jsonl.zst`
- **THEN** `doctor` SHALL list it without failing this check, and SHALL say that
  `clio index --purge-missing` would drop it

#### Scenario: A conversation continued after clio indexed it, then compressed

- **WHEN** the `.jsonl` was indexed, was written to afterwards, and Codex replaced it with
  `rollout-*.jsonl.zst` before the next index run
- **THEN** `doctor` SHALL warn that it may have changed after being indexed

#### Scenario: Other files under the Codex root

- **WHEN** the root holds Codex's temporary files, backups or other `.zst` files
- **THEN** `doctor` SHALL NOT report them
