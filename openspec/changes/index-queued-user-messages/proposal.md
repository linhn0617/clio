## Why

A message typed while Claude Code is busy is delivered mid-turn and written to the
transcript as an `attachment` event wrapping a `queued_command`, with no `user`
event. The parser read only `user` and `assistant` events, so these messages, often
corrections such as "don't push", could not be searched or shown.

## What Changes

- **session-ingest**: a `queued_command` attachment a person typed (`origin.kind`
  `human`, `commandMode` `prompt`, not `isMeta`) is indexed as a user message. A later
  user event carrying the same identity and text is not stored again.
- **documentation**: `docs/USAGE.md` describes this and the `clio index --full` backfill.
- Unchanged: schema, dependencies, search and MCP surfaces.

## Impact

- New: `internal/ingest/queued.go`.
- Changed: `internal/ingest/{parser,source,ingest}.go`, `internal/model/model.go`,
  `docs/USAGE.md`, `CHANGELOG.md`.
- Existing indexes gain the messages only through `clio index --full`, which renumbers
  `seq` in the affected sessions.
