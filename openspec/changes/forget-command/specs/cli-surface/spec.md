## ADDED Requirements

### Requirement: forget removes chosen sessions from the index

`clio forget <session-id>` SHALL remove one session, and `clio forget --project <path>`
every indexed session whose project is that path or lies beneath it, together with their
subagents: messages, full-text entries, tool data, usage and the session row. It SHALL
list the sessions and ask before deleting; `--yes` SHALL skip the question and `--dry-run`
SHALL delete nothing. Without a terminal to ask on and without `--yes`, it SHALL refuse.
It SHALL NOT change or delete a transcript, and SHALL say when one still exists. It SHALL
say that deleted text can remain in the database file until a vacuum, unless `--vacuum`
was given.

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

#### Scenario: MCP server running

- **WHEN** `clio mcp` holds the index lock
- **THEN** the command SHALL exit with an error and delete nothing

#### Scenario: Undo

- **WHEN** the user runs `clio forget --undo <full id>` and the transcript still exists
- **THEN** the next index run SHALL index the session again
