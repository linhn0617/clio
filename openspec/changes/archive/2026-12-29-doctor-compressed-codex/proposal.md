## Why

Codex can replace a rollout older than seven days with `rollout-*.jsonl.zst`. The option
(`local_thread_store_compression`) is under development and off by default in 0.180.0, but
the experimental app-server request `rollout/compress` does it even when the option is off.
clio reads only `rollout-*.jsonl`, so such a conversation is left out of the index and
`clio doctor` reports everything as fine.

## What Changes

- **diagnostics**: `clio doctor` reports transcripts that exist only in compressed form.
- clio does not decompress or index them.

## Impact

- Changed: `internal/registry/{codex,registry}.go`, `internal/doctor/doctor.go`,
  `docs/USAGE.md`, `CHANGELOG.md`.
- No schema change. Nothing is printed when there is no such file.
