## Why

Most Chinese words have two characters. The trigram index needs three, so searching for one
read every message: about 10 seconds on an index of 370,000 messages.

## What Changes

- **fts-search**: words of one or two characters are looked up as the start of the index's
  trigrams, plus a small table of each message's last two characters, where no trigram
  starts. The results are the same as before. Words too common for that to be faster, and
  searches narrowed by a filter, still read messages.
- **documentation**: the description of 1–2 character searches follows.

## Impact

- Changed: `internal/search`, `internal/db` (migration 0021, `FillTails`), `internal/cli`
  (`mcp`, `index` and read commands fill the table for existing messages), docs, changelog.
- About 7.5 MB more on an index of 6.6 GB. No new dependency.
- `clio ask` is unchanged: it ranks every message a short word is in, so it has to read them.
