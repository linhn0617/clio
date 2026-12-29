## ADDED Requirements

### Requirement: The TUI shows the match and lets the user read around it

The preview pane SHALL open with the selected hit on screen, and with the matched words
on screen when the hit is longer than the pane. Every detail pane SHALL scroll to its
first and last row from the keyboard without changing the selection or the query. Matched
words SHALL be marked in the result list and in the preview. Search, Browse and Ask rows
SHALL show the session's date and project. No rendered line SHALL be wider than the
terminal, in any locale, and without color the selected row and the active tab SHALL
still be recognizable.

#### Scenario: A hit after long messages

- **WHEN** the messages before the selected hit fill more than the pane
- **THEN** the hit SHALL be on screen without scrolling

#### Scenario: Read past the pane

- **WHEN** a preview is longer than the pane and the user presses `PgDn` repeatedly
- **THEN** its last row SHALL come on screen, and `PgUp` SHALL lead back to the first

### Requirement: Query input takes any text

On the Search and Ask views, every printable key, the space bar included, SHALL be added
to the query, and so SHALL text that arrives at once from an input method or a paste,
whatever word it spells. A search still running when the query changes SHALL be cancelled.

#### Scenario: A query of two words

- **WHEN** the user types `docker compose` on the Search view
- **THEN** the query SHALL be `docker compose`, with the space

#### Scenario: Text that names a key

- **WHEN** an input method commits the word `tab` at once on the Search view
- **THEN** the query SHALL be `tab` and the view SHALL not change
