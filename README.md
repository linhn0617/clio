# clio

Local full-text search over your Claude Code conversation history, for you in the terminal and for Claude over MCP. Results are excerpts from the conversations themselves, with the session they came from. clio calls no LLM and keeps its index on your machine.

**Claude Code deletes transcripts after 30 days by default. What clio has indexed stays searchable.** [How that works, and how to remove it](#when-claude-code-deletes-old-transcripts)

See [how it compares with similar tools](#how-clio-compares-with-similar-tools).

English | [繁體中文](./README_zh-TW.md)

[![Listed on mcpservers.org](https://mcpservers.org/badge.svg)](https://mcpservers.org/servers/linhn0617/clio)
[![clio MCP server](https://glama.ai/mcp/servers/linhn0617/clio/badges/score.svg)](https://glama.ai/mcp/servers/linhn0617/clio)
[![Go Reference](https://pkg.go.dev/badge/github.com/linhn0617/clio.svg)](https://pkg.go.dev/github.com/linhn0617/clio)
[![codecov](https://codecov.io/gh/linhn0617/clio/branch/main/graph/badge.svg)](https://app.codecov.io/gh/linhn0617/clio)

![clio indexing three sessions, then search, ask and list in a terminal](./docs/demo/demo.gif)

clio indexes Claude Code's session files (`~/.claude/projects/*.jsonl`) into a local SQLite + FTS5 database and exposes them through two interfaces:

- **CLI** — `clio search` / `clio ask` / `clio list` / `clio show` to search, answer questions over, and read past conversations across all projects, `clio usage` for token usage by session/project/model, or `clio tui` for an interactive dashboard
- **MCP server** — lets Claude Code query its own history in-session ("what did we discuss last week?", "how did we fix that bug?")

It is local-first, read-only against your `.claude` data, and never writes to your original session files.

It can also index OpenAI Codex CLI (`~/.codex/sessions/`) and Google Antigravity CLI (`agy`) history. Both are opt-in for display: they appear in results only when you pass `--source`. Indexing is automatic: when the directory exists, clio indexes it the next time it indexes (`clio index`, a search, or a running `clio mcp`), with or without `--source`. For `agy`, clio reads `~/.gemini/antigravity-cli/brain/*/.system_generated/logs/transcript_full.jsonl` and `~/.gemini/antigravity-cli/conversation_summaries.db` (with its `-wal` file), and writes to neither; it reads a temporary copy of the database that it keeps in its own data directory. See [what is and is not covered](./docs/USAGE.md#antigravity-cli-agy).

📖 **Full usage guide (bilingual):** [docs/USAGE.md](./docs/USAGE.md)

## Why not just `grep`?

You *could* `grep ~/.claude/projects/*.jsonl` — but that's exactly what clio is built to do well:

- **Memory across sessions.** A fresh Claude Code session can't see past ones. clio gives Claude (and you) a searchable index of every conversation across every project — not just whatever's open now.
- **Ranked by relevance.** Most queries are ordered by relevance (BM25) and recency, so the conversation you meant rises to the top — instead of every line that merely contains the word, in file order. (Very short queries — 1–2 characters, e.g. some CJK words — fall back to a recency-ordered substring scan.)
- **Signal, not noise.** Tool output (file dumps, command logs) is excluded by default and snippets are trimmed, so you — and Claude's context window — get the relevant lines, not megabytes of JSONL.
- **The right session, exactly.** Sessions resolve by id or unambiguous prefix, so you open the one you meant — not whichever file happened to contain the string.

## How clio compares with similar tools

Several tools let you and your coding agent look back at past sessions. claude-mem and engram mainly search notes written from those sessions. clio, agentsview, cass and claude-history search the conversations themselves, and they have a lot in common: each does keyword search on your machine without downloading a model, and each lets an agent search and then open the messages around a hit.

The main thing clio lacks is semantic search, which agentsview, cass, claude-history and claude-mem offer: a clio query has to share wording with what was written. clio, agentsview, cass and claude-history also differ in how an agent reaches them. clio has an MCP server that `clio install-mcp` registers with Claude Code. agentsview has an [MCP server](https://agentsview.io/docs/mcp/) too. cass has a CLI and an [MCP server](https://github.com/Dicklesworthstone/coding_agent_session_search/blob/main/docs/SEARCH_SERVICE.md#mcp-integration). claude-history has a skill that runs its CLI.

| Tool | What it searches | How | Agents covered | Interfaces |
|------|------------------|-----|----------------|------------|
| **clio** | User and assistant messages; tool calls, tool output and thinking on request ([details](#what-clio-indexes)) | Keywords | Claude Code; Codex CLI and Antigravity CLI with `--source` | MCP, CLI, TUI |
| [agentsview](https://github.com/kenn-io/agentsview) | Session history from many agents | Keywords; semantic if you turn it on | More than 50, including Claude Code and Codex | Web UI, desktop app, CLI, MCP |
| [claude-mem](https://github.com/thedotmack/claude-mem) | Observations and session summaries written by a second LLM agent, plus your prompts; raw tool data if enabled | Keywords and semantic | Claude Code, Codex, Cursor, OpenCode and others | MCP, CLI, web viewer, HTTP API |
| [cass](https://github.com/Dicklesworthstone/coding_agent_session_search) | Session history from many agents | Keywords; semantic once a model is installed | Many, including Claude Code, Codex, Gemini CLI and Cursor | CLI, TUI, MCP |
| [engram](https://github.com/Gentleman-Programming/engram) | Memories your agent saves, plus learnings captured from subagent reports; saved prompts through a separate search | Keywords | Claude Code, Codex, OpenCode, Gemini CLI and other MCP clients | MCP, CLI, TUI, HTTP API |
| [claude-history](https://github.com/raine/claude-history) | User and assistant messages and tool results; an agent searching within one conversation can also match tool calls and thinking | Keywords and semantic | Claude Code, Codex, Pi, Oh My Pi | CLI, TUI |

The others also offer things clio does not, for example:

- **agentsview**: a web UI and desktop app with cost and activity dashboards, many more agents, HTML export, and optional sync to PostgreSQL or ClickHouse.
- **claude-mem**: notes condensed by an LLM and loaded into new sessions, a web viewer, and optional cloud sync.
- **cass**: many more agents, and search across several machines.
- **engram**: decisions the agent records on purpose, shareable through Git or an optional cloud.
- **claude-history**: forking a conversation, and resuming one directly from its TUI (clio prints the command for you to paste).

Entries about other projects come from their READMEs, docs and source code as of December 2026; check there for current behaviour.

## Getting started

**1. Install the binary**

**Prebuilt (recommended)** — download the asset for your platform from the [latest release](https://github.com/linhn0617/clio/releases/latest) (current: [**v0.26.1**](https://github.com/linhn0617/clio/releases/tag/v0.26.1); macOS/Linux `amd64`+`arm64`, Windows `amd64`), verify it against `SHASUMS256.txt`, then rename it to `clio` (`clio.exe` on Windows) and put it on your `PATH`; the commands below all call it `clio`:

```
# macOS (Apple silicon; Intel: clio-darwin-amd64)
sudo mkdir -p /usr/local/bin && sudo install -m 755 clio-darwin-arm64 /usr/local/bin/clio
# Linux (ARM: clio-linux-arm64)
sudo mkdir -p /usr/local/bin && sudo install -m 755 clio-linux-amd64 /usr/local/bin/clio
```

On Windows, rename `clio-windows-amd64.exe` to `clio.exe` and move it into a folder on your `PATH`.

If you installed clio's hooks earlier from the file under its downloaded name, run `clio setup` (or `clio install-hook`) again after renaming it: v0.25.0 and later point the existing hooks at the new location.

The binaries are not
code-signed: on macOS the first run may be blocked by Gatekeeper — allow it under
System Settings → Privacy & Security, or clear the quarantine flag with
`xattr -d com.apple.quarantine <path-to-clio>`.

**Or with Homebrew** (macOS and Linux):

```
brew install linhn0617/tap/clio
```

Recent Homebrew versions refuse formulae from a tap you have not trusted; if it says so, run `brew trust linhn0617/tap` and install again.

**Or with `go install`:**

```
go install github.com/linhn0617/clio/cmd/clio@v0.26.1   # or @latest for the newest
```

This drops `clio` into `$(go env GOPATH)/bin` — make sure that's on your `PATH`.

**2. Set up clio**

```
clio setup
```

This does three things, in order:
1. Builds the full index from `~/.claude/projects/` (shows progress).
2. Only if indexing succeeds, registers clio in `~/.claude.json` — atomically, preserving your other MCP servers and leaving a `.bak` of the previous version for manual recovery.
3. Adds two Claude Code hooks to `~/.claude/settings.json` (described below). Use `clio setup --no-file-context` to add only the recall hook (it also removes a file-history hook installed earlier). If there is no `~/.claude` directory (Claude Code is not installed), this step is skipped; run `clio setup` again after installing it.

Step 1 is skipped when no history directory exists yet: neither `~/.claude/projects/` nor that of another supported tool, such as `~/.codex/sessions/`. The MCP server then indexes your conversations once Claude Code is running. If there is no `~/.claude` either, `clio setup` changes nothing and exits with an error.

Running it again is safe: it points hooks left by an earlier install at the current `clio` and removes duplicates (an entry under a matcher pattern you wrote yourself, such as `^(Read|Bash)$`, is kept unless another clio entry with no `if` or other field clio does not write has the same pattern or matches everything, such as `*`, and can run in addition to the default one). `clio setup --uninstall` removes the MCP server and the hooks, and keeps the index.

To install the two parts separately, run `clio install-mcp` (steps 1 and 2) and, if you want the hooks, `clio install-hook` (step 3). `clio setup` was added in v0.25.0; with an older release, use these two commands.

**Or as a Claude Code plugin** — instead of running `clio setup`, you can get the MCP server and the two hooks from a plugin and build the index yourself. Use one or the other, not both, and clio v0.26.0 or later (see [plugin/README.md](./plugin/README.md)):

```
claude plugin marketplace add linhn0617/clio
claude plugin install clio@linhn0617
clio index
```

**3. Restart Claude Code**

Then ask it about your past work:

> "What did we work on last week?"
> "How did we fix that auth bug a while back?"
> "Find where we discussed the database migration."

Claude calls clio over MCP to answer. While Claude Code runs, clio's MCP server watches `~/.claude/projects/` and keeps the index current automatically.

**4. (Optional) Use the CLI directly**

```
clio tui                        # interactive dashboard: search/browse/activity/ask
clio search "驗證 流程"          # full-text search (CJK + code); prints how to resume each session
clio ask "how did we fix that auth bug"   # cited evidence bundle for a question (no generation)
clio list --since 7d --touched auth.ts    # browse recent sessions, filter by activity
clio show <session-id>          # print a full conversation (markdown|json|raw)
clio show <id> --include-subagents         # ...and inline its Claude Code subagent transcripts
clio activity --by file --since 7d         # files touched / commands run / tools used
clio search "race" --source codex          # also index & search OpenAI Codex CLI history (opt-in; default: Claude Code only)
clio activity --by command --source codex  # ...and break down Codex commands / files / tools too
clio search "race" --source antigravity    # Google Antigravity CLI history (opt-in; known limits in docs/USAGE.md)
clio usage --since 30d                     # token usage by session / project / model
clio recall                                # recent-activity digest for the current project (opens with where the last session left off)
clio file-history internal/search/rank.go  # which past sessions read/edited this file, newest first
clio doctor                     # health check, plus hook / MCP / lease / index-freshness checks
clio doctor --quick             # skips the whole-database scans (db integrity, FTS content check, FTS bloat); FTS row counts still compared
clio prune-raw --older-than 30d --vacuum   # reclaim space: blank restorable old raw_json (reversible via index --full; with raw-retention set, run clio config raw-retention off first)
clio forget <id>                # delete one session from the index and keep it out (or --project <path>; lists and asks first)
clio config raw-retention 14d   # keep raw_json only for sessions active in the last 14 days, from now on; sessions with no timestamp keep it too (restore: clio config raw-retention off, then clio index --full)
```

To remove the integration later: `clio setup --uninstall`, or `clio uninstall-mcp` for the MCP server alone.

The hooks let Claude carry context between sessions automatically. `clio setup` installs them; on their own they are `clio install-hook` (undo with `clio uninstall-hook`). Both are registered in `~/.claude/settings.json`:

- **SessionStart → `clio recall`**: each new session opens with the project's recent sessions, files and commands, headed by the *previous session's closing message* (Claude's own last words, verbatim — not a summary, and it may quote whatever that session was reading; `--tail-runes 0` turns that section off). Subagent work is listed as the conversation that sent it (marked "started in <path>" if that was outside the project), noise commands are left out, and a session opened with a slash command is titled by its first prompt, or, if you typed nothing else, by the first command given arguments (failing that, the command name). After a compaction, the SessionStart hook also quotes what you typed in that conversation (your first request and latest messages, verbatim, up to 3,000 characters), so your instructions survive the summary.
- **PreToolUse(Read|Bash) → `clio file-history --hook`**: before Claude reads a file, it sees which past sessions touched that file, when, and with which tools. On Bash it fires only when the command names an existing regular file under the working directory (at most 3 files; quoted paths with spaces work; relative paths resolve against the working directory the command started in, so a command that itself contains `cd` is only checked for absolute paths) — any other Bash call exits at once without opening the index, so it costs nothing beyond process start. Skipped when the file has no indexed history or was modified after its last indexed touch; answers each file once per conversation; never blocks the call; ~10 ms on a warm index. Re-running `clio install-hook` upgrades an older `Read`-only install.

`clio install-hook --no-file-context` keeps only the recall hook. If you ran `install-hook` with an older clio, run it again to add the file-history hook.

## How indexing stays current

- **MCP server running** (Claude Code open): a file watcher live-ingests new activity; you never run anything manually.
- **MCP server not running**: each CLI command does a quick incremental catch-up before querying. Run `clio index` anytime to force one; `clio index --full` rebuilds from scratch.

Short queries (1-2 characters, e.g. most CJK words) automatically fall back to a substring scan, since the trigram index needs 3+ characters.

### When Claude Code deletes old transcripts

Claude Code deletes session transcripts older than `cleanupPeriodDays` (default **30** days) from `~/.claude/projects/`. clio keeps the indexed copy of a session after its transcript is deleted, so search, `ask`, `show` and usage keep working on older history. To keep the original transcripts as well, raise `cleanupPeriodDays` in `~/.claude/settings.json` (e.g. `"cleanupPeriodDays": 365`). `clio doctor` reports how many sessions are retained this way; `clio index --purge-missing` deletes them from the index (it refuses while `clio mcp` holds the index lock, and refuses when many tracked files went missing within 24 hours of each other (batches more than 24 hours apart count separately), which usually means an unmounted directory rather than deletions — add `--force` to delete anyway). To remove chosen sessions only, use `clio forget`.

## What clio indexes

clio does not index a Claude Code session file byte for byte. Before text goes into the search index, clio:

- keeps only the file's user and assistant message events; other records are skipped. Messages you type while Claude is working are indexed too. Sessions indexed by an older clio gain them with `clio index --full`;
- takes only text from those events, not images or other attached files;
- masks the secrets it recognizes and drops `<private>` blocks (see [Privacy](#privacy));
- drops four kinds of block that Claude Code writes into user messages, when the block's tags start and end a line: `<system-reminder>`, `<task-notification>`, `<local-command-caveat>`, and `<agent-message>`, which carries a message relayed from another agent;
- cuts the middle out of any text over 64 KiB, and skips any line of the session file over 16 MiB;
- keeps only the tool name and at most the start of one argument for each tool call (such as the first line of the command, or the file path; up to 200 bytes);
- leaves out calls to its own MCP tools and their results.

Tool calls, tool output and thinking are indexed but not searched by default. To include them, pass `--include-tool-output` to `clio search`, or `include_tool_output` to the MCP `search` tool.

## MCP tools

When registered via `clio install-mcp`, Claude Code can call:

| Tool | What it does |
|------|--------------|
| `search` | Full-text search, **ranked** by relevance + recency; all terms must be in one message, otherwise partial matches are returned and marked; an uppercase `OR` matches any term; each hit carries `seq` for `read_session` (short queries fall back to a substring scan; tool output excluded by default) |
| `ask` | Answer a question from history: a cited bundle of the most relevant excerpts, windowed in their turns and grouped by session, for Claude to synthesize from; `max_tokens` bounds the bundle's estimated size (default 2000, min 200, max 8000) |
| `list_sessions` | List sessions by date/project/turn count, or by file touched / tool used / command run; subagent children are hidden by default (each parent carries a `subagent_count`), `include_subagents` adds them as rows with `parent_session` / `agent_type` |
| `activity_summary` | Counts by day or project, your most-used files / commands / tools / patterns / URLs ("what did I touch last week?"), or session token usage ("which sessions burned my tokens?") |
| `read_session` | Read one session in full, paginated; reports a parent's subagents (`include_subagents` inlines them) |

Every tool bounds its response to `max_chars` (default 40,000 characters — under Claude Code's 50,000-character spill-to-file threshold; range 4,000–48,000; counted in UTF-16 code units, so an emoji counts as two): rows past the budget are dropped at a row boundary, a single row too large on its own has its text (message content, excerpt, snippet, title or value) truncated with a `… [truncated N chars]` marker, and the response carries `truncated: true` plus a `next` hint. `read_session` also takes `last_n` (read the end of a session) and `around_sequence` (a window centred on a message `seq`); `offset`, `last_n` and `around_sequence` are mutually exclusive, and the response reports `total`.

Retrieval quality (ranking, FTS/LIKE tiering, `ask` grouping and windowing) is protected end to end by a deterministic regression suite over a small bilingual fixture corpus (`internal/eval`, runs under plain `go test ./...`).

## Privacy

- Read-only access to `~/.claude/projects/`; original files are never modified. The same holds for the Codex and Antigravity files listed above.
- Secret redaction is pattern-based and best-effort: high-signal shapes (API keys, tokens, private keys, `.env` lines) are redacted at ingest time, in both the searchable text and the stored raw event. Free-form secrets that match no known pattern are not caught, and neither is a secret that terminal control codes split or sit against, such as a token with a colour code in the middle of it.
- **`<private>…</private>` opt-out**: wrap any span of a prompt (or of a file Claude reads) in a literal `<private>` … `</private>` pair and clio drops the whole element, content included, from the searchable text, the stored raw event and the session title. Claude Code itself still saw it; only clio's index is affected, and the original transcript file is never edited. Supported form: literal open/close pairs inside one message, nesting allowed (an element split across two message blocks, an HTML-escaped tag, or `<private/>` is left as-is). Sessions indexed by an older clio keep their text until `clio index --full`.
- **Claude Code harness text is not indexed as yours**: `<system-reminder>`, `<task-notification>`, relayed `<agent-message>` and `<local-command-caveat>` elements that Claude Code writes into user messages are dropped from the searchable text and the session title (the stored raw event keeps them). Only whole elements whose tags start and end a line are removed, so a tag you mention in a sentence stays. Sessions indexed by an older clio keep that text until `clio index --full`.
- The `recall` hook injects the previous session's closing message verbatim and the `file-history` hook injects session titles; both read your own index. After a compaction, `recall` also reads the current conversation's transcript, the file Claude Code names in the hook input, to quote your messages back into that conversation. It only reads that file: clio does not write to it or send it anywhere.
- Registering clio as an MCP server is an all-or-nothing grant: any client you register it with can read your entire indexed history through its tools.
- All data stays on your machine; no telemetry, no cloud sync. The database lives at `~/Library/Application Support/clio/db.sqlite` (macOS) or `~/.local/share/clio/db.sqlite` (Linux), with `0600` permissions.

## License

[MIT](./LICENSE)
