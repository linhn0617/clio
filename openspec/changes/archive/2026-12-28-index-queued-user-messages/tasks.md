## 1. Spec

- [x] 1.1 Change validates with `openspec validate index-queued-user-messages --strict`.

## 2. Ingest

- [x] 2.1 Read human queued commands as user messages.
- [x] 2.2 Store a message once when a user event repeats it, also across incremental passes.
- [x] 2.3 Tests: placement, non-human variants, redaction, repeated text, re-index and append.

## 3. Docs

- [x] 3.1 `docs/USAGE.md` and `CHANGELOG.md`.
