## ADDED Requirements

### Requirement: Forgotten sessions are not indexed again

The system SHALL keep the ids of forgotten sessions and SHALL skip their transcripts, and
those of their subagents, in every index pass, including `--full` and the file watcher.
Deleting the rows and recording the id SHALL happen in one transaction. The record SHALL
hold no title, path or text.

#### Scenario: Transcript still exists

- **WHEN** a session was forgotten and its transcript is still on disk or grows
- **THEN** no index run SHALL add it back

#### Scenario: Interrupted

- **WHEN** the command is killed before it finishes
- **THEN** each session SHALL be either fully indexed or fully forgotten
