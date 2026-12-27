## Why

On the maintainer's machine 56% of `clio recall` runs over 30 days came from a compaction.
At that point the model has a summary of its own conversation, and the digest gives it
other conversations. What it has lost is this one: the task as first stated, and the
instructions and prohibitions the user added since.

## What Changes

- **recall-hook**: when the SessionStart payload says `source: compact`, `clio recall`
  prints, above the digest, the user's own messages from the conversation, verbatim:
  the first one and the latest ones, at most 3,000 characters.
- They are read from the payload's `transcript_path`, not the index, which can lag and
  does not hold prompts typed while Claude was working. Each goes through the ingest
  parser, so redaction, `<private>` and harness stripping match the index. A message
  with terminal control codes, real or spelled out, is left out whole and counted in a
  notice: such codes defeat the redaction rules, and removing them can expose a secret.
  The digest's closing excerpt follows the same rule. An indexed
  message carries its `seq` for the MCP `read_session` tool.
- No LLM, no summary, no schema change, no ingest; other sources print what they did.

## Impact

- New: `internal/cli/recall_compact.go`.
- Changed: `internal/cli/recall.go`, `internal/sessions/{sessions,title}.go`,
  `docs/USAGE.md`, `README.md`, `README_zh-TW.md`, `CHANGELOG.md`.
