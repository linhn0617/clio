## ADDED Requirements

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
