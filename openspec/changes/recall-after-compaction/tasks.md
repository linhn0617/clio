## 1. Spec

- [x] 1.1 Change validates with `openspec validate recall-after-compaction --strict`.

## 2. Recall

- [x] 2.1 Read `source` and `transcript_path` from the SessionStart payload.
- [x] 2.2 Select the user's typed messages from the transcript; redact through the ingest parser.
- [x] 2.3 Render within 3,000 characters and the room the digest leaves; `seq` from the index when present.
- [x] 2.4 Leave out messages and closing excerpts that contain terminal control codes, with a notice.
- [x] 2.5 Leave out messages over 1 MB, and closing excerpts with text joined to a redaction marker.
- [x] 2.6 Any failure leaves the digest as it was.

## 3. Docs

- [x] 3.1 `docs/USAGE.md` (en, zh-TW), `README.md`, `README_zh-TW.md` (feature and privacy sections) and `CHANGELOG.md`.
