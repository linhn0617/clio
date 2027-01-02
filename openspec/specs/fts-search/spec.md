# fts-search Specification

## Purpose
TBD - created by archiving change add-cli-and-mcp-foundation. Update Purpose after archive.
## Requirements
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

### Requirement: Relevance ranking favors dialogue and recency

The system SHALL rank results by bm25 adjusted with role weighting and a recency prior.

#### Scenario: Dialogue outranks log noise

- **WHEN** a query matches both a user/assistant discussion and a noisy log inside tool output
- **THEN** the system SHALL rank the user/assistant discussion higher

### Requirement: Result filters

The system SHALL support filtering by date range, project path, and role.

#### Scenario: Filtered search

- **WHEN** the user runs a search with `--since 7d --project <path> --role user`
- **THEN** the system SHALL restrict results to user messages from the last 7 days within that project

### Requirement: Tool output excluded by default

The system SHALL exclude tool output from search results unless explicitly requested.

#### Scenario: Default vs include-tool-output

- **WHEN** the user searches without `--include-tool-output`
- **THEN** the system SHALL return only user/assistant content; **WHEN** `--include-tool-output` is set, the system SHALL also include tool output in results

### Requirement: Operator-safe full-text queries

The system SHALL NOT interpret user search input as FTS5 query operators and SHALL
NOT raise an FTS syntax error from user input. (Double quotes still group multi-word
phrases; each term is matched as a literal phrase.)

#### Scenario: Query with FTS-special characters

- **WHEN** a user searches for `c++`, `"unclosed`, `foo OR`, or `(test`
- **THEN** the system SHALL return results (or an empty set) without an FTS5 syntax
  error, matching the input as literal text

#### Scenario: Query with no searchable terms

- **WHEN** a user searches for input that is non-empty but parses to zero terms
  (only quote characters, e.g. `"`, `""`, or ` "" `)
- **THEN** the system SHALL return an empty result set without raising a SQL error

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

- **WHEN** a short term is so common that listing its places costs more than reading
  messages, or is common and the newest messages alone have enough results, or has a character the index stores
  differently from how `LIKE` compares it (cased non-ASCII letters, U+FFFD to U+FFFF)
- **THEN** the system SHALL NOT look that term up, and the results SHALL be the same

#### Scenario: Short terms with filters

- **WHEN** an all-short query is narrowed by time, project, role, activity or source
- **THEN** the results SHALL be the same as from the substring scan with those filters; if
  a time, project or activity filter leaves only a small number of messages, the system
  SHALL read only those; and it SHALL NOT read the messages table to find which messages
  pass a filter

#### Scenario: Index not prepared for short terms yet

- **WHEN** an upgraded index has messages not yet prepared for short-term lookup, or the
  index is read-only and predates it
- **THEN** the results SHALL be the same, from the substring scan

#### Scenario: Preparing an upgraded index

- **WHEN** clio opens an index from an older version for writing
- **THEN** opening SHALL NOT wait for the existing messages to be prepared; `clio mcp` SHALL
  prepare them in the background in small steps; when it is not running, `clio index` SHALL
  prepare them all at once and other commands within a short time limit each

### Requirement: LIKE wildcard escaping

The system SHALL escape `%`, `_`, and `\` in user-supplied values used in `LIKE`
patterns (content terms and project-path prefix) and use `ESCAPE '\'`.

#### Scenario: Project prefix containing an underscore

- **WHEN** a user filters by project prefix `/x/a_b`
- **THEN** the system SHALL match only paths beginning with the literal `/x/a_b`, not
  `/x/axb`

### Requirement: Search is source-scoped

Full-text search SHALL filter by source, defaulting to `claude-code` and including other
sources only when explicitly requested. Each result SHALL carry its source.

#### Scenario: Search defaults to Claude Code

- **WHEN** a search runs without a source filter and Codex sessions are indexed
- **THEN** only `claude-code` matches SHALL be returned

#### Scenario: Codex matches are opted in

- **WHEN** a search runs with the source filter set to `codex`
- **THEN** only `codex` matches SHALL be returned, each carrying `source` `codex`

### Requirement: Full reindex optimizes the FTS index

The system SHALL run the FTS5 `optimize` command on `messages_fts` after a successful
`clio index --full` (including any `--purge-missing` deletion in the same run), printing
`optimizing fts index…` before and `fts optimized` after. A failed optimize SHALL be logged as
a warning and SHALL NOT fail the command, since the index content is already correct.
Incremental `clio index` SHALL NOT run it.

#### Scenario: Full reindex merges FTS segments

- **WHEN** `clio index --full` completes after earlier full reindexes left unmerged segments
- **THEN** the output SHALL include `fts optimized` and `messages_fts_data` SHALL hold fewer
  rows than before

#### Scenario: Incremental index does not optimize

- **WHEN** `clio index` runs without `--full`
- **THEN** no optimize SHALL run and no `fts` line SHALL be printed

### Requirement: Chinese sentences are split when nothing else matches

The system SHALL split the unquoted Chinese of a query without `OR`, search for any of the
pieces, and mark the results as partial matches, when no message matches the query as typed
and none holds any one of its terms. Chinese SHALL be cut where it meets another
script or punctuation, and a run longer than three characters SHALL be replaced by its
overlapping three-character pieces. Messages matching more pieces SHALL come first.

#### Scenario: Unspaced Chinese sentence

- **WHEN** a user searches `上次連線池耗盡怎麼處理` and no message contains that text
- **THEN** the system SHALL return messages containing pieces of it, such as `連線池`,
  marked as partial matches

#### Scenario: Something matches without splitting

- **WHEN** a message contains the query as typed, or one of its terms
- **THEN** the results SHALL be the same as without splitting

#### Scenario: Quoted Chinese

- **WHEN** the Chinese text is in double quotes
- **THEN** the system SHALL NOT split it
