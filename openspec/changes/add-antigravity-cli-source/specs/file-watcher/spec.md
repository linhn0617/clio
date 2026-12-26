## ADDED Requirements

### Requirement: A source can limit which directories are watched

The watcher SHALL let a source adapter declare which directories below its root can lead to a
transcript, and for such a source SHALL watch only those directories, both at startup and when a
directory is created later. A source that declares nothing SHALL be watched recursively as before. For
Antigravity the watched directories SHALL be the `brain` root, each `<conversation_id>`, its
`.system_generated` directory and that directory's `logs`; `steps`, `chunks` and any other
directory SHALL NOT be watched. The periodic full walk SHALL be unaffected.

#### Scenario: Per-step output directories are not watched

- **WHEN** a conversation has 200 directories under `.system_generated/steps/`
- **THEN** the watcher SHALL add no watch for any of them

#### Scenario: A new Antigravity conversation is live-ingested

- **WHEN** the watcher is running and a new conversation directory with a `transcript_full.jsonl`
  appears
- **THEN** it SHALL be ingested as an `antigravity` session without a manual command

#### Scenario: Other sources are watched as before

- **WHEN** a new directory appears under the Claude Code or Codex root
- **THEN** it and its subdirectories SHALL be watched

### Requirement: Slow whole-file replays are spaced out

For a source whose adapter replays the whole file on every change, the watcher SHALL, after a
read that took 250 ms or more, wait at least five times that long, at most 30 seconds, before
reading that file again. A file deferred this way SHALL be read once the wait ends whether or
not it changed again. Faster reads, other sources and full ingest passes SHALL NOT be delayed.

#### Scenario: Continuous appends to a long conversation

- **WHEN** a transcript whose replay takes 2 seconds changes every second
- **THEN** the watcher SHALL read it about every 10 seconds, not after every change

#### Scenario: The conversation goes quiet

- **WHEN** a change arrives during the wait and no further change follows
- **THEN** the file SHALL be read once the wait ends, and the index SHALL equal a from-scratch
  ingest of it

#### Scenario: Append-only sources are unchanged

- **WHEN** a Claude Code or Codex file changes
- **THEN** it SHALL be ingested in the next batch, as before
