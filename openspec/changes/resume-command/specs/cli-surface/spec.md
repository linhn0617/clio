## ADDED Requirements

### Requirement: search and show print the command that resumes a session

`clio search` and `clio show` SHALL print a command that reopens the session in the tool
it came from: `claude --resume <id>` for Claude Code and `codex resume <id>` for Codex,
always with the full id. When the session's project folder is recorded in the transcript
(not guessed from a directory name) and exists, the command SHALL first `cd` to it, quoted so that a POSIX shell runs nothing in its name. For a Claude Code
subagent the command SHALL be its parent's. `search` SHALL print it once per session, under the first
hit. JSON output SHALL carry it as `Resume` on each `search` hit and `resume` in `show`.
`show --format raw` SHALL NOT print it. clio SHALL NOT run the command.

#### Scenario: Session that can be resumed

- **WHEN** a hit's transcript still exists and its project folder is `/x/it's`
- **THEN** the system SHALL print `cd '/x/it'\''s' && claude --resume <full id>`

#### Scenario: Project folder renamed or removed

- **WHEN** the project folder no longer exists, or a Claude Code transcript names no folder
- **THEN** the command SHALL be printed without the `cd`

#### Scenario: Session that cannot be resumed

- **WHEN** the transcript has been deleted, the session is a subagent whose parent is not indexed, the
  source has no resume command, or the session id is not a UUID
- **THEN** no command SHALL be printed, and the JSON field SHALL be absent
