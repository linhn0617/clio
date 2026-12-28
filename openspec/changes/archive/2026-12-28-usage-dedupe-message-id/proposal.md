## Why

Claude Code writes one assistant response as several transcript lines (text, thinking,
each tool_use), each with its own uuid and the same `message.id` and `message.usage`.
Deduplicating by uuid counted a response once per line. On 60 real session files, the
totals were 2.2 to 2.8 times the `message.id`-deduplicated ones.

## What Changes

- **usage-summary**, **session-ingest**: Claude usage is deduplicated by `message.id`,
  falling back to the outer uuid.
- Migration 0019 adds `session_usage.usage_version`. An ingest pass recomputes older
  Claude aggregates from the transcript, usage only, including after an older binary
  rewrote them. Until then, and for deleted transcripts, they show as stale.
- `clio doctor` counts them; `clio index` reports how many it recomputed.
- Codex and Antigravity usage are unchanged.

## Impact

- New: `internal/db/migrations/0019_usage_dedupe_message_id.sql`.
- Changed: `internal/ingest/{usage,ingest}.go`, `internal/sessions/usage.go`,
  `internal/doctor/doctor.go`, `internal/cli/index.go`, `internal/db/usage.go`,
  `docs/USAGE.md`, `CHANGELOG.md`.
