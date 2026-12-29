## Why

On the Search and Ask tabs the space bar did nothing, so a query could only be one word.
The preview could not scroll, and it often opened with the matched message below the screen.

## What Changes

- **tui**: the space bar types a space; the preview opens at the match and scrolls; rows
  show date and project; matched words are coloured; a replaced search is cancelled.

## Impact

- New: `internal/tui/{pane,style}.go`. Changed: the other files of `internal/tui`,
  `internal/search` (exports the query's terms; snippets without brackets, on request), `internal/cli/tui.go` (help text),
  `docs/USAGE.md`, `CHANGELOG.md`.
- `go.mod` names `charmbracelet/x/ansi`, already in the build, directly, in place of
  `go-runewidth`. No version change and no schema change.
