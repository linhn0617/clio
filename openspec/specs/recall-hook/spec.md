# recall-hook Specification

## Purpose
TBD - created by archiving change 2026-06-13-ambient-recall-hook. Update Purpose after archive.
## Requirements
### Requirement: Project-scoped recall digest

`clio recall` SHALL print a concise, read-only digest of recent activity for the
current project, determined from the working directory (or a `--project`
override). The project SHALL match sessions whose project path equals it or lies
beneath it (a `/` boundary: `/x/foo` SHALL NOT match `/x/foo-bar`). When run by the
SessionStart hook, the payload's `session_id` names the session being opened; that
session and its subagent sessions SHALL be excluded from every section (the
excerpt, recent sessions, files, and commands), so a `resume` or `compact` never
recalls the current session as the previous one. A manual run (no payload)
excludes nothing. The digest SHALL open with a "last session left off" section: a bounded
excerpt (default 600 runes, `--tail-runes` to tune, `0` to omit) of the final
non-blank assistant *text* message of the session shown first under "Recent
sessions", or — when that since-bounded list is empty — of the project's newest
session regardless of `--since` (same page size and filters, so the
fallback lists the same rows; a promoted orphan subagent counts). The header SHALL carry that message's
timestamp (the session's end time when the message row is undated) and the
session's id prefix. Assistant turns that are tool-use only or blank SHALL be
skipped when locating it, and the section SHALL be omitted when no such message
exists. When the indexed text of that message contains a terminal control code, as
defined for the compaction quotes, or suggests that redaction took one for a value, the
excerpt SHALL be replaced by a one-line notice. The latter means a `[REDACTED:…]` marker
directly followed by an ASCII letter or digit or one of `@ # $ % ^ + ~`, also when any
number of `?` and `!` stand in between, or a `[REDACTED:secret]` marker followed by spaces
or tabs and then a quotation mark (`"` or `'`). Other characters after a marker, and `?` or
`!` not followed by one of those, SHALL NOT count. A project idle longer than the activity window therefore still opens
with where it left off, even when the other sections are empty. The digest SHALL then include the project's most recent sessions
(title, date, turn count), the files it recently touched — limited to paths under
the project root (same `/` boundary), the per-section limit applying after that
filter — and the commands it recently ran. The whole digest SHALL stay within
9,500 characters (counted as Unicode code points), below Claude Code's
10,000-character hook-output limit; when longer it SHALL shrink in this order,
stopping as soon as it fits: drop the commands section, drop the files section,
keep only the first recent session, cut the excerpt to 200 characters; a digest
still too long SHALL be cut and end with `…`. It SHALL open the index read-only (no ingest, no write-lock
contention with a running MCP server), print nothing when the project has no
indexed history (other than the compaction quotes, a separate requirement), and exit 0 with empty output on any error so it can never break
session startup.

#### Scenario: Digest for a project with history

- **WHEN** `clio recall` runs in a directory under an indexed project
- **THEN** it SHALL print that project's recent sessions, touched files, and
  commands

#### Scenario: Last session excerpt

- **WHEN** the session listed first under "Recent sessions" ends with an
  assistant text message longer than the excerpt bound
- **THEN** the digest SHALL open with that message truncated at the bound on a
  rune boundary, prefixed by the message's timestamp and the session's id prefix

#### Scenario: Project idle longer than the activity window

- **WHEN** the project's newest session ended before the `--since` cutoff
- **THEN** the digest SHALL still open with that session's excerpt while the
  recent sessions / files / commands sections are empty

#### Scenario: Excerpt matches the first listed session

- **WHEN** the since-bounded listing promotes a subagent child (its parent is
  outside the window) above an older top-level session
- **THEN** the excerpt SHALL come from that promoted child, the same session
  printed first under "Recent sessions"

#### Scenario: Last turn was tool-use only

- **WHEN** the most recent session's final assistant turn carries only a tool
  call and its preceding assistant turn carries text
- **THEN** the excerpt SHALL come from the preceding text turn

#### Scenario: Control codes in the closing message

- **WHEN** the message the excerpt would come from contains a terminal control code
- **THEN** the section SHALL keep its header and print
  `(not shown: may contain a secret)` instead of any of the text

#### Scenario: Text joined to a redaction marker in the closing message

- **WHEN** that message is indexed as `[REDACTED:secret]hunter2`
- **THEN** the same notice SHALL replace the text
- **WHEN** it is indexed as `Is it [REDACTED:github-token]?`
- **THEN** the text SHALL be shown

#### Scenario: No assistant text

- **WHEN** the most recent session has no assistant text message at all
- **THEN** the "last session left off" section SHALL be omitted and the rest of
  the digest SHALL print unchanged

#### Scenario: Current session is excluded

- **WHEN** the SessionStart hook runs `clio recall` on `resume` with a payload whose
  `session_id` is an already-indexed session of the project
- **THEN** that session and its subagents SHALL NOT appear in any section, and the
  excerpt SHALL come from the newest other session

#### Scenario: Project path boundary

- **WHEN** `clio recall` runs for `/x/foo` and sessions exist under `/x/foo`,
  `/x/foo/sub`, and `/x/foo-bar`
- **THEN** the digest SHALL include the first two and SHALL NOT include `/x/foo-bar`

#### Scenario: Touched files stay inside the project

- **WHEN** the project's sessions touched files under the project root and, more
  often, files elsewhere (a scratchpad, another repository)
- **THEN** "Recently touched files" SHALL list only the in-project files, up to the
  section limit

#### Scenario: Output stays under the hook limit

- **WHEN** the full digest would exceed 9,500 characters (for example very long
  touched paths or a huge `--tail-runes`)
- **THEN** the printed digest SHALL be at most 9,500 characters, having dropped
  sections in the stated order

#### Scenario: No history is silent

- **WHEN** `clio recall` runs for a project with no indexed sessions and the payload's
  `source` is not `compact`
- **THEN** it SHALL print nothing and exit 0

#### Scenario: Errors never break startup

- **WHEN** the index is missing or unreadable and the payload's `source` is not
  `compact`
- **THEN** `clio recall` SHALL exit 0 with empty output

### Requirement: Opt-in SessionStart hook installation

`clio install-hook` SHALL register a Claude Code SessionStart hook (in
`~/.claude/settings.json`) that runs `clio recall` with matcher
`startup|resume|clear|compact` (not `fork`, whose session already carries its
parent's context) and a 10-second timeout, and — unless `--no-file-context` is
given — a PreToolUse hook with matcher `Read|Bash` and a 10-second timeout that runs
`clio file-history --hook`; `clio uninstall-hook` SHALL remove both. Installation SHALL
be atomic (leaving the original config intact on failure), SHALL preserve any
existing hooks in either event (including foreign hooks that share a group with
clio's), and SHALL be idempotent per hook (re-running adds a missing hook
without duplicating a present one). A recall entry in a group without a matcher
(the shape older clio versions wrote) SHALL be upgraded in place to the matcher and
timeout above rather than duplicated; when that group also holds foreign hooks, the
clio entry SHALL move to its own matched group and the foreign hooks SHALL stay
where they were. A recall entry the user placed under a different matcher SHALL be
left unchanged. A file-history entry counts as installed when it sits in a group whose
matcher covers both `Read` and `Bash`, where a matcher "covers" a tool per Claude Code's
matcher rules: an absent, empty or `*` matcher matches every tool; a matcher made only of
letters, digits, `_`, `-`, spaces, `,` and `|` is a list of exact tool names (items separated
by `|` or `,`, surrounding whitespace ignored); any other matcher is a regular expression
tested unanchored against the tool name (an uncompilable pattern, or a non-string matcher,
covers nothing). An entry an older clio wrote under matcher `Read` (an exact list holding only
`Read`) SHALL be upgraded: a group holding only clio's entry is retargeted in place to
`Read|Bash` (position and other fields kept, current command applied), while from a group
shared with foreign hooks clio's entry SHALL move to its own `Read|Bash` group and the
foreign hooks SHALL stay under `Read`. A clio entry under any other matcher (for example
`Read|Edit`, `Bash`, `^Read$`, `Edit`) is the user's placement: it SHALL be left unchanged,
no second group SHALL be added, and `install-hook` SHALL print a warning naming the matcher
and saying it does not cover both Read and Bash. With no clio file-history entry at all, a
`Read|Bash` group SHALL be added. Within one install, duplicate clio file-history entries in
groups covering both tools SHALL be reduced to the first one met (groups left empty are
removed, foreign hooks stay). `install-hook` SHALL describe what it actually changed:
registered, upgraded (only when a matcher was retargeted or an entry moved out of a shared
`Read` group), collapsed N duplicates, or "nothing to add" only when the file was not
modified. It is opt-in and SHALL
NOT be performed by `install-mcp`. clio's hook entries SHALL be recognised by
their exact command shape (`<…/clio> recall`, `<…/clio> file-history --hook`)
regardless of the binary's absolute path and of the group's matcher, so removal
handles both the old and the new shape. The binary path SHALL be shell-quoted in the
command when it contains whitespace or a shell metacharacter (POSIX single quotes; a
plain path stays unquoted, so existing installs are unchanged), and the recognisers
SHALL accept the first word either bare or single/double-quoted. An entry an older
clio wrote with an unquoted absolute path containing whitespace (which the shell
splits, so it never ran) SHALL also be recognised: `install-hook` SHALL rewrite it in
place to the quoted command and `uninstall-hook` SHALL remove it. Any entry upgraded
in place SHALL get the current binary path.

#### Scenario: Fresh install uses Read|Bash

- **WHEN** a user runs `clio install-hook` on a config with no clio hooks
- **THEN** the file-history entry SHALL sit in a PreToolUse group with matcher `Read|Bash`

#### Scenario: Read group upgraded in place

- **WHEN** the settings hold clio's file-history entry alone in a PreToolUse group with
  matcher `Read` (or ` Read `) and the user runs `clio install-hook`
- **THEN** that group's matcher SHALL become `Read|Bash` at the same position with its other
  fields kept, no second group SHALL be added, and the command SHALL report the upgrade

#### Scenario: Matcher covering both tools counts as installed

- **WHEN** clio's entry sits in a group with matcher `Bash|Read`, `Read, Bash`, `*`, or no matcher
- **THEN** `clio install-hook` SHALL add no second group, print no warning and report no upgrade

#### Scenario: Matcher covering only one tool is left alone with a warning

- **WHEN** clio's entry sits in a group with matcher `Read|Edit`, `Bash`, `^Read$`, `Rea.`,
  `Rea` or `Edit`
- **THEN** `clio install-hook` SHALL change nothing, add no group, and warn that the matcher
  does not cover both Read and Bash

#### Scenario: Duplicate entries collapse

- **WHEN** two `Read|Bash` groups each hold a clio file-history entry
- **THEN** after `clio install-hook` exactly one clio entry SHALL remain

#### Scenario: Leftover Read entry beside an existing Read|Bash entry

- **WHEN** a `Read|Bash` group holds clio and a `Read` group shared with a foreign hook also
  holds a clio entry
- **THEN** the leftover entry SHALL be removed, the foreign hook SHALL stay under `Read`, and
  the command SHALL report one collapsed duplicate and no upgrade

#### Scenario: Read group shared with a foreign hook

- **WHEN** a `Read` group holds a foreign hook and clio's entry
- **THEN** after `clio install-hook` the foreign hook SHALL remain alone under `Read` and
  clio's entry SHALL sit alone under a `Read|Bash` group

#### Scenario: Install preserves existing hooks

- **WHEN** a user runs `clio install-hook` with other SessionStart or PreToolUse
  hooks present
- **THEN** clio's two hooks SHALL be added and the existing hooks SHALL remain

#### Scenario: Recall hook skips forked sessions and has a timeout

- **WHEN** `clio install-hook` registers the recall hook
- **THEN** its group SHALL carry matcher `startup|resume|clear|compact` and its entry
  a 10-second timeout

#### Scenario: Re-install after an older clio installed only the recall hook

- **WHEN** the settings already hold clio's SessionStart recall hook in a group
  without a matcher, and no PreToolUse file-history hook
- **THEN** `clio install-hook` SHALL add the PreToolUse hook and upgrade the recall
  entry in place to the matcher and timeout, leaving exactly one recall entry

#### Scenario: Executable path containing a space

- **WHEN** the clio binary lives at `/Users/me/My Tools/clio` and a user runs
  `clio install-hook` twice, then `clio uninstall-hook`
- **THEN** the hook commands SHALL be `'/Users/me/My Tools/clio' recall` and
  `'/Users/me/My Tools/clio' file-history --hook`, the second run SHALL add no
  duplicate, and uninstall SHALL remove both

#### Scenario: Opting out of file context

- **WHEN** a user runs `clio install-hook --no-file-context`
- **THEN** only the SessionStart recall hook SHALL be registered, and a file-history
  hook left by an earlier install SHALL be removed

#### Scenario: Uninstall removes only clio's hooks

- **WHEN** a user runs `clio uninstall-hook`
- **THEN** only clio's SessionStart recall hook (with or without a matcher) and
  PreToolUse file-history hook SHALL be removed, leaving other hooks intact

### Requirement: The user's own messages after a compaction

When the SessionStart payload's `source` is `compact`, `clio recall` SHALL print,
before the digest, messages the user typed in the conversation being opened, quoted
verbatim (whitespace collapsed) from the file at `transcript_path`: the first one, then
up to 8 of the latest, oldest first. Prompts queued by the user while Claude was working
SHALL count. It SHALL NOT quote slash commands, bash-mode input, command output,
interrupt markers, tool results, meta or injected text, subagent transcripts or messages
relayed from agents, task notifications, or compaction summaries. Each message SHALL pass
through the ingest parser's redaction and stripping once, as it was typed, and nothing
SHALL be removed from the result.

A message that contains a terminal control code, as typed or after the ingest parser,
SHALL NOT be quoted at all. A control code is a C0 character other than newline and tab
(a carriage return counts unless a newline follows it), DEL, a C1 character, or one of
these spelled-out forms, in any letter case unless noted:

- `\u001b`, `\U0000001b`, `\x1b`, `\u{1b}` or `\x{1b}` (any number of leading zeros in
  braces), and the same forms of the other control characters except tab and newline;
- octal `\000` to `\037` except `\011` and `\012`; `\33` at the end or before anything but
  an octal digit; `\177`; `\200` to `\237`, except that `\200` to `\207` before another
  digit SHALL NOT count, since `\2024` reads as a year;
- `\e` at the end or before anything but a letter;
- `^[[` and a letter, with or without parameters (`^[[31m`, `^[[38:5:196m`), where a colon
  SHALL NOT come first, so that `^[[:alpha:]]` does not count; and `^[(B`, capital B only.

Other spellings SHALL NOT count, among them the one-letter escapes `\n`, `\t`, `\r`, `\b`,
`\f`, `\a` and `\v`, `\e` before a letter, `\0` outside the forms above, and `^G`: they also
begin ordinary paths, names and patterns.

A message whose text exceeds 1 MB (1,048,576 bytes) SHALL NOT be quoted either, nor
passed through the parser. The section SHALL say how many of the messages it went through
were left out for either reason; when the first request is one of them, its place SHALL
read `(not shown)` and the next message SHALL NOT be labelled as the first request.

These rules cover the control characters themselves in full, and spelled-out ones only in
the forms listed. A secret that the ingest redaction rules do not recognize in the first
place, such as a token with a letter joined to its front, is outside this requirement: it
SHALL appear as `clio search` shows it.

Messages with the same content SHALL be listed once: the latest of them, or the first
request when it is one of them.

A first quote longer than 700
characters, or a later one longer than 300, SHALL be cut and marked `… [truncated]`.
The section SHALL be at most 3,000 characters, SHALL fit the room the digest leaves
under 9,500 without shrinking the digest, and SHALL be left out when that room is less
than 1,200 characters. It SHALL say when earlier messages are left
out, or when no later message fits. It SHALL name the session's id prefix, and give each indexed message its `seq`.
When the transcript cannot be read within 3 seconds or holds no such message, the
section SHALL be left out and the output SHALL be the digest alone. For any other
`source` the output SHALL be the digest alone.

#### Scenario: Compaction quotes the conversation

- **WHEN** the payload says `source: compact` and names a transcript holding a task and
  later instructions
- **THEN** the output SHALL open with the task and the instructions, followed by the
  unchanged digest

#### Scenario: Other starts are unchanged

- **WHEN** `source` is `startup`, `resume`, `clear`, `fork` or absent
- **THEN** no quotes SHALL be printed

#### Scenario: Text the user did not type

- **WHEN** the transcript holds tool results, agent messages, slash commands and a
  compaction summary
- **THEN** none of them SHALL be quoted

#### Scenario: Index behind the transcript

- **WHEN** a message is not indexed yet
- **THEN** it SHALL be quoted without a `seq`

#### Scenario: Control sequences around a secret

- **WHEN** a message holds a token split by a control sequence, a token right after a
  control character, or a private block whose closing tag follows an unterminated
  control sequence
- **THEN** no part of the message SHALL be quoted, and the section SHALL say that one
  message was not shown

#### Scenario: Control codes spelled out

- **WHEN** a message holds JSON with `\u001b[31m` right before a token
- **THEN** no part of the message SHALL be quoted

#### Scenario: Text that resembles a control code

- **WHEN** a message holds `^[[:alpha:]]`, `D:\apps`, `\examples` or `\2024`, and no
  control code
- **THEN** it SHALL be quoted

#### Scenario: Oversized message

- **WHEN** the text of one message exceeds 1 MB
- **THEN** no part of it SHALL be quoted, it SHALL be counted among the messages not
  shown, and the other messages SHALL be quoted as usual

#### Scenario: Little room left

- **WHEN** the digest leaves fewer than 1,200 characters under 9,500
- **THEN** no quotes SHALL be printed and the digest SHALL be unchanged

#### Scenario: First request left out

- **WHEN** the first message contains a control code and the second does not
- **THEN** "First request" SHALL read `(not shown)` and the second message SHALL be
  listed under the later messages

#### Scenario: Missing transcript

- **WHEN** `transcript_path` is missing or unreadable
- **THEN** the digest SHALL print as it would otherwise and the exit status SHALL be 0

