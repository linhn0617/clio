# clio

**Search your past Claude Code chats.**

A new Claude Code chat cannot see what was said in your earlier ones. clio is like a notebook of them: it keeps a searchable copy on your own computer, so you, or Claude itself, can look things up.

English | [繁體中文](./README_zh-TW.md)

![Your past chats go into clio on your computer; you or Claude can search them](./docs/how-it-works.svg)

## What can it do?

| You wonder… | Without clio | With clio |
|---|---|---|
| "How did we fix that login bug last month?" | A new chat does not look at old ones by itself. You find the chat yourself, or explain it all again. | Ask Claude. It searches your old chats and answers from them. |
| "Where did I leave off yesterday?" | A new chat does not know what the last one did. You tell Claude where things stand. | Ask in a new chat. Claude is handed a short recap of recent work in that project when the chat starts. |
| "Which chat was that in?" | You look through the list of old chats and guess which one it was. | Search in the terminal, then paste the printed command to reopen the chat (while Claude Code still has it). |
| "Has Claude touched this file before?" | Claude does not know, unless you tell it to dig through the chat files. | Before reading a file, Claude usually sees which past chats touched it. |

Also: `clio usage` lists your tokens (the units AI use is counted in) by chat, project or model.

![clio in a terminal: index, search, ask, list, and the full-screen view](./docs/demo/demo.gif)

## Why use it?

A new Claude Code chat does not see what earlier chats said, and the old ones are deleted after a while. clio fills that gap:

- **Old chats disappear.** Claude Code deletes them after 30 days by default. Whatever clio has already copied stays searchable.
- **No more explaining things twice.** Claude can look up what you decided before.
- **You see the real words.** Results are quotes from the chat. clio does not reword or summarize them.
- **It stays on your computer.** No account, no cloud, no telemetry, and clio itself calls no AI model.
- **You decide what it keeps.** `clio forget <id>` deletes a chat from clio and keeps it from being copied again. Claude Code's own chat files are not touched.
- **Claude reads less when it looks back.** We asked Claude 40 questions about old chats, over 4.7 GB of real chat history, once with clio and once with only the chat files to search by itself. With clio it read about half as many tokens (108,000 against 200,000 per question, counting what is read again on every step), cost about a quarter less, and named the right chat as its answer 32 times against 29. This was one run with Claude Sonnet on one person's history, and the 40 answers lie in 5 chats, so take it as a rough size, not a promise. The numbers leave out what clio adds by itself in everyday use: the short recap at the start of each chat, and a note on a file's past before Claude reads it.

## Install

You need [Claude Code](https://code.claude.com/docs) on macOS, Linux or Windows. Type the commands below in a terminal (on a Mac, the Terminal app).

**1. Get clio** (macOS and Linux, with [Homebrew](https://brew.sh)):

```
brew install linhn0617/tap/clio
```

Homebrew may say it does not trust this source (it calls it a "tap"). If so, run `brew trust linhn0617/tap` and try again.

On Windows, or without Homebrew: [download it](https://github.com/linhn0617/clio/releases/latest) and follow [these steps](./docs/DETAILS.md#installing-in-detail).

**2. Set it up:**

```
clio setup
```

This copies your existing chats into clio and connects it to Claude Code.

**3. Restart Claude Code, and ask:**

> What did we work on last week?

Claude should use a clio tool to look it up. That is the sign it is connected; if it does not, run `clio doctor`. Then try something only an old chat knows:

> How did we decide to handle ___? Which chat was that in?

From then on clio keeps itself up to date. To disconnect it, run `clio setup --uninstall`; your copy of the chats is kept.

## Prefer the terminal?

```
clio search "login bug"      # find the words
clio ask "how did we fix the login bug"   # gather the most relevant quotes
clio show <id>               # read the whole chat; the id starts each search result
clio tui                     # search and browse on one screen
```

All commands are in the [usage guide](./docs/USAGE.md).

## Do you need it?

Probably not, if you rarely go back to earlier work, or if everything you need is in the chat you have open. clio pays off when you return to a project after days or weeks, or when several chats work on the same thing.

## How is it different from similar tools?

There are several good ones. Pick by what you need:

| You want… | Look at |
|---|---|
| Claude to search the original chats, with everything kept on your computer and no model to download | **clio** |
| A web page or desktop app, cost charts, and 50+ different coding agents (tools like Claude Code) | [agentsview](https://github.com/kenn-io/agentsview) |
| An AI to write notes about each chat and load them into the next one | [claude-mem](https://github.com/thedotmack/claude-mem) |
| One search across several computers and many agents | [cass](https://github.com/Dicklesworthstone/coding_agent_session_search) |
| Your agent to write down decisions on purpose, and share them through Git | [engram](https://github.com/Gentleman-Programming/engram) |
| Search by meaning, and branching off from an old chat | [claude-history](https://github.com/raine/claude-history) |

**What clio does not do:** search by meaning. If the chat said "sign-in" and you search for "login", clio may miss it. When Claude does the searching, you can ask it to try other words.

They overlap. agentsview, cass and claude-history also search the original chats on your computer, need no model for keyword search, and let an agent do the searching. agentsview, cass and claude-mem can search by meaning too. See the [full comparison](./docs/DETAILS.md#how-clio-compares-with-similar-tools) (as of December 2026).

## Is it safe?

- clio only reads your chat files. It never changes them.
- It hides passwords and keys it recognizes before saving. It cannot recognize every one, so do not count on that alone.
- To keep something out, wrap it in `<private>…</private>` when you type it to Claude. Claude still sees it; clio leaves that part out. If Claude repeats it in a reply, the reply is saved. To delete a chat from clio, use `clio forget <id>`.
- What Claude looks up in clio becomes part of your chat with Claude, like anything else it reads.
- Any app you connect clio to can read all the chats in it.

More in [privacy](./docs/DETAILS.md#privacy).

## Good to know

- **Codex CLI and Antigravity CLI** (coding agents from OpenAI and Google): their chats work too. Add `--source codex` or `--source antigravity` to a search.
- **Something wrong?** `clio doctor` checks the installation and says what to fix.
- **How well does it find things?** [Measured on real conversations](https://github.com/linhn0617/clio-search-eval) (in Chinese).
- **Want the details?** [What is indexed, how it stays current, and the tools Claude gets](./docs/DETAILS.md).

[![Listed on mcpservers.org](https://mcpservers.org/badge.svg)](https://mcpservers.org/servers/linhn0617/clio)
[![clio MCP server](https://glama.ai/mcp/servers/linhn0617/clio/badges/score.svg)](https://glama.ai/mcp/servers/linhn0617/clio)
[![Go Reference](https://pkg.go.dev/badge/github.com/linhn0617/clio.svg)](https://pkg.go.dev/github.com/linhn0617/clio)
[![codecov](https://codecov.io/gh/linhn0617/clio/branch/main/graph/badge.svg)](https://app.codecov.io/gh/linhn0617/clio)

[MIT License](./LICENSE)
