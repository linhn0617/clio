## Why

Finding an old conversation often means wanting to continue it. clio shows a shortened id
that `claude --resume` does not accept, so the user has to look up the full one.

Checked on Claude Code 2.1.358: `claude --resume <full id>` works from any folder, and
after the project folder is renamed; a shortened id does not work.

## What Changes

- **cli-surface**: `clio search` and `clio show` print the command that resumes a session.
- **tui**: `Ctrl-R` on Search and Browse quits and prints it.
- clio does not run the command itself.

## Impact

- New: `internal/sessions/resume.go`.
- Changed: `internal/cli/{search,show,tui}.go`, `internal/tui/{tui,search_view,browse_view}.go`,
  `docs/USAGE.md`, `README.md`, `README_zh-TW.md`, `CHANGELOG.md`.
- JSON output only gains fields. No schema change.
