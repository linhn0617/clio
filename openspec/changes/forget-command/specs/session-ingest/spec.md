## ADDED Requirements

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
