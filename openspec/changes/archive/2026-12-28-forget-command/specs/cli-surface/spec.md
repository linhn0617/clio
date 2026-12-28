## ADDED Requirements

### Requirement: forget removes chosen sessions from the index

`clio forget <session-id>` SHALL remove one session, and `clio forget --project <path>`
every indexed session whose project is that path or lies beneath it, together with their
subagents: messages, full-text entries, tool data, usage and the session row. It SHALL
list the sessions and ask before deleting; `--yes` SHALL skip the question and `--dry-run`
SHALL delete nothing. Without a terminal to ask on and without `--yes`, it SHALL refuse.
It SHALL NOT change or delete a transcript, and SHALL say when one still exists. It SHALL
say that deleted text can remain in the database file until a vacuum, unless `--vacuum`
was given; `--vacuum` SHALL fail rather than claim success when such text may remain.
`--list` SHALL print the ids of forgotten sessions. `clio doctor` SHALL NOT report a
forgotten transcript as missing from the index.

#### Scenario: Forget one session

- **WHEN** the user confirms `clio forget <id>`
- **THEN** `search`, `ask`, `show`, `list` and `usage` SHALL no longer return the session
  or its subagents

#### Scenario: Ambiguous id

- **WHEN** the id prefix matches several sessions
- **THEN** nothing SHALL be deleted and the candidates SHALL be listed

#### Scenario: Project with a similar name

- **WHEN** the user forgets `/x/foo` and `/x/foo-bar` is also indexed
- **THEN** the sessions of `/x/foo-bar` SHALL be kept

#### Scenario: Guessed project

- **WHEN** a session names no folder, so that its stored project is a guess from the
  transcript's directory name
- **THEN** `--project` SHALL list it, leave it in the index and say so again at the end

#### Scenario: Interrupted question

- **WHEN** the user presses Ctrl-C at the question
- **THEN** the command SHALL exit and delete nothing

#### Scenario: MCP server running

- **WHEN** `clio mcp` holds the index lock
- **THEN** the command SHALL exit with an error and delete nothing

#### Scenario: Vacuum

- **WHEN** `clio forget <id> --vacuum` succeeds
- **THEN** the database file and its write-ahead log SHALL hold no conversation text that only the
  forgotten session contained

#### Scenario: Undo

- **WHEN** the user runs `clio forget --undo <full id>` and the transcript still exists
- **THEN** the next index run SHALL index the session again

#### Scenario: Unresolved Codex parents

- **WHEN** a Codex session or a project is forgotten with Codex origins still pending
- **THEN** the final output SHALL report how many sessions may be subagents

### Requirement: Nested subagents

CLI, Browse and MCP SHALL list and count all descendants under their conversation across sources.
MCP activity SHALL count the conversation once per bucket.

#### Scenario: Incomplete or cyclic ancestry

- **WHEN** a parent is absent or filtered out
- **THEN** its child SHALL remain visible before pagination
- **AND** cycles SHALL remain reachable without duplicates or self-inclusion
