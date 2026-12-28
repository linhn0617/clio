## 1. Index

- [x] 1.1 Migration: table of forgotten session ids.
- [x] 1.2 Skip forgotten sessions and their subagents in every ingest path.
- [x] 1.3 Delete a session with its subagents and record the id in one transaction.

## 2. Command

- [x] 2.1 `clio forget <id>`, `--project`, `--dry-run`, `--yes`, `--vacuum`, `--undo`, `--list`.
- [x] 2.2 Refuse while `clio mcp` holds the lock.

- [x] 2.3 `clio doctor` counts forgotten transcripts apart.

## 3. Docs

- [x] 3.1 `docs/USAGE.md` (en, zh-TW), both READMEs and `CHANGELOG.md`.
