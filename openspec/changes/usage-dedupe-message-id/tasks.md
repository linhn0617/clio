## 1. Spec

- [x] 1.1 Change validates with `openspec validate usage-dedupe-message-id --strict`.

## 2. Ingest

- [x] 2.1 Red-first tests, then deduplicate by `message.id`.
- [x] 2.2 Version usage rows; recompute older ones without rewriting messages.
- [x] 2.3 Stale marking and doctor counts; `clio index` reports recomputes.

## 3. Docs

- [x] 3.1 `docs/USAGE.md` and `CHANGELOG.md`.
