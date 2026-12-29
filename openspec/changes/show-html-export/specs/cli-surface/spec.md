## ADDED Requirements

### Requirement: show exports a conversation as one HTML file

`clio show <id> --format html` SHALL write one complete HTML document to stdout. The
document SHALL contain no script and SHALL NOT refer to any resource outside itself, and
SHALL carry a Content-Security-Policy that forbids both. Every indexed string in it
(titles, project, roles, subagent types, message content) SHALL be escaped, so that none
becomes markup, and SHALL have its terminal control sequences removed and then be redacted
again. The project SHALL be given by its folder name (`~` for the home folder), never
by its path, and the resume command SHALL be left out. `--no-tool-output`,
`--include-subagents` and `--limit` SHALL apply as in markdown, and the document SHALL say
when they left something out. The other formats SHALL be unaffected.

#### Scenario: Markup in a message stays text

- **WHEN** a message, title, role or subagent type contains `<script>`, an `onerror`
  attribute, a comment or a closing tag of the page's own elements
- **THEN** the page SHALL show it as text, and SHALL hold no element or attribute that is
  not clio's own

#### Scenario: A secret the index still holds

- **WHEN** the stored text holds a recognisable secret, because it was indexed under older
  rules or because control codes split it
- **THEN** the page SHALL show the redaction marker in its place

#### Scenario: Tool output is left out

- **WHEN** the user adds `--no-tool-output`
- **THEN** the page SHALL hold no tool call, tool result or thinking, and SHALL say so

#### Scenario: Subagents

- **WHEN** the session has subagents
- **THEN** the page SHALL number and list them oldest first, SHALL include their
  transcripts only with `--include-subagents`, and otherwise SHALL say that they are not in
  the file

#### Scenario: The author is warned before sharing

- **WHEN** a page is written
- **THEN** the page and stderr SHALL both say that not every secret is recognised and that
  the page should be read before it is shared
