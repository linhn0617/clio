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
