## ADDED Requirements

### Requirement: The TUI hands over the command that resumes a session

On the Search and Browse views, `Ctrl-R` SHALL quit the dashboard and print, on standard
output, the command that resumes the selected session. When there is none, the dashboard
SHALL stay open and say so until the next key press; a failed lookup SHALL show its error.
The lookup SHALL NOT block the interface, and a key pressed before it answers cancels it.

#### Scenario: Resume the selection

- **WHEN** the user presses `Ctrl-R` on a session whose transcript exists
- **THEN** the dashboard SHALL exit and the command SHALL be printed

#### Scenario: Transcript deleted

- **WHEN** the user presses `Ctrl-R` on a session whose transcript has been deleted
- **THEN** the dashboard SHALL stay open and show that it cannot be resumed
