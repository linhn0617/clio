## ADDED Requirements

### Requirement: Messages typed while Claude Code is busy are indexed
The system SHALL index an `attachment` event whose payload is a `queued_command` with
`origin.kind` `human`, `commandMode` `prompt` and no true `isMeta` as a user message,
with the same redaction, `<private>` removal, harness element removal, size cap and
session title handling as a user event. Its `seq` SHALL follow its place in the
transcript and its `ts` SHALL be the event's timestamp, which may be earlier than that
of the preceding message. A queued command of any other origin, or with none, SHALL NOT
be indexed.

#### Scenario: Queued message with no user event
- **WHEN** a transcript holds a human queued command between a tool call and a prompt
- **THEN** it is stored as a user message between the two, and search finds it

#### Scenario: Queued command from a machine
- **WHEN** a queued command comes from a task notification, another agent, a
  coordinator, an unclassified origin or no origin
- **THEN** nothing of it is stored

### Requirement: A queued message is stored once
The system SHALL NOT store a user event that follows a queued message of the same
session when its stored text is identical and either its `uuid` equals the queued
`source_uuid` or its `sentAtMs` is within 100 ms of the queued timestamp. Text alone
SHALL NOT merge two messages, and one queued message SHALL absorb at most one user
event. When identity cannot be established both rows SHALL be kept: this includes a
user event written before its attachment, and a queued row whose `raw_json` was pruned
before the user event was read by a later pass.

#### Scenario: Same message recorded twice
- **WHEN** a user event with the queued message's identity and text follows it, in the
  same ingest pass or a later one
- **THEN** one row is stored

#### Scenario: Same words typed again
- **WHEN** a second message has the same text but neither that `uuid` nor that send time
- **THEN** both are stored
