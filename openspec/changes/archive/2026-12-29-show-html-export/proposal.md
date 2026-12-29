## Why

People want to hand a conversation to a colleague. `clio show` prints markdown, JSON or the
raw events: none of them opens well for someone without clio, and the raw transcript file
holds secrets that clio masks in its index.

## What Changes

- **cli-surface**: `clio show --format html` writes the conversation as one HTML file.
- It is masked again on export, and the author is told to read it before sharing.
- `clio show --output <file>` writes any format to a file, so no shell re-encodes it.

## Impact

- New: `internal/cli/show_html.go`, `internal/cli/show.html.tmpl`.
- Changed: `internal/cli/show.go`, `internal/ingest/redact.go` (exports the text redactor),
  `docs/USAGE.md`, `docs/DETAILS.md`, `docs/DETAILS_zh-TW.md`, `CHANGELOG.md`.
- No schema change, no new dependency. The other formats are unchanged.
