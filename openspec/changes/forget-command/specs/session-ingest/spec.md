## ADDED Requirements

### Requirement: Forgotten sessions are not indexed again

The system SHALL keep the ids of forgotten sessions and SHALL skip their transcripts, and
those of their subagents, in every index pass, including `--full` and the file watcher.
Deleting the rows and recording the id SHALL happen in one transaction. The record SHALL
hold no title, path or text. A subagent belongs to a session when it names it as its
parent or when its transcript lies anywhere beneath that session's `subagents` folder. A
Codex subagent belongs to the session its first line names as `parent_thread_id`, and to
that one's parent in turn. An empty id SHALL never be recorded or matched.

The system SHALL record, for each session, the parent of a Codex subagent and whether the
transcript names the project path. For sessions indexed by an earlier version it SHALL fill
these in on the next pass without indexing the transcripts again.

#### Scenario: Transcript still exists

- **WHEN** a session was forgotten and its transcript is still on disk or grows
- **THEN** no index run SHALL add it back

#### Scenario: Interrupted

- **WHEN** the command is killed before it finishes
- **THEN** each session SHALL be either fully indexed or fully forgotten
