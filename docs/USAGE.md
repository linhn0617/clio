# clio Usage Guide / 使用教學

Complete usage guide for clio — bilingual (English / 繁體中文). Commands and flags
are shared; prose is given in both languages.

完整使用教學，中英對照。指令與參數共用，說明文字提供雙語。

> **What is clio?** It indexes Claude Code's session history
> (`~/.claude/projects/*.jsonl`) into a local SQLite + FTS5 database and exposes it
> two ways: a terminal **CLI** for searching/reading past conversations, and an
> **MCP server** that lets Claude Code query its own history mid-conversation.
> Local-first, read-only against your `.claude` data, secrets redacted at ingest.
>
> **clio 是什麼？** 它把 Claude Code 的對話歷史（`~/.claude/projects/*.jsonl`）索引進
> 本機 SQLite + FTS5，提供兩種用法：終端機 **CLI** 搜尋/閱讀過去對話，以及 **MCP
> server** 讓 Claude Code 在對話中反查自己的歷史。本機優先、對 `.claude` 唯讀、
> ingest 時自動遮蔽機密。

---

## 1. Install / 安裝

**Prebuilt (recommended)** — download the asset for your platform from the
[latest release](https://github.com/linhn0617/clio/releases/latest)
(macOS/Linux `amd64`+`arm64`, Windows `amd64`), verify it against
`SHASUMS256.txt`, then rename it to `clio` (`clio.exe` on Windows) and put it on
your `PATH`. On Windows, rename `clio-windows-amd64.exe` to `clio.exe` and move it
into a folder on your `PATH`; on macOS and Linux, use the commands below.

**預編譯（推薦）** —— 從 [latest release](https://github.com/linhn0617/clio/releases/latest)
下載你平台的檔案（macOS/Linux `amd64`+`arm64`、Windows `amd64`），用
`SHASUMS256.txt` 驗證後改名為 `clio`（Windows 為 `clio.exe`）並放進 `PATH`。
Windows：把 `clio-windows-amd64.exe` 改名為 `clio.exe`，移到 `PATH` 中的資料夾；
macOS 與 Linux 用下面的指令：

```bash
# macOS (Apple silicon; Intel: clio-darwin-amd64)
sudo mkdir -p /usr/local/bin && sudo install -m 755 clio-darwin-arm64 /usr/local/bin/clio
# Linux (ARM: clio-linux-arm64)
sudo mkdir -p /usr/local/bin && sudo install -m 755 clio-linux-amd64 /usr/local/bin/clio
```

If you installed clio's hooks earlier from the file under its downloaded name, run
`clio setup` (or `clio install-hook`) again after renaming it: v0.25.0 and later point
the existing hooks at the new location.

以前用下載的原檔名裝過 hook 的話，改名後再跑一次 `clio setup`（或
`clio install-hook`）：v0.25.0 起會把既有的 hook 指到新位置。

**Or via `go install`** / **或用 `go install`：**

```bash
go install github.com/linhn0617/clio/cmd/clio@latest
```

Make sure `$(go env GOPATH)/bin` is on your `PATH`. Verify / 確認：

```bash
clio --version
clio --help
```

---

## 2. Quick start / 快速開始

```bash
clio setup
```

EN: Builds the full index from `~/.claude/projects/` (with progress), then — only
if indexing succeeds — registers clio in `~/.claude.json` atomically (preserving
your other MCP servers, and leaving a `.bak` of the previous version for manual
recovery), then adds the SessionStart and PreToolUse hooks to
`~/.claude/settings.json` (skipped when there is no `~/.claude` directory; run
`clio setup` again after installing Claude Code). `--no-file-context` adds only
the recall hook (and removes a file-history hook installed earlier). Indexing is
skipped when no history directory exists yet (neither `~/.claude/projects/` nor
that of another supported tool, such as `~/.codex/sessions/`), and the MCP server
does it later; if there is no `~/.claude` either, setup changes nothing and fails.
Re-running points existing hooks at the current `clio` and removes duplicates. It
compares only matchers that are plain lists of names (`Read|Bash`) or match
everything; an entry under a pattern you wrote, such as `^(Read|Bash)$`, stays
unless another clio entry with no `if` or other field clio does not write has the same
pattern or matches everything (such as `*`),
and can run in addition to the default one.
Then **restart Claude Code**. To install the parts separately, use `clio install-mcp` and `clio install-hook`.

中文：從 `~/.claude/projects/` 建立完整索引（顯示進度），**只有索引成功**才把 clio
atomic 寫進 `~/.claude.json`（保留你其他的 MCP server，並留下改寫前版本的 `.bak`
供手動復原），接著在 `~/.claude/settings.json` 加入 SessionStart 與 PreToolUse hook
（沒有 `~/.claude` 目錄時略過；安裝 Claude Code 後再跑一次 `clio setup`）。
`--no-file-context` 只裝 recall hook（並移除先前裝的 file-history hook）。紀錄目錄都
還不存在時（沒有 `~/.claude/projects/`，也沒有其他支援工具的目錄，例如
`~/.codex/sessions/`）略過索引，之後由 MCP server 建立；如果連 `~/.claude` 也沒有，
setup 不做任何變更並以錯誤結束。重跑會把既有的 hook 指到目前的 `clio`，並移除重複的
項目。只有純名稱清單（`Read|Bash`）或匹配全部的 matcher 會拿來比較；你自己寫的
pattern（例如 `^(Read|Bash)$`）會保留，可能與預設項目重複觸發；只有另一筆不帶 `if`
或其他 clio 不寫的欄位的 clio 項目用相同的 pattern 或匹配全部（例如 `*`）時才移除。
然後**重開 Claude Code**。想分開安裝用 `clio install-mcp` 和 `clio install-hook`。

---

## 3. Inside Claude Code (MCP) / 在 Claude Code 裡使用

After restarting, just ask in natural language — Claude calls clio over MCP:

重開後直接用自然語言問，Claude 會透過 MCP 呼叫 clio：

> "What did we work on last week?" / 「上週我們做了什麼？」
> "How did we fix that auth bug?" / 「之前那個 auth bug 怎麼修的？」
> "Find where we discussed the DB migration." / 「找一下我們討論資料庫遷移的地方。」

The MCP server exposes five tools / MCP server 提供五個工具：

| Tool | English | 中文 |
|------|---------|------|
| `search` | Full-text search across all conversations (tool output excluded by default); falls back to marked partial matches when no message has every term; uppercase `OR` matches any term; hits carry `seq` | 跨所有對話全文搜尋（預設排除 tool output）；沒有訊息同時包含所有詞時回標明的部分符合；大寫 `OR` 表示任一詞；結果帶 `seq` |
| `ask` | Cited evidence bundle answering a question (windowed excerpts grouped by session) for Claude to synthesize from | 回答問題的帶引用證據包（依 session 分組的加窗片段），交給 Claude 合成 |
| `list_sessions` | List sessions by date/project/turn, or file touched / tool used / command run (subagent children excluded by default; `include_subagents` includes them) | 依日期/專案/turn，或動過的檔／用過的工具／跑過的指令列出 session（子代理子項預設不列入；`include_subagents` 會列入） |
| `activity_summary` | Counts by day/project, or most-used files/commands/tools/patterns/URLs | 依天/專案，或最常動的檔/指令/工具/pattern/URL 統計 |
| `read_session` | Read one session in full, paginated; reports a parent's subagents (`include_subagents` inlines their messages) | 分頁讀取單一 session 全文；回報母體的子代理（`include_subagents` 連訊息一起內嵌） |

While Claude Code runs, clio's MCP server watches `~/.claude/projects/` and keeps
the index current automatically — you never run anything manually.

Claude Code 開著時，clio 的 MCP server 會即時監看 `~/.claude/projects/`，自動保持
索引最新，你完全不用手動跑。

---

## 4. CLI reference / CLI 指令參考

### `clio search <query>` — full-text search / 全文搜尋

| Flag | English | 中文 | Default |
|------|---------|------|---------|
| `--since` | Only results since this time (`7d`, `12h`, `30m`, `YYYY-MM-DD`) | 只看這時間之後 | — |
| `--project` | Filter by project path prefix | 依專案路徑前綴過濾 | — |
| `--role` | Filter by role (`user`\|`assistant`) | 依角色過濾 | — |
| `--limit` | Maximum number of results | 結果上限 | `20` |
| `--include-tool-output` | Include tool output in results | 連 tool 輸出一起搜 | `false` |
| `--json` | Output JSON | JSON 輸出 | `false` |

```bash
clio search "資料驗證"                      # CJK works / 中文可
clio search "auth bug" --since 7d
clio search "panic" --project myapp
clio search "TODO" --role user --limit 50
clio search "race" --include-tool-output
clio search "lease OR flock"                # any term / 任一詞
clio search "lease" --since 7d --json       # machine-readable / 機器可讀
```

Example output / 範例輸出:

```
2f4d1a81  2026-05-23 12:27  clio  [assistant]
    …#2、[flock] 鎖死 …
    resume: cd '/Users/lin/Herd/clio' && claude --resume 2f4d1a81-71c4-40c7-90fd-a4fb7c95223d
```

The `resume:` line reopens that conversation in the tool it came from (`claude --resume`
or `codex resume`); paste it into a POSIX shell. It appears once per session, under its
first hit, and `clio show` prints it too. For a subagent hit it opens the parent. There is no such line when the transcript has been deleted (clio still has
the text, the tool no longer does), for a subagent whose parent is not indexed, or for
Antigravity. The `cd` is left out when the project folder is gone or the
transcript does not name it.

`resume:` 那行可以貼到終端機，在原本的工具裡接回那段對話（`claude --resume` 或
`codex resume`）。每個 session 只在第一筆命中下面印一次，`clio show` 也會印。
子代理的命中會接回母對話。以下情況不印：逐字稿已被刪除（clio 還有內容，但原工具已經沒有）、
母對話不在索引裡的子代理、來源是 Antigravity。專案資料夾已不存在，或逐字稿
沒有記錄資料夾時，省略 `cd`。

```json
[
  {
    "MessageID": 59379,
    "SessionUUID": "2f4d1a81-71c4-40c7-90fd-a4fb7c95223d",
    "ProjectPath": "/Users/lin/Herd/clio",
    "Role": "assistant",
    "TS": 1779519278,
    "Snippet": "… Re[lease]。幫你釐…",
    "Score": 6.88,
    "Resume": "cd '/Users/lin/Herd/clio' && claude --resume 2f4d1a81-71c4-40c7-90fd-a4fb7c95223d"
  }
]
```

### `clio ask <question>` — answer from history / 從歷史回答

Retrieval-only: clio finds the most relevant excerpts (windowed in their
surrounding turns, grouped by session, cited) and prints them — it does not
generate an answer. Over MCP, Claude synthesizes from the bundle.

只檢索：clio 找出最相關的片段（含前後 turn、依 session 分組、附引用）印出來，本身
不生成答案；透過 MCP 時由 Claude 從證據包合成。

| Flag | English | 中文 | Default |
|------|---------|------|---------|
| `--project` | Limit to a project path prefix | 限定專案路徑前綴 | all / 全部 |
| `--since` | Only consider sessions since this time | 只考慮此時間後的 session | — |
| `--limit` | Max sessions in the bundle | 最多幾個 session | `6` |
| `--window` | Dialogue turns each side of a match | 命中前後各幾個對話 turn | `2` |
| `--max-tokens` | Max estimated tokens in the bundle's excerpt text (clamped to 200–8000) | 證據包片段文字的最大估計 token 數（夾限在 200–8000） | `2000` |
| `--json` | Output the bundle as JSON | 以 JSON 輸出 | `false` |

```bash
clio ask "how did we fix the auth bug"
clio ask "資料庫遷移的設計" --since 30d --window 3
clio ask "rate limiter" --project myapp --json
clio ask "big feature investigation" --max-tokens 500 --json
```

### `clio list` — browse sessions / 瀏覽 session

| Flag | English | 中文 | Default |
|------|---------|------|---------|
| `--since` | Only sessions since this time | 只看這時間之後的 session | — |
| `--project` | Filter by project path (the path itself and anything beneath it) | 依專案路徑過濾（該路徑及其底下） | — |
| `--min-turns` | Only sessions with at least this many turns | 至少這麼多 turn 的 session | `0` |
| `--limit` | Maximum number of sessions | session 上限 | `50` |
| `--include-subagents` | Also list subagent child sessions (hidden by default; see [Subagents](#subagents--子代理)) | 連子代理子 session 一起列（預設隱藏；見 [子代理](#subagents--子代理)） | `false` |
| `--json` | Output JSON | JSON 輸出 | `false` |

```bash
clio list --since 14d --limit 8
clio list --project myapp --min-turns 10
clio list --include-subagents             # show the agent-… child sessions too
clio list --json
```

Example output / 範例輸出 (subagents are hidden; a parent shows its count / 子代理隱藏，母體顯示數量):

```
2f4d1a81  2026-05-23 19:48   36 turns  clio  claude --continue  (+42 subagents)
ffe5096c  2026-06-17 23:29    6 turns  lin  幫我找一下 obsidian-vault 的資料夾在哪
```

### `clio show <session-uuid-or-prefix>` — read a full session / 讀完整對話

| Flag | English | 中文 | Default |
|------|---------|------|---------|
| `--format` | Output format (`markdown`\|`html`\|`json`\|`raw`) | 輸出格式 | `markdown` |
| `--no-tool-output` | Omit tool output | 省略 tool 輸出 | `false` |
| `--output`, `-o` | Write to this file instead of the terminal; on macOS and Linux only you can read it | 寫進這個檔案，不印到終端機；在 macOS 與 Linux 上只有你自己能讀 | |
| `--include-subagents` | Also inline this session's subagent transcripts | 連同此 session 的子代理逐字稿一起內嵌 | `false` |

EN: The argument accepts a full session UUID or an unambiguous prefix (e.g. the
short id shown by `list`/`search`).
中文：參數接受完整 session UUID 或不會混淆的前綴（例如 `list`/`search` 顯示的短 id）。

```bash
clio show 2f4d1a81                           # markdown (default)
clio show 2f4d1a81 --format json
clio show 2f4d1a81 --format raw              # original JSONL events / 原始事件
clio show 2f4d1a81 --no-tool-output
clio show 2f4d1a81 --format html --output chat.html   # one file to share / 可分享的單一檔案
```

#### Sharing a conversation as a file / 把對話存成檔案分享

EN: `--format html --output chat.html` writes one page that opens in any browser, offline.
`--output` saves it as UTF-8 whatever shell you use. It runs no script
and loads nothing from the network; the conversation is shown as plain text, so HTML or
Markdown in it is not rendered. Tool results and thinking are folded.

**Read the page before you share it, folded parts included.** clio masks the passwords and
keys it recognises, once when indexing and again when exporting, but it does not recognise
every one: what it misses in the other formats, it misses here too (see the limits of
masking in [the details](./DETAILS.md)). A message that holds terminal control characters
(colour codes in command output, for example) is not shown, and a notice stands in its
place: such a character can keep a secret from being masked, and there is no safe way to
clean the text. Where a title or a tool call was
shortened, the word at the cut is left out; in a very long message, the line on each side
of the cut. Names, file paths, internal addresses and anything else private in the
conversation stay as they are. `--no-tool-output` leaves out tool calls, tool results and
thinking, where such details often are.

The page gives the project folder's name only, not its path, and has no resume command. It
gives `~` for a home folder, and nothing when clio had to guess the path or when the name
holds this computer's account name. A conversation copied from another computer can still
carry that computer's account name in its folder name: check the top of the page.
Subagents are listed; add `--include-subagents` to put their transcripts in the file. Tool
calls are one-line summaries, and a message over 64 KB is shortened in the middle.

中文：`--format html --output chat.html` 會產生一個網頁檔，任何瀏覽器都能離線開啟。
用 `--output` 存檔，不論哪種 shell 都是 UTF-8。它不執行任何腳本，也不從網路載入
任何東西；對話以純文字顯示，裡面的 HTML 或 Markdown 不會被排版。工具結果與思考預設收合。

**分享前請先把整頁看過一遍，收合的部分也要展開看。** clio 會遮蔽它認得的密碼與金鑰（索引時一次、
匯出時再一次），但不保證全部認得：其他格式遮不到的，這裡一樣遮不到（遮蔽的限制見[技術細節](./DETAILS_zh-TW.md)）。
含終端機控制字元的訊息（例如指令輸出裡的顏色碼）不會顯示，原位置會有一行說明：
控制字元可能讓機密躲過遮蔽，而且沒有安全的清理方式。
標題或工具呼叫被截短的地方，截斷處的那個字會省略；超長訊息則省略截斷處前後各一行。
頁面只寫專案資料夾名：家目錄寫成 `~`；路徑是推測出來的，或資料夾名含這台電腦的帳號名時不顯示。
從別台電腦複製來的對話，資料夾名仍可能帶那台電腦的帳號名，請看一下頁首。人名、檔案路徑、內部網址與對話裡的其他私人資訊都會原樣保留。
這類內容常出現在工具輸出裡，加 `--no-tool-output` 可以拿掉工具呼叫、工具結果與思考。

頁面只寫專案資料夾的名稱，不寫完整路徑（路徑是 clio 推測出來的就不寫），也不附接回對話的指令。子代理預設只列清單，
加 `--include-subagents` 才會放進它們的逐字稿。工具呼叫只有一行摘要，超過 64 KB 的訊息會省略中段。

### `clio tui` — interactive dashboard / 互動式儀表板

A full-screen terminal dashboard over the same index, **read-only**. Four tabs,
each with a list on the left and a detail pane on the right (what the pane shows
depends on the tab — see below).

全螢幕的終端機儀表板，唯讀地跑在同一個索引上。四個分頁，左邊清單、右邊是對應的細節窗格
（窗格內容依分頁而定，見下）。

| Tab / 分頁 | English | 中文 |
|------|---------|------|
| **Search** | Live full-text search; matched words are coloured, and the preview opens at the selected hit | 即時全文搜尋；搜尋詞會上色，右邊直接停在選中的那一句 |
| **Browse** | Every session, newest first; `/` narrows the list to a project; a parent that spawned subagents shows `▸+N` and expands to a message preview of the selection | 所有 session，最新的在上；按 `/` 可依專案篩選；有子代理的母 session 顯示 `▸+N`，可展開；右邊預覽選取的訊息 |
| **Activity** | Top files / commands / tools; `Enter` lists the sessions behind an entry, each with its preview | 最常動的檔／指令／工具；按 `Enter` 列出該項背後的 session，並可逐一預覽 |
| **Ask** | A question's cited evidence groups with their windowed excerpts; `Enter` opens the conversation at the first match | 問題的帶引用證據組與加窗片段；按 `Enter` 在第一個命中處打開對話 |

| Key / 按鍵 | Action / 動作 |
|-----|--------|
| `Tab` / `Shift-Tab`, or `1`-`4` | Switch tabs (digits work on Browse/Activity) / 切換分頁（數字鍵在 Browse/Activity 有效） |
| `↑` `↓`, `Home` / `End` | Move the selection, on any tab / 移動選取（任一分頁） |
| `PgUp` / `PgDn`, `Shift-↑` / `Shift-↓` | Scroll the right pane, by page or by line / 捲動右邊窗格，一次一頁或一行 |
| `Ctrl-W` / `Ctrl-U` | On Search/Ask, delete the last word / the whole query / 在 Search/Ask 刪掉最後一個詞／整段查詢 |
| `j` / `k` | Move the selection on Browse/Activity (query text on Search/Ask) / 在 Browse/Activity 移動選取（在 Search/Ask 是查詢文字） |
| `/` | On Browse, or in a list opened from Activity, show only the projects whose path contains every word you type; `Enter` keeps the filter / 在 Browse 或從 Activity 打開的清單，只留路徑含有所有輸入字詞的專案；按 `Enter` 保留篩選 |
| `Enter` | On Browse, expand/collapse a parent's subagents; on Activity, open the sessions behind the entry; on Ask, submit the question, then open the selected conversation / 在 Browse 展開或收合子代理；在 Activity 打開該項背後的 session；在 Ask 送出問題，之後打開選取的對話 |
| `Ctrl-R` | Quit and print the command that resumes the selected session; on Activity, open an entry first / 離開，並印出接回選取 session 的指令；在 Activity 要先打開一項 |
| `Esc` | Clear the project filter, or go back from what `Enter` opened on Activity/Ask; otherwise quit / 清掉專案篩選，或從 Activity/Ask 打開的畫面返回；都沒有時離開 |
| `Ctrl-C` | Quit, from any tab / 離開（任一分頁） |
| `q` | Quit on Browse/Activity (it is text on Search/Ask and in the project filter) / 在 Browse/Activity 離開（在 Search/Ask 和專案篩選裡是文字） |

Colours come from your terminal's own palette, and `NO_COLOR` turns them off;
matched words are then shown in brackets, like `[docker]`.

`clio tui --source <tool>` shows another tool's sessions, or `all`. It opens like `search`: a quick incremental catch-up
first (or it defers to a running MCP server), and if no index exists yet it exits
with a hint to run `clio index`.

顏色沿用終端機自己的配色，設了 `NO_COLOR` 就不上色，搜尋詞改用中括號標出，例如 `[docker]`。

`clio tui --source <工具>` 改看其他工具的對話，`all` 是全部。開啟方式跟 `search` 一樣：先做一次增量補進度（若有在跑的 MCP
server 就交給它），若還沒有索引會提示你先跑 `clio index`。

```bash
clio tui
```

### Subagents / 子代理

Claude Code's Task tool spawns **subagents** (e.g. `general-purpose`, `Explore`),
each with its own transcript file. clio links a subagent transcript to the
conversation that spawned it and hides it from listings by default, so your
history stays uncluttered while the subagent's work stays searchable. Codex subagents are
linked when the first `session_meta` line has both `source.subagent` and `parent_thread_id`.
A parent id alone can indicate a user fork. Counts and expanded lists include grandchildren
and deeper descendants under the outermost conversation.

Claude Code 的 Task 工具會派出**子代理**（例如 `general-purpose`、`Explore`），每個
都有自己的逐字稿。clio 把子代理的逐字稿連到「派出它的那場對話」底下，並在清單中預設
隱藏，所以歷史清單不被洗版，子代理做的事也照樣搜得到。Codex 的子代理只有在逐字稿第一行是
`session_meta` 且同時有 `source.subagent` 和 `parent_thread_id` 時才會連到母對話。
只有父對話 id 的可能是使用者自行分岔的對話。數量和展開清單都包含孫代理及更深層的後代，
一起列在最外層對話底下。

- **`clio list`** hides subagents by default and tags a parent with `(+N subagents)`; `--include-subagents` lists them too. (A subagent whose parent is missing from the index or filtered out by `--since`/`--project` is still shown, so recent work is never lost.)
- **`clio show <parent>`** lists the parent's subagents (id · type · title); `--include-subagents` inlines their transcripts (subject to `--limit`). `clio show <agent-id>` reads one subagent, with a header naming its parent and type.
- **`clio search`** still finds subagent content and labels such hits with `↳<type>`.
- **TUI Browse** nests a parent's subagents beneath it (`Enter` to expand/collapse); a subagent whose parent is missing or filtered out appears as its own row.
- **MCP** mirrors this: `list_sessions` and `read_session` take an `include_subagents` parameter, and `search` results carry `parent_session` / `agent_type`.

- **`clio list`**：預設隱藏子代理，並在母 session 標 `(+N subagents)`；`--include-subagents` 連子代理一起列。（若某子代理的母體不在索引裡或被 `--since`/`--project` 濾掉，它仍會顯示，近期工作不會遺漏。）
- **`clio show <母體>`**：列出該母體的子代理（id · 類型 · 標題）；`--include-subagents` 內嵌它們的逐字稿（受 `--limit` 限制）。`clio show <agent-id>` 讀單一子代理，並在開頭標明其母體與類型。
- **`clio search`**：照樣搜得到子代理內容，並把這類命中標上 `↳<類型>`。
- **TUI Browse**：把子代理巢狀在母體底下（`Enter` 展開／收合）；母體不在索引裡或被濾掉的子代理會自成一列。
- **MCP**：同步支援 —— `list_sessions`、`read_session` 接受 `include_subagents` 參數，`search` 結果帶 `parent_session` / `agent_type`。

### `clio activity` — what you worked on / 你做了什麼

Summarize indexed activity. `clio search` and `clio list` also accept
`--touched <path>`, `--tool <name>`, and `--ran <substring>` to filter by it.

統整索引到的活動。`clio search` 與 `clio list` 也可用 `--touched <路徑>`、
`--tool <名稱>`、`--ran <子字串>` 依活動過濾。

| Flag | English | 中文 | Default |
|------|---------|------|---------|
| `--by` | Group by `file`\|`command`\|`tool`\|`pattern`\|`url` | 依類別分組 | `file` |
| `--since` | Period start | 期間起點 | — |
| `--project` | Filter by project path (the path itself and anything beneath it) | 依專案路徑過濾（該路徑及其底下） | — |

```bash
clio activity --by file --since 7d        # files touched most / 最常動的檔
clio activity --by command --since 30d    # commands run most / 最常跑的指令
clio list --touched src/auth.ts           # sessions that edited a file / 編輯過某檔的 session
clio search "panic" --ran "go test"       # matches from sessions that ran a command
```

### `clio usage` — token usage / token 用量

Session-level token usage from the same indexed files, sectioned **per
source** — token counts from different tools use different tokenizers and are
not comparable, so no cross-source grand total is ever printed. No dollar
amounts anywhere: raw token counts only. Only `--by session` rows can be
opened directly (`clio show <uuid>`); project/model rows show a drill-down
command instead. Sessions indexed before this feature need a one-time
backfill: `clio index --full`.

各 session 的 token 用量，**按來源分節**——不同工具的 tokenizer 不同、數字
不可互比，因此永遠不會印跨來源總和。全程只有原始 token 數、沒有任何金額。
只有 `--by session` 的列可直接 `clio show <uuid>` 開啟；project/model 列
改附 drill-down 指令。升級前索引的 session 需一次性回填：`clio index --full`。

| Flag | English | 中文 | Default |
|------|---------|------|---------|
| `--by` | Group by `session`\|`project`\|`model` | 分組方式 | `session` |
| `--since` | Only sessions active since | 期間起點 | — |
| `--project` | Filter by project path prefix | 依專案前綴過濾 | — |
| `--source` | One source, or `all` | 來源過濾 | default source |
| `--quota` | Show last-observed quota snapshots | 顯示額度快照 | off |
| `--model` | Only sessions with usage attributed to this model | 依模型過濾 | — |

```bash
clio usage --since 7d                     # top sessions by tokens / 最燒 token 的 session
clio usage --by project --since 30d       # per-project totals / 各專案用量
clio usage --quota                        # last-observed quota snapshots / 額度快照
```

`--quota` prints **last-observed** rate-limit snapshots extracted from session
files (currently only Codex persists these). They are never live readings:
every line shows its observation age, and a snapshot older than its own window
— or whose reset time has passed — renders as STALE. Quota data is CLI-only
and never exposed over MCP. A `[stale]` marker on usage rows means the values are
not current: the file's last usage scan failed, or an older clio counted Claude
Code usage once per transcript line, so the total may be overstated. The next
index recomputes both from the transcript; a session whose transcript was
deleted or emptied, or lies outside the indexed directories, keeps the marker.

`--quota` 印的是從 session 檔抽出的**最後觀測**額度快照（目前只有 Codex 會
落盤）。它永遠不是即時數據：每行都標觀測時間，超過自身窗口或重置時間已過
的快照會標 STALE。額度資料只在 CLI 顯示、永不經 MCP 暴露。用量列上的
`[stale]` 代表數值不是最新的：該檔最近一次 usage 掃描失敗，或是舊版 clio 把
Claude Code 用量按逐字稿行數重複計算，合計可能偏高。兩者都會在下一次索引時從逐字稿
重算；逐字稿已刪除、被清空，或不在索引範圍內的 session 會一直帶著此標記。

### `clio prune-raw` — reclaim space / 回收空間

Blank stored `raw_json` (used only by `clio show --format raw|json`) for OLD
sessions whose raw form is **restorable** from the source file. This is a
reversible cache eviction — `clio index --full` re-derives the raw form (with a
raw-retention window set, run `clio config raw-retention off` first) — so
search, content, token usage, and activity data are untouched. Only sessions
whose indexed snapshot still matches the on-disk file (size+mtime+offset, and a
verified — not aborted — ingest) are pruned; anything unverifiable is skipped
and counted by reason. Space is freed inside the DB immediately but the file
shrinks on disk only with `--vacuum` (or a later VACUUM).

清空舊 session 的 `raw_json`（只有 `clio show --format raw|json` 用到），前提是
其原始檔還在、可還原——這是**可還原的快取驅逐**（`clio index --full` 會重建；若設了 raw-retention，先 `clio config raw-retention off`），
搜尋、內容、token 用量、活動資料都不動。只 prune「索引快照仍與磁碟檔一致
（size+mtime+offset 且非中止的 ingest）」的 session；無法確認的一律跳過並依原因
計數。空間在 DB 內立即釋放，但檔案要 `--vacuum`（或之後 VACUUM）才會縮小。

| Flag | English | 中文 | Default |
|------|---------|------|---------|
| `--older-than` | Prune sessions older than this (14d, 30d, 12h, YYYY-MM-DD) | 早於此的 session | required |
| `--dry-run` | Report only; write nothing (wins over --vacuum) | 只報告不寫入 | off |
| `--vacuum` | VACUUM after pruning to shrink the file | prune 後 VACUUM 縮檔 | off |
| `--source` | One source, or `all` | 來源過濾 | default source |
| `--project` | Only sessions under this project prefix | 依專案前綴過濾 | — |

```bash
clio prune-raw --older-than 30d --dry-run     # preview / 預覽
clio prune-raw --older-than 30d --vacuum      # prune + shrink on disk / 回收
clio index --full                             # restore raw form (if raw-retention is set: clio config raw-retention off first) / 還原（若設了 raw-retention，先 off）
```

After upgrading, a session becomes prunable only once a `clio index --full` has
re-validated it (existing rows are fail-closed until then). `clio show
--format raw|json` on a pruned session prints a note and the restore command
instead of blank lines; `--format markdown` is unaffected.

升級後，session 要先經一次 `clio index --full` 重新驗證才可 prune（既有列在此前
一律 fail-closed）。prune 過的 session 跑 `clio show --format raw|json` 會印提示與
還原指令而非空行；`--format markdown` 不受影響。

### `clio forget` — delete chosen sessions / 刪除指定的 session

Deletes one session, or every indexed session of a project, from the index together with
its subagents, and keeps it out of later index runs, `--full` included. It lists what
would be deleted and asks first. Transcripts are never touched; when one still exists the
command says so. If the transcript is already gone, clio has the only copy and deleting
it cannot be undone.

With `--project`, some sessions are left alone and listed, all of them, and counted again
at the end: those whose project clio could only guess because the transcript names no
folder, and those indexed by v0.26.1 or older whose transcript and stored raw events were
both gone at the upgrade, so that nothing confirms the project. Forget these by their id.
A Codex session without any id cannot be forgotten.

Codex subagents go with their session too, except those indexed by v0.26.1 or older whose
file was already gone at the upgrade. The missing link also leaves their children (the
original session’s grandchildren) in the index. If clio is temporarily unable to verify
parents, it reports how many Codex sessions might be subagents. Once the files are readable,
the next index pass removes confirmed descendants of forgotten sessions.

A Claude Code subagent is recognized by the `subagents` folder it is in and the session its
content names. A subagent file that lies directly in the project folder is a session of its
own: forget it by its id. One whose content names another subagent instead of the session
can be indexed again after that subagent alone was forgotten.

從索引刪掉一個 session，或某個專案所有已索引的 session，連同子代理；之後的索引（含
`--full`）也不會再收回來。會先列出要刪的內容再詢問。逐字稿不會動，還在的話會告訴你。
逐字稿已經不在時，clio 手上是唯一一份，刪掉就無法復原。

`--project` 會略過以下 session，全部列出來，最後再說一次有幾個：逐字稿沒有記錄資料夾、
專案路徑只能用猜的；以及 v0.26.1 或更舊版本索引、升級時逐字稿與儲存的原始事件都已不在，
沒有東西能佐證專案的。要刪的話用它的 id。完全沒有 id 的 Codex session 無法刪除。

Codex 的子代理也會一起刪。例外：v0.26.1 或更舊版本索引、升級時檔案已不在的，查不到它的
母對話，不會跟著刪，它底下的孫代理也會留下。若暫時無法確認父對話，clio 會列出可能是
子代理的 Codex session 數量。檔案恢復可讀後，下次索引會刪除確認屬於已忘掉對話的後代。

Claude Code 的子代理靠所在的 `subagents` 資料夾和內容寫的 session 辨認。直接放在專案資料夾裡的
子代理檔算獨立的 session，要用它自己的 id 忘掉。內容寫的是另一個子代理而不是 session 的，
在只忘掉那個子代理之後，可能會再被收錄。

| Flag | English | 中文 |
|------|---------|------|
| `--project <path>` | Every indexed session of this path and anything beneath; later sessions there are indexed as usual | 這個路徑（含底下）所有已索引的 session；之後的新 session 照常索引 |
| `--dry-run` | List only | 只列出 |
| `--yes`, `-y` | Do not ask (needed without a terminal) | 不詢問（沒有終端機時必須加） |
| `--vacuum` | Rebuild the database file so no deleted conversation text stays in it; also works on its own afterwards. Needs free disk space of up to about twice the size of the index | 重整資料庫檔，讓刪掉的對話文字不留在檔案裡；也可以事後單獨跑。需要的磁碟空間最多約為索引大小的兩倍 |
| `--list` | Ids of forgotten sessions | 列出已忘掉的 session id |
| `--undo <id>` | Let a session (full id) be indexed again, if its transcript still exists | 讓某個 session（完整 id）可以再被索引，前提是逐字稿還在 |

```bash
clio forget 3f2a91c0 --dry-run             # preview / 預覽
clio forget 3f2a91c0 --vacuum              # one session, and clean the file / 一個 session，並清乾淨檔案
clio forget --project ~/Projects/secret    # a whole project / 整個專案
```

Not covered: text of the session that another session quotes, such as an agent's `clio
search` output. Usage totals drop by what the session used. clio keeps ids and timestamps,
including Codex subagent ids paired with the forgotten conversation id.
It also retains the random ids of the session's calls to clio's own MCP tools, and the
account's last quota reading, neither of which is conversation text. A clio older than
this command does not know the list and would index a forgotten session again. Stop `clio mcp` (Claude Code)
first; the command refuses while it runs.

不包含：其他 session 引用過的內容（例如代理跑 `clio search` 的輸出）。用量總計會減少。clio 會保留 id 與時間，
包括 Codex 子代理的 id，以及它們各自屬於哪個已忘掉的對話。還會留下該 session 呼叫 clio 自己的 MCP 工具
時的隨機 id，以及帳號最後一次的額度讀數，兩者都不是對話文字。沒有這個指令的舊版 clio 不認得
這份名單，會把忘掉的 session 再收回來。
要先停掉 `clio mcp`（Claude Code），執行中會拒絕。

### `clio config raw-retention` — keep raw_json for a rolling window / 滾動保留 raw_json

Set once, and clio keeps `raw_json` only for sessions whose last activity is
inside the window: every ingest (index, `--full`, MCP, watcher) stores older
sessions without it, and `clio index` blanks sessions that aged past it, with the
same restorability checks as `clio prune-raw`. While `clio mcp` is running,
`clio index` does nothing; the MCP leader runs the same sweep once when it starts,
so MCP-only use is covered. Search, content, usage and
activity data are untouched. The window rolls, so a date is rejected. The file
shrinks on disk only with `clio prune-raw --vacuum`. A stored value that no
longer parses is treated as off (raw kept); `clio index` and `clio doctor` warn.

設定一次後，clio 只為「最後活動在視窗內」的 session 保留 `raw_json`：每次 ingest
（index、`--full`、MCP、watcher）寫入較舊的 session 時就不存，`clio index` 結尾也會把
之後才變舊的 session 清空（可還原檢查與 `clio prune-raw` 相同）。`clio mcp` 執行中時
`clio index` 不做任何事；改由 MCP leader 每次啟動時清一次，只用 MCP 的人同樣涵蓋。搜尋、內容、用量、
活動資料都不動。視窗會滾動，所以不接受日期。檔案要 `clio prune-raw --vacuum` 才會縮小。
存的值若無法解析就當作關閉（保留 raw），`clio index` 與 `clio doctor` 會警告。

```bash
clio config raw-retention          # print the window, or off / 印出目前設定或 off
clio config raw-retention 14d      # keep 14 days / 保留 14 天
clio config raw-retention off      # turn off / 關閉
clio index --full                  # after off: restore raw_json / 關閉後還原 raw_json
```

### `clio index` — (re)build the index / 建立索引

| Flag | English | 中文 |
|------|---------|------|
| `--full` | Force a full re-index instead of incremental | 強制從頭重建（而非增量） |
| `--purge-missing` | Delete indexed sessions whose transcript no longer exists (kept by default); refused when many went missing within 24h (inclusive) of each other | 刪除逐字稿已不存在的已索引 session（預設保留）；24 小時內（含）大量消失時會拒絕 |
| `--force` | With `--purge-missing`: delete even then | 搭配 `--purge-missing`：仍照樣刪除 |

```bash
clio index            # incremental / 增量
clio index --full     # rebuild from scratch / 從頭重建
```

### `clio file-history <path>` — who touched this file / 誰動過這個檔

```bash
clio file-history internal/search/rank.go          # sessions that read/edited it, newest first / 讀過或改過它的 session，最新在前
clio file-history internal/search/rank.go --since 30d --limit 5
```

```
clio — past sessions that touched /Users/lin/Herd/clio/internal/search/rank.go
  - 2026-09-06 10:36  https://github.com/thedotmack/claude-mem 看一下這個 repo 專案與我的 cl… (a11f08b2)  Read
(Details: clio show <id>, or the clio MCP read_session tool.)
```

EN: exact path match (relative paths resolve against the working directory); subagent
activity rolls up to the parent session; prints nothing (exit 0) when the file has no
indexed history. With `--hook` it reads a Claude Code PreToolUse payload from stdin
instead and answers in hook JSON — that is what `install-hook` registers.

中文：路徑精確比對（相對路徑以工作目錄解析）；子代理的活動併到父 session；檔案沒有索引
紀錄時不印任何東西（exit 0）。加 `--hook` 時改從 stdin 讀 Claude Code 的 PreToolUse
payload、以 hook JSON 回答——`install-hook` 註冊的就是這個形式。

### Other commands / 其他指令

```bash
clio setup            # install-mcp + install-hook in one step / 一步完成 install-mcp ＋ install-hook
clio setup --no-file-context   # ...with the recall hook only (also removes a file-history hook installed earlier) / 只裝 recall hook（並移除先前裝的 file-history hook）
clio setup --uninstall         # remove the MCP server and both hooks (keeps your data) / 移除 MCP 與兩個 hook（不刪資料）
clio install-mcp      # index + register MCP in ~/.claude.json / 索引並註冊 MCP
clio uninstall-mcp    # remove clio from ~/.claude.json (keeps your data) / 移除整合（不刪資料）
clio recall           # recent-activity digest, headed by the last session's closing message / 近況摘要，開頭是上一個 session 的收尾訊息
clio recall --tail-runes 0            # ...without that closing-message section / 不要收尾訊息那一節
clio install-hook     # opt in: recall at SessionStart + file-history before each Read / 啟用：開場 recall ＋ 讀檔前的 file-history
clio install-hook --no-file-context   # recall hook only (also removes a file-history hook installed earlier) / 只裝 recall hook（並移除先前裝的 file-history hook）
clio uninstall-hook   # remove both clio hooks / 移除 clio 的兩個 hook
clio doctor           # diagnose paths, DB integrity, ingest health / 健康檢查
clio mcp              # run the stdio MCP server (Claude Code launches this) / 跑 MCP server（通常由 Claude Code 啟動）
```

When the hook runs after a compaction (`source: compact`), `recall` first quotes what you typed in that conversation, verbatim: your first request and your latest messages, at most 3,000 characters, each long one cut and marked. It reads them from the session transcript, so it works even when the index lags; indexed messages carry the `seq` that MCP `read_session` takes. Slash commands, tool results, agent messages and compaction summaries are left out. A repeated message is listed once. A message that contains terminal control codes is not quoted, because they can keep a secret from being redacted; the same goes for the common spelled-out forms, such as `\u001b[31m`, but not for every possible spelling. Neither is a message over 1 MB. A line says how many were left out. When the digest leaves too little room (under 1,200 characters), nothing is quoted. On every start, the previous session's closing message is replaced by `(not shown: may contain a secret)` if it contains such codes, or if a `[REDACTED:…]` marker is directly followed by an ASCII letter, a digit or one of `@ # $ % ^ + ~`, with or without `?` or `!` in between, or a `[REDACTED:secret]` marker by spaces and a quotation mark: that can be the rest of a secret. Other punctuation after a marker is fine, and so is a sentence that ends there in `?` or `!`. A secret that redaction does not recognize, such as a token with a letter joined to its front, is not caught here either: you see what `clio search` shows.

壓縮後觸發時（`source: compact`），`recall` 會先逐字引用你在這個對話裡打的訊息：第一則請求與最近幾則，最多 3,000 字，過長的會截斷並標明。內容讀自 session 逐字稿，索引落後也能用；已索引的訊息附 `seq`，可直接給 MCP `read_session`。slash command、工具結果、agent 訊息與壓縮摘要不引用。內容重複的訊息只列一次。含終端機控制碼的訊息不引用，因為控制碼可能讓機密躲過遮蔽；常見的字面寫法（例如 `\u001b[31m`）也一樣，但不保證涵蓋所有寫法。超過 1 MB 的訊息也不引用。會有一行說明略過幾則。摘要留下的空間太少（不到 1,200 字）時，整節不印。每次開場時，上一個 session 的收尾訊息若含這類控制碼，或 `[REDACTED:…]` 標記後面緊貼英文字母、數字或 `@ # $ % ^ + ~` 其中之一（中間隔著 `?`、`!` 也算），或 `[REDACTED:secret]` 標記後面隔著空白接引號（這些都可能是機密的後半段；標記後接其他標點、或句子以 `?`、`!` 結尾都不算），就改印 `(not shown: may contain a secret)`。遮蔽規則本來就認不出的機密（例如前面黏著字母的 token）這裡同樣擋不住，看到的和 `clio search` 一樣。

In hook mode `file-history` answers each file once per conversation (each subagent counts separately); the markers live in `hook-seen/` beside the database and expire after 7 days.

hook 模式下 `file-history` 同一對話同一檔只回答一次（子代理各自計算）；標記放在資料庫旁的 `hook-seen/`，7 天後過期。

`clio doctor` example / 範例:

```
[ok  ] claude projects dir    /Users/lin/.claude/projects
[ok  ] db integrity           ok
[ok  ] fts index              32057 messages / 32057 fts rows
[ok  ] raw retention          off
[ok  ] ingest coverage        301 files on disk, 301 tracked
[ok  ] db size                db 342.0 MB, ~2.5x source
```

A `compressed transcripts` line appears when Codex has compressed old conversations to `rollout-*.jsonl.zst` (an option that is off by default). clio cannot read those files. For the ones not in the index, or that may have changed after they were last indexed, the line is a warning: run `zstd -d <file>`, which keeps the compressed file, then `clio index`. Conversations fully indexed before they were compressed stay searchable, but `clio index --purge-missing` would drop them. A conversation that may have changed can turn out to hold nothing new, for example when Codex stopped in the middle of a line. clio does not look inside compressed files, so it can also list a subagent of a conversation you removed with `clio forget`; `clio index` still leaves it out.

Codex 把舊對話壓縮成 `rollout-*.jsonl.zst` 時（這個選項預設關閉），會多一行 `compressed transcripts`。clio 讀不了這種檔案。還沒進索引、或上次索引後可能又有新內容的，會列為警告：先跑 `zstd -d <檔案>`（會保留壓縮檔），再跑 `clio index`。壓縮前就完整索引過的對話仍然搜得到，但 `clio index --purge-missing` 會把它們刪掉。列為可能有改動的對話，解壓後不一定有新內容，例如 Codex 停在一行寫到一半時。clio 不看壓縮檔的內容，所以也可能列出你用 `clio forget` 移除的對話底下的子代理；`clio index` 仍然不會收錄它。

### Antigravity CLI (agy)

EN:
`--source antigravity` searches and browses Google Antigravity CLI history. It is
opt-in for display: without `--source`, searches and listings return no Antigravity
session (`clio show` and the MCP `read_session` still open one when given its full
id). Indexing is automatic: when `~/.gemini/antigravity-cli/brain` exists, clio
indexes it the next time it indexes (`clio index`, a search, or a running
`clio mcp`), with or without `--source`. The source is looked for
once when a clio process starts, so after installing `agy` restart Claude Code (or
any running `clio mcp`) before expecting its history. clio reads each conversation's
`.system_generated/logs/transcript_full.jsonl` there, plus a temporary copy of
`~/.gemini/antigravity-cli/conversation_summaries.db` (and its `-wal`) for the
project path and title; it writes to neither. `clio recall` and
`clio file-history` cover Claude Code only.

```bash
clio search "race" --source antigravity
clio list --source antigravity
clio activity --by file --source antigravity
clio usage --source antigravity
```

Token usage is the sum of `input_tokens`, `cache_read_tokens` and
`output_tokens` over the model's response steps, counted once per `response_id`
(the later one wins) and grouped by model. `input_tokens` does not include cache
reads, so the total is input + output + cache read; `agy` reports no cache
creation. Whether `output_tokens` includes thinking tokens is not known.

Known limits:

- Tested only on macOS with `agy` 1.6.4. Windows and Linux are untested; on
  Windows the project path stays empty.
- `agy` shortens long tool outputs in the transcript, so their middle cannot be
  searched. Its notice in the stored result (`clio show`) names the file that
  holds the full output, under the conversation's `.system_generated/steps/`.
  clio does not read that file, and not every step has one.
- Subagent conversations are not linked to their parent.
- Image attachments, conversations longer than the captured samples (about
  280 KB of transcript) and conversations `agy` has compacted have not been tested.
- The project path is empty when the summaries database has no row for the
  conversation, or cannot be read (including when it and its `-wal` exceed 64 MiB).
- While a conversation is running, the index lags behind it. The target is within
  45 seconds when the transcript changes every 2 seconds or less often. With
  continuous writes several times a second, a long transcript is indexed only
  once the writing pauses.
- Results of clio's own MCP calls made from `agy` are not indexed.
- The title written by the model is not used when the conversation contains
  `<private>`, has a line clio could not read, is missing its beginning, or ends
  in a line still being written. The title then comes from your first message.

中文：
`--source antigravity` 用來搜尋、瀏覽 Google Antigravity CLI 的歷史。它在顯示上是
opt-in：不帶 `--source` 時，搜尋與列表不會回傳 Antigravity session（`clio show` 與
MCP 的 `read_session` 拿到完整 id 時仍會打開它）。索引則是自動的：只要
`~/.gemini/antigravity-cli/brain` 存在，clio 下一次做索引時（`clio index`、搜尋、或執行中的 `clio mcp`）就會索引它，
不論有沒有帶 `--source`。clio 只在行程啟動時找一次這個來源，所以裝好 `agy` 之後，要先重開 Claude
Code（或任何執行中的 `clio mcp`）才會看到它的歷史。clio 讀取其中每段對話的
`.system_generated/logs/transcript_full.jsonl`，專案路徑與標題則來自
`~/.gemini/antigravity-cli/conversation_summaries.db`（含 `-wal`）的暫時副本；兩者
都不寫入。`clio recall` 與 `clio file-history` 只涵蓋 Claude Code。

token 用量是模型回覆步驟的 `input_tokens`、`cache_read_tokens`、`output_tokens`
加總，同一個 `response_id` 只算一次（取較後者），按模型分組。`input_tokens` 不含
cache read，所以總量是 input + output + cache read；`agy` 不回報 cache creation。
`output_tokens` 是否包含 thinking token 不明。

已知限制：

- 只在 macOS 與 `agy` 1.6.4 實測。Windows 與 Linux 未測試；Windows 上專案路徑會是
  空的。
- `agy` 會在逐字稿裡截短很長的工具輸出，中段搜尋不到。儲存的結果（`clio show`）
  保留它的提示，指出完整輸出的檔案在該對話的 `.system_generated/steps/` 之下。
  clio 不讀那個檔，而且不是每個步驟都有。
- subagent 對話不會連結到父對話。
- 圖片附件、比擷取樣本更長（逐字稿約 280 KB 以上）或被 `agy` 壓縮過的對話未測試。
- 摘要資料庫沒有該對話的列、或資料庫讀不到（含它與 `-wal` 合計超過 64 MiB）時，
  專案路徑為空。
- 對話進行中索引會落後。目標是逐字稿每 2 秒或更久變動一次時在 45 秒內；每秒多次
  持續寫入時，長逐字稿要等寫入停下才會索引。
- 從 `agy` 呼叫 clio 自己的 MCP 查詢，結果不索引。
- 對話含 `<private>`、有 clio 讀不懂的行、開頭遺失、或檔尾有還沒寫完的行時，不採用
  模型寫的標題，改用你的第一則訊息。

---

## 5. How indexing stays current / 索引如何保持最新

EN:
- **MCP server running** (Claude Code open): a file watcher live-ingests new
  activity; nothing to run manually.
- **MCP server not running**: each CLI command does a quick incremental catch-up
  before querying. Run `clio index` to force one; `clio index --full` rebuilds.
- **Messages typed while Claude Code is working** are indexed as your messages, in
  the place Claude received them (their time is when you typed them). Only what a
  person typed is taken; task notifications and messages from other agents that
  share that transcript shape are not. If the transcript also holds a user event
  for the same message it is stored once; two messages with the same words both
  stay. Sessions indexed by an older clio gain these messages only with
  `clio index --full`: quit running Claude Code sessions first (an older `clio mcp`
  still running would keep skipping them), and with a raw retention set, note that
  `--full` behaves as described under `clio config raw-retention`. A session whose
  transcript has been deleted cannot be backfilled. A full re-index renumbers the
  messages of a session that gains some.
- Words of 1–2 characters, which most Chinese words are, are looked up in the index
  too. A search for only such words lists the newest first. On a large index,
  a word that is common in tool output but rare in conversation can still take several
  seconds. With `OR`, and when no message has all the words, only the newest 5,000
  messages are checked for them.
- A Chinese sentence typed without spaces is searched as typed first. If no word
  of the search matches, `clio search` and the MCP `search` tool split it into three-character pieces and list
  the messages with the most pieces first, marked as partial matches. Put it in double
  quotes to keep it whole. The TUI does not split.
- After upgrading from 0.30.0 or older, such searches give the same results but stay as
  slow as before until older messages have been prepared. Restart Claude Code: the new
  `clio mcp` then does it in the background. If no `clio mcp` is running, `clio index`
  does it at once, and other commands do a little each time.
- `clio ask` extracts terms from your question and deliberately drops a lone CJK
  character (too broad to be useful evidence), so a single-character ask finds
  nothing — use `clio search` for single-character lookups.

中文：
- **MCP server 執行中**（Claude Code 開著）：file watcher 即時 ingest 新活動，不用手動跑。
- **MCP server 沒在跑**：每個 CLI 指令查詢前會做快速增量補抓。可用 `clio index` 強制；
  `clio index --full` 從頭重建。
- **Claude Code 忙碌時你打的訊息**會當作你的訊息索引，位置是 Claude 收到它的地方（時間
  是你打字的時間）。只收人打的；逐字稿裡同一種格式的任務通知與其他 agent 的訊息不收。
  同一則若另有 user 事件只存一筆；文字相同的兩則訊息都保留。舊版 clio 索引過的 session
  要 `clio index --full` 才會補上：先結束執行中的 Claude Code（仍在跑的舊版 `clio mcp`
  會繼續略過它們）；有設 raw retention 時，`--full` 的行為見 `clio config
  raw-retention`。逐字稿已刪除的 session 補不回來。補上訊息的 session，完整重建後訊息
  編號會重排。
- 1–2 個字的詞（多數中文詞都是）也用索引查。整個搜尋都是這種詞時，結果新的在前。
  索引很大時，搜尋工具輸出裡常見、對話裡少見的詞，仍可能要好幾秒。用 `OR`、或沒有
  訊息同時含所有詞時，這種詞只查最新的 5,000 則訊息。
- 沒有空格的中文句子會先照原樣搜。整個搜尋沒有一個詞找得到時，`clio search` 與 MCP 的 `search` 會把它拆成
  三個字一段，符合最多段的訊息排前面，並標明是部分符合。加上雙引號就不拆。TUI 不會拆。
- 從 0.30.0 或更舊的版本升級後，舊訊息處理完之前，這種搜尋結果一樣，但和以前一樣慢。
  請重開 Claude Code，新的 `clio mcp` 會在背景處理；沒有 `clio mcp` 在跑時，
  `clio index` 會一次處理完，其他指令則每次處理一點。
- `clio ask` 從問題抽取關鍵詞時會刻意丟棄單一漢字（範圍太廣、不構成有用證據），所以
  單字的 ask 查不到東西——單字查詢請用 `clio search`。

---

## 6. Multiple sessions at once / 多個 session 同時開

EN: You can open multiple Claude Code windows/tabs at the same time; each runs its
own `clio mcp` and all work. One instance is elected leader (via an OS-`flock`
lease) and runs the watcher; the others share the same index and serve reads from
a read-only connection. If the leader exits, another takes over automatically. No
action needed.

中文：你可以同時開多個 Claude Code 視窗/分頁，每個都跑自己的 `clio mcp` 且全部正常。
其中一個會被選為 leader（用 OS-`flock` lease）負責 watcher，其餘共享同一份索引、
以唯讀連線服務查詢。leader 關掉時別人自動接手。你不用做任何事。

---

## 7. Data & privacy / 資料與隱私

EN:
- DB at `~/Library/Application Support/clio/db.sqlite` (macOS) or
  `~/.local/share/clio/db.sqlite` (Linux), `0600` permissions.
- Read-only against `~/.claude/projects/`; your original files are never modified.
  The same holds for Codex and [Antigravity CLI](#antigravity-cli-agy) files.
- Secret patterns (API keys, tokens, private keys, `.env` lines) are redacted at
  ingest, in both searchable text and the stored raw event. A secret that terminal
  control codes split or sit against (a token with a colour code in the middle of it,
  for example) is not recognised.
- `<private>…</private>` in a prompt or a file Claude reads removes the whole
  element (content included) from the index — searchable text, stored raw event
  and session title. Claude Code still saw it; the transcript file is untouched.
  Literal open/close pairs inside one message, nesting allowed; already-indexed
  sessions need `clio index --full`.
- The SessionStart hook injects the previous session's closing message verbatim
  (not a summary; `clio recall --tail-runes 0` disables that section) and the
  PreToolUse hook injects session titles; both come from your own index only.
  After a compaction the SessionStart hook also quotes your own messages from that
  conversation's transcript, redacted as at ingest.
- [`clio forget`](#clio-forget--delete-chosen-sessions--刪除指定的-session) deletes chosen
  sessions from the index and keeps them out; no conversation text of theirs is kept.
- All local; no telemetry, no cloud sync.
- `setup`/`install-mcp`/`install-hook`/`uninstall-*` *do* rewrite `~/.claude.json` /
  `~/.claude/settings.json` (read-modify-atomic-write, with a `.bak` of the
  pre-mutation content — see above). Values are preserved exactly, including
  integers and decimals written by other tools, but re-serializing a JSON
  object always sorts its keys alphabetically, so unrelated top-level (and
  nested-object) keys may appear reordered after a mutation even though
  their values are untouched.

中文：
- DB 位於 `~/Library/Application Support/clio/db.sqlite`（macOS）或
  `~/.local/share/clio/db.sqlite`（Linux），權限 `0600`。
- 對 `~/.claude/projects/` 唯讀；絕不修改你的原始檔。Codex 與
  [Antigravity CLI](#antigravity-cli-agy) 的檔案也一樣。
- ingest 時遮蔽機密（API key、token、private key、`.env` 行），可搜尋文字與儲存的
  原始事件都會處理。被終端機控制碼切開或緊貼的機密（例如中間夾著顏色碼的 token）
  認不出來。
- prompt 或 Claude 讀到的檔案裡的 `<private>…</private>` 會把整個元素（含內容）從索引
  拿掉——可搜尋文字、儲存的原始事件與 session 標題。Claude Code 本身還是看過；逐字稿檔
  不動。限同一則訊息內的字面開閉標籤，可巢狀；已索引的 session 要 `clio index --full`。
- SessionStart hook 注入的是上一個 session 收尾訊息的原文（不是摘要；`clio recall
  --tail-runes 0` 可關掉那一節），PreToolUse hook 注入的是 session 標題；都只來自你自己
  的索引。
  壓縮後 SessionStart hook 另外會引用該對話逐字稿裡你自己打的訊息，遮蔽方式同 ingest。
- [`clio forget`](#clio-forget--delete-chosen-sessions--刪除指定的-session) 可從索引刪掉指定的
  session 並不再收回；不保留它的任何對話文字。
- 全部本機；無遙測、無雲端同步。
- `setup`/`install-mcp`/`install-hook`/`uninstall-*` **會**改寫 `~/.claude.json` /
  `~/.claude/settings.json`（read-modify-atomic-write，並保留改動前內容的
  `.bak`，見上）。數值本身會完整保留（含其他工具寫入的大整數與小數），但
  re-serialize JSON object 時 key 一律按字母排序，所以改動後不相關的
  top-level（與巢狀 object 的）key 順序可能會變，即使其值完全沒被動到。

---

## 8. Troubleshooting / 疑難排解

| Symptom / 症狀 | Fix / 解法 |
|---|---|
| CJK/short query finds nothing / 中文或短詞搜不到 | Tool output is not searched by default; add `--include-tool-output`. / 預設不搜尋工具輸出，加上 `--include-tool-output`。 |
| clio tools not in Claude Code / Claude Code 裡沒有 clio 工具 | Run `clio install-mcp` and **restart** Claude Code; check with `/mcp`; run `clio doctor`. / 跑 `clio install-mcp` 並**重開**；用 `/mcp` 確認；`clio doctor` 檢查。 |
| Index looks stale / wrong / 索引看起來舊或怪 | `clio index` (incremental) or `clio index --full` (rebuild); `clio doctor` to diagnose. / `clio index` 或 `clio index --full`；`clio doctor` 診斷。 |

---

## 9. Cheat sheet / 速查表

```bash
clio setup [--no-file-context | --uninstall]      # set up (index + MCP + hooks); --uninstall removes MCP + hooks, keeps the index
clio install-mcp                                  # index + register MCP only
clio search "<query>" [--since 7d] [--project X] [--role user|assistant] [--touched P] [--tool T] [--ran S] [--limit N] [--json]
clio ask "<question>" [--since 7d] [--project X] [--limit N] [--window N] [--max-tokens N] [--json]
clio list [--since 7d] [--project X] [--min-turns N] [--touched P] [--tool T] [--ran S] [--limit N] [--json]
clio show <uuid-or-prefix> [--format markdown|html|json|raw] [--output <file>] [--no-tool-output]
clio activity --by file|command|tool|pattern|url [--since 7d] [--project X]
clio index [--full]                              # (re)index manually
clio config raw-retention [14d|off]              # rolling raw_json retention (restore: clio config raw-retention off, then clio index --full)
clio forget <id> | --project X [--dry-run] [--yes] [--vacuum]   # delete from the index and keep out (--list, --undo <id>)
clio recall [--tail-runes N]                     # recent-activity digest (current project), headed by the last session's closing message
clio file-history <path> [--since 7d] [--limit N] # sessions that touched a file, newest first
clio doctor                                      # health check
clio uninstall-mcp                               # remove MCP integration
clio install-hook [--no-file-context] / uninstall-hook   # opt in/out of the SessionStart recall + PreToolUse file-history hooks
```
