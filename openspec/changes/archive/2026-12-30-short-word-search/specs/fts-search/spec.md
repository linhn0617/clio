## MODIFIED Requirements

### Requirement: Full-text search with trigram tokenizer

The system SHALL provide full-text search over indexed messages using an FTS5
trigram tokenizer for query terms of 3+ runes. Queries whose terms are all shorter
than 3 runes are looked up as described in "Hybrid short/long term search".

#### Scenario: CJK trigram match (3+ runes)

- **WHEN** the user searches for a 3+ rune CJK query such as `資料驗`
- **THEN** the system SHALL return messages containing it as a sub-sequence (e.g.
  `資料驗證流程`), because the trigram tokenizer matches 3-gram sub-sequences

#### Scenario: Short CJK query

- **WHEN** the user searches for a 2-rune CJK query such as `驗證`
- **THEN** the system SHALL still return messages containing `資料驗證流程`, wherever in
  the message it is (see "Hybrid short/long term search")

#### Scenario: Code identifier match

- **WHEN** the user searches for a camelCase or snake_case identifier
- **THEN** the system SHALL match occurrences inside code blocks and tool output

### Requirement: Hybrid short/long term search

The system SHALL use the FTS index for terms of 3+ runes and apply shorter terms as
filters over the FTS-narrowed rows, rather than degrading the whole query to a full
table scan when any term is short.

#### Scenario: Mixed-length multi-term query

- **WHEN** a user searches `auth ui` (one long term, one 2-rune term)
- **THEN** the system SHALL match messages containing both terms using the FTS index
  for `auth` and a filter for `ui`, without a full scan of `messages.content`

#### Scenario: All-short query

- **WHEN** every term is shorter than 3 runes
- **THEN** the system SHALL return exactly the messages an escaped substring scan would,
  newest first, and SHALL look a rare enough term up in the index to read only
  messages that can contain it

#### Scenario: Short term not worth or not safe to look up

- **WHEN** a short term is so common that listing its places costs more than the scan, or
  has a character the index stores differently from how `LIKE` compares it (cased
  non-ASCII letters, U+FFFD to U+FFFF), or the search is narrowed by time, project, role,
  activity or one non-default source
- **THEN** the system SHALL NOT look that term up, and the results SHALL be the same

#### Scenario: Index not prepared for short terms yet

- **WHEN** an upgraded index has messages not yet prepared for short-term lookup, or the
  index is read-only and predates it
- **THEN** the results SHALL be the same, from the substring scan

#### Scenario: Preparing an upgraded index

- **WHEN** clio opens an index from an older version for writing
- **THEN** opening SHALL NOT wait for the existing messages to be prepared; `clio mcp` SHALL
  prepare them in the background in small steps; when it is not running, `clio index` SHALL
  prepare them all at once and other commands within a short time limit each
