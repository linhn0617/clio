## Why

Chinese is written without spaces, and search splits on spaces. A sentence typed the way
people ask was one term, which only a verbatim copy in the history matches, so most such
searches found nothing.

## What Changes

- **fts-search**: when neither the query as typed nor any one of its terms matches, its
  Chinese is split into three-character pieces and searched once more.

## Impact

- Changed: `internal/search`, docs, changelog. No schema change and no re-index.
- Every search that found something before gives the same results. Quoted phrases, `OR`
  queries and the TUI are unchanged.
