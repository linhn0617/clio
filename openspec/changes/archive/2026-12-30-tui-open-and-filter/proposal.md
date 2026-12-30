## Why

Browse listed only the latest 50 sessions and could not be narrowed to a project. Activity
and Ask found conversations but could neither open nor resume them.

## What Changes

- **tui**: Browse lists every session and filters by project; Activity and Ask open the
  conversations they find, and `Ctrl-R` resumes from them; `Esc` goes back before it quits.

## Impact

- Changed: `internal/tui`, `internal/ask` (exports a question's search terms),
  `internal/cli/tui.go` (help text), `docs/USAGE.md`, `CHANGELOG.md`.
- No new dependency and no schema change.
