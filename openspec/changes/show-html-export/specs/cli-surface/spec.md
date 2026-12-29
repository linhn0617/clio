## ADDED Requirements

### Requirement: show exports a conversation as one HTML file

`clio show <id> --format html` SHALL write one complete HTML document. The
document SHALL contain no script and SHALL NOT refer to any resource outside itself, and
SHALL carry a Content-Security-Policy that forbids both. Every indexed string in it
(titles, project, roles, subagent types, message content) SHALL be escaped, so that none
becomes markup, and SHALL be redacted again with the rules every format shares; the page
makes no promise beyond them. An indexed string that holds a terminal control character
SHALL NOT be shown, in whole or in part: a message SHALL be replaced by a notice, a title or type
by a placeholder or nothing. A CRLF counts as a line ending, and the half character left by
a cut to a byte length is dropped, not taken for a control code. Where ingest cut a title
or a tool summary to a length, the unfinished word at the cut SHALL be left out; where it
cut a long message, the line on each side of the cut. The project SHALL be given by its
folder name, `~` for a home folder in a known layout (`Users`, `home`, `homes`,
`Documents and Settings`, `/root`) or the author's own, and nothing when the path was not
recorded in the transcript or when the name holds the account name of the machine that
exports (compared with every character that is not a letter or digit read as a dash), never by its path, and the resume command SHALL be left out. `--no-tool-output`,
`--include-subagents` and `--limit` SHALL apply as in markdown, and the document SHALL say
when they left something out. The other formats SHALL be unaffected.

#### Scenario: Markup in a message stays text

- **WHEN** a message, title, role or subagent type contains `<script>`, an `onerror`
  attribute, a comment or a closing tag of the page's own elements
- **THEN** the page SHALL show it as text, and SHALL hold no element or attribute that is
  not clio's own

#### Scenario: A secret the index still holds

- **WHEN** the stored text holds a recognisable secret, because it was indexed under older
  rules
- **THEN** the page SHALL show the redaction marker in its place

#### Scenario: A control code beside a secret

- **WHEN** a message holds a control code before, inside or after a secret
- **THEN** the page SHALL show a notice in place of that message and no part of its text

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

### Requirement: show writes to a file

`clio show --output <file>` (`-o`) SHALL write the output of any format to that file
instead of stdout, as the bytes clio produced. The file SHALL be replaced only after the
whole output was built, so that an invalid session id or format, or a failure while reading
the index, leaves an existing file as it was. On macOS and Linux the file SHALL be readable
only by its owner.

#### Scenario: A page saved from any shell

- **WHEN** the user runs `clio show <id> --format html --output chat.html`
- **THEN** `chat.html` SHALL hold the page in UTF-8 and stdout SHALL be empty

#### Scenario: A failed export keeps the old file

- **WHEN** `--output` names an existing file and the session id matches nothing
- **THEN** the file SHALL be unchanged
