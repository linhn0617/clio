# clio

在本機全文搜尋你的 Claude Code 對話歷史：你在終端機查，Claude 透過 MCP 查。查到的是對話本身的摘錄，並標明出自哪個 session。clio 不呼叫任何 LLM，索引留在你自己的電腦上。

**Claude Code 預設 30 天後刪除逐字稿；clio 索引過的內容之後仍然搜得到。** [運作方式與移除方法](#claude-code-刪掉舊逐字稿時)

另見[和同類工具的比較](#clio-和同類工具的比較)。

[English](./README.md) | 繁體中文

[![Listed on mcpservers.org](https://mcpservers.org/badge.svg)](https://mcpservers.org/servers/linhn0617/clio)
[![clio MCP server](https://glama.ai/mcp/servers/linhn0617/clio/badges/score.svg)](https://glama.ai/mcp/servers/linhn0617/clio)
[![Go Reference](https://pkg.go.dev/badge/github.com/linhn0617/clio.svg)](https://pkg.go.dev/github.com/linhn0617/clio)
[![codecov](https://codecov.io/gh/linhn0617/clio/branch/main/graph/badge.svg)](https://app.codecov.io/gh/linhn0617/clio)

![在終端機執行 clio：索引三個 session，接著 search、ask、list](./docs/demo/demo.gif)

clio 把 Claude Code 的 session 檔（`~/.claude/projects/*.jsonl`）索引進本機的 SQLite + FTS5 資料庫，提供兩條介面：

- **CLI** —— `clio search` / `clio ask` / `clio list` / `clio show`，跨所有專案搜尋、提問、閱讀過去的對話，`clio usage` 看各 session/專案/模型的 token 用量，或用 `clio tui` 開互動式儀表板
- **MCP server** —— 讓 Claude Code 在 session 內反查自己的歷史（「上週我們討論了什麼？」、「那個 bug 之前怎麼修的？」）

本機優先（local-first）、對 `.claude` 資料唯讀，絕不寫入你原始的 session 檔。

clio 也能索引 OpenAI Codex CLI（`~/.codex/sessions/`）與 Google Antigravity CLI（`agy`）的歷史。兩者在顯示上是 opt-in：帶 `--source` 才會出現在結果裡。索引則是自動的：只要目錄存在，clio 下一次做索引時（`clio index`、搜尋、或執行中的 `clio mcp`）就會索引它，不論有沒有帶 `--source`。針對 `agy`，clio 讀取 `~/.gemini/antigravity-cli/brain/*/.system_generated/logs/transcript_full.jsonl` 與 `~/.gemini/antigravity-cli/conversation_summaries.db`（含其 `-wal` 檔），兩者都不寫入；資料庫是先暫時複製到 clio 自己的資料目錄再讀副本。涵蓋與不涵蓋的範圍見[使用教學](./docs/USAGE.md#antigravity-cli-agy)。

📖 **完整使用教學（中英對照）：** [docs/USAGE.md](./docs/USAGE.md)

## 為什麼不直接用 `grep`？

你當然可以 `grep ~/.claude/projects/*.jsonl` —— 但這正是 clio 想做得更好的事：

- **跨 session 的記憶。** 全新的 Claude Code session 看不到過去的對話；clio 給 Claude（和你）一份涵蓋所有專案、所有對話的可搜尋索引，不只是當下開著的那個。
- **依相關性排序。** 多數查詢依相關性（BM25）與近期程度排序，你要找的那段會浮到最前面 —— 而不是把每一行含到那個字的都照檔案順序丟出來。（1–2 字的極短查詢，例如部分中文詞，會退回依時間排序的子字串掃描。）
- **是訊號，不是雜訊。** tool output（檔案傾印、指令輸出）預設排除、snippet 也會裁剪，所以你 —— 還有 Claude 的 context —— 拿到的是相關的幾行，不是好幾 MB 的 JSONL。
- **精準命中那一個 session。** session 用 id 或不會混淆的前綴解析，你打開的就是你要的那個 —— 不是剛好含到那串字的某個檔。

## clio 和同類工具的比較

能讓你和 coding agent 回頭查過去 session 的工具不只一個。claude-mem 和 engram 主要搜尋從 session 整理出來的筆記；clio、agentsview、cass、claude-history 搜尋的是對話本身，四者有不少共通點：都能在本機做關鍵字搜尋、不必下載模型，也都能讓 agent 搜尋後再打開命中處前後的訊息。

clio 主要缺的是語意搜尋，agentsview、cass、claude-history 和 claude-mem 都有；用 clio 查詢時，用詞必須和當時寫下的文字有重疊。clio、agentsview、cass、claude-history 讓 agent 使用的方式也不同：clio 提供 MCP server，由 `clio install-mcp` 註冊到 Claude Code；agentsview 也有 [MCP server](https://agentsview.io/docs/mcp/)；cass 有 CLI，也有 [MCP server](https://github.com/Dicklesworthstone/coding_agent_session_search/blob/main/docs/SEARCH_SERVICE.md#mcp-integration)；claude-history 則是用 skill 執行它的 CLI。

| 工具 | 搜尋什麼 | 搜尋方式 | 涵蓋的 agent | 介面 |
|------|----------|----------|--------------|------|
| **clio** | 使用者與 assistant 的訊息；工具呼叫、工具輸出與 thinking 要另外指定（[詳情](#clio-索引哪些內容)） | 關鍵字 | Claude Code；Codex CLI 與 Antigravity CLI 要帶 `--source` | MCP、CLI、TUI |
| [agentsview](https://github.com/kenn-io/agentsview) | 多種 agent 的 session 歷史 | 關鍵字；開啟後可用語意 | 50 種以上，包含 Claude Code 與 Codex | 網頁介面、桌面程式、CLI、MCP |
| [claude-mem](https://github.com/thedotmack/claude-mem) | 由另一個 LLM agent 撰寫的觀察紀錄與 session 摘要，加上你的 prompt；開啟設定後可搜工具原始資料 | 關鍵字與語意 | Claude Code、Codex、Cursor、OpenCode 等 | MCP、CLI、網頁檢視器、HTTP API |
| [cass](https://github.com/Dicklesworthstone/coding_agent_session_search) | 多種 agent 的 session 歷史 | 關鍵字；安裝模型後可用語意 | 很多種，包含 Claude Code、Codex、Gemini CLI、Cursor | CLI、TUI、MCP |
| [engram](https://github.com/Gentleman-Programming/engram) | agent 存下的記憶，加上從 subagent 回報擷取的學習重點；存下的 prompt 用另一個搜尋查 | 關鍵字 | Claude Code、Codex、OpenCode、Gemini CLI 與其他 MCP client | MCP、CLI、TUI、HTTP API |
| [claude-history](https://github.com/raine/claude-history) | 使用者與 assistant 的訊息，以及工具結果；agent 在單一對話內搜尋時，還能比對工具呼叫與 thinking | 關鍵字與語意 | Claude Code、Codex、Pi、Oh My Pi | CLI、TUI |

其他工具還有一些 clio 沒有的功能，例如：

- **agentsview**：網頁介面與桌面程式，附費用與活動儀表板；支援的 agent 多出許多；可匯出 HTML；可選擇同步到 PostgreSQL 或 ClickHouse。
- **claude-mem**：由 LLM 濃縮並帶進新 session 的筆記、網頁檢視器、可選的雲端同步。
- **cass**：支援的 agent 多出許多、可跨多台電腦搜尋。
- **engram**：由 agent 刻意記下的決策，可透過 Git 或可選的雲端分享。
- **claude-history**：分支（fork）對話，以及從 TUI 直接接續（resume）；clio 是印出指令讓你貼上。

其他專案的內容依據它們 2026 年 12 月時的 README、文件與原始碼，現況請以各專案為準。

## 開始使用

**1. 安裝執行檔**

**預編譯（推薦）** —— 從 [最新 release](https://github.com/linhn0617/clio/releases/latest)（目前為 [**v0.27.1**](https://github.com/linhn0617/clio/releases/tag/v0.27.1)；macOS/Linux `amd64`+`arm64`、Windows `amd64`）下載你平台的檔案，用 `SHASUMS256.txt` 驗證後改名為 `clio`（Windows 為 `clio.exe`）並放進 `PATH`，後面的指令都以 `clio` 稱呼它：

```
# macOS（Apple silicon；Intel 用 clio-darwin-amd64）
sudo mkdir -p /usr/local/bin && sudo install -m 755 clio-darwin-arm64 /usr/local/bin/clio
# Linux（ARM 用 clio-linux-arm64）
sudo mkdir -p /usr/local/bin && sudo install -m 755 clio-linux-amd64 /usr/local/bin/clio
```

Windows：把 `clio-windows-amd64.exe` 改名為 `clio.exe`，移到 `PATH` 中的資料夾。

以前用下載的原檔名裝過 hook 的話，改名後再跑一次 `clio setup`（或 `clio install-hook`）：v0.25.0 起會把既有的 hook 指到新位置。

binary 未經簽章：macOS
首次執行可能被 Gatekeeper 擋下——到「系統設定 → 隱私權與安全性」允許，或用
`xattr -d com.apple.quarantine <clio 路徑>` 清除隔離旗標。

**或用 Homebrew**（macOS 與 Linux）：

```
brew install linhn0617/tap/clio
```

較新的 Homebrew 會拒絕載入尚未信任的 tap；出現這個訊息時，先執行 `brew trust linhn0617/tap` 再安裝一次。

**或用 `go install`：**

```
go install github.com/linhn0617/clio/cmd/clio@v0.27.1   # 或用 @latest 取得最新
```

這會把 `clio` 放進 `$(go env GOPATH)/bin`，確認該目錄在 `PATH` 裡。

**2. 設定 clio**

```
clio setup
```

它依序做三件事：
1. 從 `~/.claude/projects/` 建立完整索引（顯示進度）。
2. 只有索引成功後，才把 clio 註冊進 `~/.claude.json` —— 採 atomic 寫入、保留你其他的 MCP server，並留下改寫前版本的 `.bak` 供手動復原。
3. 在 `~/.claude/settings.json` 加入兩個 Claude Code hook（說明見下方）。只要 recall hook 的話用 `clio setup --no-file-context`（也會移除先前裝的 file-history hook）。沒有 `~/.claude` 目錄（沒裝 Claude Code）時會略過這一步；安裝後再跑一次 `clio setup`。

紀錄目錄都還不存在時（沒有 `~/.claude/projects/`，也沒有其他支援工具的目錄，例如 `~/.codex/sessions/`）會略過第 1 步，之後 Claude Code 執行中由 MCP server 建立索引。如果連 `~/.claude` 也沒有，`clio setup` 不做任何變更並以錯誤結束。

重跑是安全的：會把先前安裝留下的 hook 指到目前的 `clio`，並移除重複的項目（你自己寫的 matcher pattern，例如 `^(Read|Bash)$`，會保留，可能與預設項目重複觸發；只有另一筆不帶 `if` 或其他 clio 不寫的欄位的 clio 項目用相同的 pattern 或匹配全部（例如 `*`）時才移除）。`clio setup --uninstall` 會移除 MCP server 和 hook，索引保留。

想分開安裝的話，執行 `clio install-mcp`（第 1、2 步），需要 hook 再執行 `clio install-hook`（第 3 步）。`clio setup` 自 v0.25.0 加入；較舊的版本請執行這兩個指令。

**或用 Claude Code plugin 安裝**：不執行 `clio setup`，改由 plugin 提供 MCP server 和兩個 hook，索引自己建。兩種方式擇一，不要同時用，而且 clio 要 v0.26.0 以上（見 [plugin/README.md](./plugin/README.md)）：

```
claude plugin marketplace add linhn0617/clio
claude plugin install clio@linhn0617
clio index
```

**3. 重開 Claude Code**

接著就能問它過去的工作：

> 「上週我們做了什麼？」
> 「之前那個 auth bug 是怎麼修的？」
> 「找一下我們討論資料庫遷移的地方。」

Claude 會透過 MCP 呼叫 clio 來回答。Claude Code 開著的時候，clio 的 MCP server 會監看 `~/.claude/projects/`，自動保持索引最新。

**4.（選用）直接用 CLI**

```
clio tui                        # 互動式儀表板：搜尋／瀏覽／活動／提問
clio search "驗證 流程"          # 全文搜尋（中文 + 程式碼）
clio ask "那個 auth bug 怎麼修的"        # 針對問題的帶引用證據包（不生成）
clio list --since 7d --touched auth.ts   # 瀏覽最近 session，依活動過濾
clio show <session-id>          # 印出完整對話（markdown|json|raw）
clio show <id> --include-subagents         # ...並內嵌其 Claude Code 子代理逐字稿
clio activity --by file --since 7d        # 動過的檔／跑過的指令／用過的工具
clio search "race" --source codex          # 也索引／搜尋 OpenAI Codex CLI 歷史（opt-in；預設只看 Claude Code）
clio activity --by command --source codex  # ...Codex 的指令／檔案／工具活動也能拆解
clio search "race" --source antigravity    # Google Antigravity CLI 歷史（opt-in；已知限制見 docs/USAGE.md）
clio usage --since 30d                     # 依 session／專案／模型看 token 用量
clio recall                               # 目前專案的近況摘要（開頭是上一個 session 停在哪）
clio file-history internal/search/rank.go  # 哪些過去的 session 讀過／改過這個檔，最新在前
clio doctor                     # 健康檢查，另含 hook／MCP／lease／索引新鮮度檢查
clio doctor --quick             # 略過全庫掃描（db integrity、FTS 內容檢查、FTS bloat）；FTS 筆數比對照常執行
clio prune-raw --older-than 30d --vacuum   # 回收空間：清空可還原的舊 raw_json（用 index --full 可復原；若設了 raw-retention，先 clio config raw-retention off）
clio forget <id>                # 從索引刪掉一個 session 並不再收回（或 --project <路徑>；會先列出再詢問）
clio config raw-retention 14d   # 之後只保留最近 14 天內有活動的 session 的 raw_json，沒有時間戳的 session 也保留（還原：clio config raw-retention off，再 clio index --full）
```

之後要移除整合：`clio setup --uninstall`；只移除 MCP server 用 `clio uninstall-mcp`。

hook 讓 Claude 自動在 session 之間帶上下文。`clio setup` 會一併安裝；單獨安裝用 `clio install-hook`（`clio uninstall-hook` 移除）。兩個 hook 都註冊在 `~/.claude/settings.json`：

- **SessionStart → `clio recall`**：每個新 session 開場給專案的近期 session、檔案與指令，最前面是*上一個 session 的收尾訊息*（Claude 自己的最後一段話，原文照登、不是摘要，可能引述那個 session 當時在讀的東西；`--tail-runes 0` 可關掉這一節）。子代理做的事列在派它的主對話底下（主對話開在專案外時標「started in <路徑>」）；雜訊指令不列；以 slash command 開頭的 session 用第一句實際提問當標題，沒有再打字時用第一個帶參數的指令加參數（都沒帶參數就用指令名）。對話壓縮後，SessionStart hook 會另外逐字引用你在這個對話裡打的訊息（第一則請求與最近幾則，最多 3,000 字），讓你下過的指示不會只剩摘要。
- **PreToolUse(Read|Bash) → `clio file-history --hook`**：Claude 讀某個檔之前，先看到哪些過去的 session 動過它、什麼時候、用什麼工具。Bash 分支只在指令裡含有工作目錄底下既存的一般檔案時才觸發（最多 3 個檔，帶引號且含空白的路徑也認得；相對路徑以指令開始時的工作目錄解析，所以指令本身含 `cd` 時只認絕對路徑）；其餘 Bash 呼叫立刻退出、不開索引，除了行程啟動外零成本。檔案沒有索引紀錄、或檔案在最後一次索引紀錄之後又被改過就不注入；同一對話同一檔只注入一次；永遠不會擋住呼叫；索引暖的時候約 10 ms。重跑 `clio install-hook` 會把舊的只掛 `Read` 的安裝升級。

`clio install-hook --no-file-context` 只裝 recall hook。舊版 clio 裝過 `install-hook` 的話，再跑一次就會補上 file-history hook。

## 索引如何保持最新

- **MCP server 執行中**（Claude Code 開著）：file watcher 即時 ingest 新活動，你完全不用手動跑。
- **MCP server 沒在跑**：每個 CLI 指令查詢前會做一次快速增量補抓。隨時可 `clio index` 強制執行；`clio index --full` 從頭重建。

短查詢（1-2 個字，例如大多數中文詞）會自動 fallback 到子字串掃描，因為 trigram 索引需要 3 個字以上才能匹配。

### Claude Code 刪掉舊逐字稿時

Claude Code 會把超過 `cleanupPeriodDays`（預設 **30** 天）的 session 逐字稿從 `~/.claude/projects/` 刪掉。逐字稿被刪後，clio 仍保留該 session 已索引的副本，所以搜尋、`ask`、`show` 與用量在較舊的歷史上照常可用。若也想保留原始逐字稿，請在 `~/.claude/settings.json` 調高 `cleanupPeriodDays`（例如 `"cleanupPeriodDays": 365`）。`clio doctor` 會顯示以這種方式保留的 session 數；`clio index --purge-missing` 會把它們從索引刪除（`clio mcp` 持有索引鎖時會拒絕；24 小時內（含）大量消失時也會拒絕（相隔超過 24 小時的批次分開計算），那通常是目錄沒掛載而不是真的刪除，可加 `--force` 覆寫）。只想刪掉指定的 session，用 `clio forget`。

## clio 索引哪些內容

clio 並不是把 Claude Code 的 session 檔一字不差地收進索引。文字進入搜尋索引之前，clio 會：

- 只收檔案裡的使用者與 assistant 訊息事件，其他紀錄一律略過。Claude 工作中你送出的訊息也會索引；舊版 clio 索引過的 session 執行 `clio index --full` 即可補上；
- 只取這些事件裡的文字，不收圖片和其他附加檔案的內容；
- 遮蔽可辨識的機密，並移除 `<private>` 區塊（見[隱私](#隱私)）；
- 移除 Claude Code 寫進使用者訊息的四種區塊，條件是開標籤在行首、閉標籤在行尾：`<system-reminder>`、`<task-notification>`、`<local-command-caveat>`，以及 `<agent-message>`（內容是另一個 agent 轉來的訊息）；
- 截掉超過 64 KiB 的文字的中段，並略過 session 檔中超過 16 MiB 的單行；
- 每個工具呼叫只保留工具名稱，最多再加一個參數的開頭（例如指令的第一行，或檔案路徑；上限 200 bytes）；
- 不收 clio 自己的 MCP 工具呼叫與結果。

工具呼叫、工具輸出與 thinking 會進索引，但預設不搜尋。要一起搜尋，請在 `clio search` 加上 `--include-tool-output`，或在 MCP 的 `search` 工具帶 `include_tool_output`。

## MCP tools

透過 `clio install-mcp` 註冊後，Claude Code 可呼叫：

| Tool | 用途 |
|------|------|
| `search` | 全文搜尋、**依相關性與近期排序**；多個詞需在同一則訊息，找不到時改回部分符合並標明；大寫 `OR` 表示任一詞；每筆結果帶 `seq` 可接 `read_session`（短查詢會退回子字串掃描；預設排除 tool output） |
| `ask` | 從歷史回答問題：回傳最相關片段的帶引用證據包（依 session 分組、含前後 turn），交給 Claude 合成；`max_tokens` 限制證據包的估計大小（預設 2000，最小 200，最大 8000） |
| `list_sessions` | 依日期/專案/turn 數，或依動過的檔／用過的工具／跑過的指令列出 session；子代理子項預設隱藏（母體帶 `subagent_count`），`include_subagents` 會以帶 `parent_session` / `agent_type` 的列補上 |
| `activity_summary` | 依天或專案、你最常動的檔／指令／工具／pattern／URL，或各 session 的 token 用量統計（「我的 token 燒去哪了？」） |
| `read_session` | 分頁讀取單一 session 的完整內容；回報母體的子代理（`include_subagents` 連訊息一起內嵌） |

每個工具的回應都以 `max_chars` 為上限（預設 40,000 字元，低於 Claude Code 把工具輸出轉存成檔案的 50,000 字元門檻；範圍 4,000–48,000；以 UTF-16 code unit 計算，所以一個 emoji 算兩個字元）：超出預算的列會在列邊界被截掉，單獨一列就超出預算時，其文字（訊息內容、摘錄、snippet、標題或值）會被截斷並加上 `… [truncated N chars]` 標記，回應帶 `truncated: true` 與 `next` 提示。`read_session` 另有 `last_n`（讀 session 結尾）與 `around_sequence`（以某則訊息 `seq` 為中心的視窗）；`offset`、`last_n`、`around_sequence` 三者互斥，回應會附 `total`。

檢索品質（排序、FTS/LIKE 分層、`ask` 的分組與加窗）由一套涵蓋端到端的決定性
回歸測試套件保護：以小型雙語 fixture corpus 跑在 `internal/eval`，屬於一般
`go test ./...` 的一部分。

## 隱私

- 對 `~/.claude/projects/` 唯讀；絕不修改你的原始檔。上面列出的 Codex 與 Antigravity 檔案也一樣。
- secret redaction 是 pattern 比對、盡力而為：ingest 時會遮蔽高信號形狀（API key、token、private key、`.env` 行），可搜尋文字與儲存的原始事件都會處理；不符合已知 pattern 的自由文字密碼不會被攔到；被終端機控制碼切開或緊貼的機密（例如中間夾著顏色碼的 token）也不會。
- **`<private>…</private>` 排除標記**：把 prompt（或 Claude 讀到的檔案）裡的任一段用字面的 `<private>` … `</private>` 包起來，clio 會把整個元素連內容一起從可搜尋文字、儲存的原始事件與 session 標題中拿掉。Claude Code 本身還是看過那段；受影響的只有 clio 的索引，原始逐字稿檔永遠不會被改。支援的形式：同一則訊息內的字面開閉標籤，可巢狀（跨兩個訊息區塊、HTML 轉義過的標籤、或 `<private/>` 都會原樣保留）。舊版 clio 索引過的 session 要 `clio index --full` 才會套用。
- **Claude Code 注入的 harness 文字不算你說的話**：Claude Code 寫進使用者訊息的 `<system-reminder>`、`<task-notification>`、轉送的 `<agent-message>` 與 `<local-command-caveat>` 元素，會從可搜尋文字與 session 標題中拿掉（儲存的原始事件仍保留）。只移除開標籤在行首、閉標籤在行尾的完整元素，所以你在句子裡提到的標籤會留著。舊版 clio 索引過的 session 要 `clio index --full` 才會套用。
- `recall` hook 注入的是上一個 session 收尾訊息的原文，`file-history` hook 注入的是 session 標題；兩者讀的都是你自己的索引。對話壓縮後，`recall` 還會讀本對話的逐字稿檔（Claude Code 在 hook 輸入裡給的路徑），把你打過的訊息引用回同一個對話。clio 對這個檔只讀、不寫、不外送。
- 把 clio 註冊為 MCP server 是全有或全無的授權：任何註冊了它的 client 都能透過工具讀到你完整的已索引歷史。
- 所有資料留在本機；無遙測、無雲端同步。資料庫位於 `~/Library/Application Support/clio/db.sqlite`（macOS）或 `~/.local/share/clio/db.sqlite`（Linux），權限 `0600`。

## 授權

[MIT](./LICENSE)
