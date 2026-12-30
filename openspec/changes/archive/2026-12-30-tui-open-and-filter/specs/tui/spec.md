## ADDED Requirements

### Requirement: Browse reaches every session and filters by project

The Browse view SHALL list every top-level session of the chosen source. `/` SHALL start a
project filter that keeps the sessions whose project path contains every word typed,
ignoring letter case and leaving out the user's home directory. While it is typed, every
printable key SHALL be filter text. The selection SHALL stay on its session while that is
still listed. `Enter` SHALL keep the filter and `Esc` SHALL clear it.

#### Scenario: An old session

- **WHEN** more than 50 sessions are indexed
- **THEN** the oldest one SHALL be reachable on Browse

#### Scenario: Filter by project

- **WHEN** the user presses `/` and types part of a project's path
- **THEN** only sessions of projects that match SHALL be listed

### Requirement: Activity and Ask open the conversations they find

`Enter` on an Activity entry SHALL list the sessions behind it, each with its preview, and
`Enter` on an Ask result SHALL show that conversation around its first match, with the
question's search terms marked. `Esc` SHALL go back one step at a time, and SHALL quit only
when there is nothing to go back from. A conversation still loading when the user moves on
SHALL NOT be shown.

#### Scenario: From a file to a conversation

- **WHEN** the user presses `Enter` on a file on the Activity view
- **THEN** the sessions that touched it SHALL be listed, and the selected one previewed

#### Scenario: Back to the excerpts

- **WHEN** the user presses `Esc` in a conversation opened from Ask
- **THEN** the excerpts SHALL be shown again and the dashboard SHALL stay open

## MODIFIED Requirements

### Requirement: The TUI hands over the command that resumes a session

`Ctrl-R` SHALL quit the dashboard and print, on standard output, the command that resumes
the selected session, on every view. On an Activity entry that is not opened, which stands
for several sessions, it SHALL say how to pick one instead. When there is none, the dashboard
SHALL stay open and say so until the next key press; a failed lookup SHALL show its error.
The lookup SHALL NOT block the interface, and a key pressed before it answers cancels it.

#### Scenario: Resume the selection

- **WHEN** the user presses `Ctrl-R` on a session whose transcript exists
- **THEN** the dashboard SHALL exit and the command SHALL be printed

#### Scenario: Transcript deleted

- **WHEN** the user presses `Ctrl-R` on a session whose transcript has been deleted
- **THEN** the dashboard SHALL stay open and show that it cannot be resumed
