# clio

**Find anything you ever discussed with Claude Code.**

Claude Code starts every chat with a blank memory. clio is the notebook it never had: it keeps a searchable copy of your past chats on your own computer, so you, or Claude itself, can look things up.

English | [繁體中文](./README_zh-TW.md)

![Your past chats go into clio on your computer; you or Claude can search them](./docs/how-it-works.svg)

## What can it do?

| You wonder… | With clio |
|---|---|
| "How did we fix that login bug last month?" | Ask Claude. It searches your old chats and answers from them. |
| "Where did I leave off yesterday?" | A new chat starts with a short recap of recent work in that project. |
| "Which chat was that in?" | Search in the terminal, then paste the printed command to reopen the chat. |
| "Has Claude touched this file before?" | If clio has history for the file, Claude sees it before reading. |
| "What used up my tokens?" | `clio usage` lists them by chat, project or model. |

![clio in a terminal: index, search, ask and list](./docs/demo/demo.gif)

## Why use it?

- **Old chats disappear.** Claude Code deletes them after 30 days by default. Whatever clio has already copied stays searchable.
- **No more explaining things twice.** Claude can look up what you decided before.
- **You see the real words.** Results are quotes from the chat, not an AI's summary of it.
- **It stays on your computer.** No account, no cloud, no telemetry, and clio itself calls no AI model.

## Install

You need [Claude Code](https://code.claude.com/docs) on macOS, Linux or Windows.

**1. Get clio** (macOS and Linux, with [Homebrew](https://brew.sh)):

```
brew install linhn0617/tap/clio
```

If Homebrew says the tap is not trusted, run `brew trust linhn0617/tap` and try again.

On Windows, or without Homebrew: [download it](https://github.com/linhn0617/clio/releases/latest) and follow [these steps](./docs/DETAILS.md#installing-in-detail).

**2. Set it up:**

```
clio setup
```

This copies your existing chats into clio and connects it to Claude Code.

**3. Restart Claude Code, and ask:**

> What did we work on last week?

From then on clio keeps itself up to date. To disconnect it, run `clio setup --uninstall`; your copy of the chats is kept.

## Prefer the terminal?

```
clio search "login bug"      # find the words
clio ask "how did we fix the login bug"   # gather the most relevant quotes
clio show <id>               # read the whole chat
clio tui                     # browse everything on one screen
```

All commands are in the [usage guide](./docs/USAGE.md).

## How is it different from similar tools?

There are several good ones. Pick by what you need:

| You want… | Look at |
|---|---|
| Claude to search the original chats, with everything kept on your computer and no model to download | **clio** |
| A web page or desktop app, cost charts, and 50+ different coding agents | [agentsview](https://github.com/kenn-io/agentsview) |
| An AI to write notes about each chat and load them into the next one | [claude-mem](https://github.com/thedotmack/claude-mem) |
| One search across several computers and many agents | [cass](https://github.com/Dicklesworthstone/coding_agent_session_search) |
| Your agent to write down decisions on purpose, and share them through Git | [engram](https://github.com/Gentleman-Programming/engram) |
| Search by meaning, and branching off from an old chat | [claude-history](https://github.com/raine/claude-history) |

**What clio does not do:** search by meaning. If the chat said "sign-in" and you search for "login", clio may miss it. When Claude does the searching, you can ask it to try other words.

They overlap: agentsview, cass and claude-history also search the original chats on your computer. See the [full comparison](./docs/DETAILS.md#how-clio-compares-with-similar-tools) (as of December 2026).

## Is it safe?

- clio only reads your chat files. It never changes them.
- It hides passwords and keys it recognizes before saving. It cannot recognize every one, so do not count on that alone.
- To keep something out, wrap it in `<private>…</private>`. To delete a chat from clio, use `clio forget <id>`.
- What Claude looks up in clio becomes part of your chat with Claude, like anything else it reads.
- Any app you connect clio to can read all the chats in it.

More in [privacy](./docs/DETAILS.md#privacy).

## Good to know

- **Codex CLI and Antigravity CLI** chats work too. Add `--source codex` or `--source antigravity` to a search.
- **Something wrong?** `clio doctor` checks the installation and says what to fix.
- **Want the details?** [What is indexed, how it stays current, and the tools Claude gets](./docs/DETAILS.md).

[![Listed on mcpservers.org](https://mcpservers.org/badge.svg)](https://mcpservers.org/servers/linhn0617/clio)
[![clio MCP server](https://glama.ai/mcp/servers/linhn0617/clio/badges/score.svg)](https://glama.ai/mcp/servers/linhn0617/clio)
[![Go Reference](https://pkg.go.dev/badge/github.com/linhn0617/clio.svg)](https://pkg.go.dev/github.com/linhn0617/clio)
[![codecov](https://codecov.io/gh/linhn0617/clio/branch/main/graph/badge.svg)](https://app.codecov.io/gh/linhn0617/clio)

[MIT License](./LICENSE)
