# clio

**搜尋你和 Claude Code 過去的對話。**

在 Claude Code 開新對話時，它看不到以前的對話內容。clio 就像一本對話筆記本：把過去的對話存一份在你自己的電腦上，你可以查，Claude 也可以自己查。

[English](./README.md) | 繁體中文

![過去的對話存進你電腦上的 clio，你或 Claude 都能搜尋](./docs/how-it-works_zh-TW.svg)

## 它能做什麼？

| 你想知道… | 沒有 clio | 有了 clio |
|---|---|---|
| 「上個月那個登入 bug 是怎麼修的？」 | 新對話不會自己去看舊對話。你得自己找出那段，或從頭再講一次 | 直接問 Claude，它會翻舊對話，再根據內容回答你 |
| 「我昨天做到哪？」 | 新對話不知道上一段做了什麼，要自己交代目前的進度 | 開新對話直接問。對話一開始，Claude 就會拿到這個專案的近況摘要 |
| 「那件事是在哪個對話講的？」 | 在舊對話清單裡一段一段猜是哪個 | 在終端機搜尋，再貼上它印出的指令，就能接回那段對話（Claude Code 還沒刪掉它的話） |
| 「Claude 以前動過這個檔案嗎？」 | Claude 不知道，除非你叫它去翻對話檔 | Claude 讀檔案之前，通常會先看到哪些舊對話動過它 |

另外，`clio usage` 會依對話、專案或模型列出你的 token（AI 用量的計算單位）用量。

![在終端機執行 clio：建立索引、搜尋、提問、列出對話，以及全螢幕介面](./docs/demo/demo.gif)

## 為什麼要用？

Claude Code 的新對話看不到之前的對話內容，舊對話過一陣子還會被刪掉。clio 補的就是這一塊：

- **舊對話會消失。** Claude Code 預設 30 天後就刪掉。clio 已經存下來的，之後還是搜得到。
- **不用同一件事講兩次。** 以前做過的決定，Claude 可以自己查。
- **看到的是原話。** 搜到的是對話原文，clio 不會改寫或摘要。
- **資料留在你的電腦。** 不用註冊、沒有雲端、不回傳使用資料，clio 本身也不呼叫任何 AI 模型。
- **存了什麼由你決定。** 不想留的對話，用 `clio forget <id>` 從 clio 刪掉，之後也不會再被存回來；Claude Code 自己的對話檔不受影響。
- **回頭查的時候，Claude 讀得比較少。** 我們拿 40 個關於舊對話的問題，在 4.7 GB 的真實對話紀錄上各問兩次：一次有 clio，一次只讓 Claude 自己搜尋對話檔。有 clio 時，讀入的 token 大約少一半（每題約 10.8 萬對 20 萬，每一步重讀的部分也算在內），費用大約少四分之一，把正確的對話當成答案的次數是 32 對 29。這是在一個人的紀錄上用 Claude Sonnet 跑一輪的結果，40 題的答案都落在 5 段對話裡，只能當大概的幅度，不是保證。以上數字不含 clio 平常自己加進對話的內容：每個對話開頭的近況摘要，以及 Claude 讀檔案前看到的那段檔案紀錄。

## 安裝

需要先裝好 [Claude Code](https://code.claude.com/docs)，支援 macOS、Linux、Windows。下面的指令都貼到終端機執行（Mac 上是「終端機」這個 App）。

**1. 下載 clio**（macOS 與 Linux，使用 [Homebrew](https://brew.sh)）：

```
brew install linhn0617/tap/clio
```

Homebrew 可能會說不信任這個來源（它稱為 tap），這時先執行 `brew trust linhn0617/tap` 再裝一次。

Windows，或沒有 Homebrew：[下載檔案](https://github.com/linhn0617/clio/releases/latest)，再照[這裡的步驟](./docs/DETAILS_zh-TW.md#安裝細節)做。

**2. 設定：**

```
clio setup
```

它會把你現有的對話存進 clio，並接上 Claude Code。

**3. 重開 Claude Code，然後問它：**

> 上週我們做了什麼？

Claude 應該會使用 clio 的工具去查，這就代表接上了；沒有的話，執行 `clio doctor`。接著問一件只有舊對話才知道的事：

> 我們當初是怎麼決定 ___ 的？是在哪個對話講的？

之後 clio 會自己保持更新。不想用了就執行 `clio setup --uninstall` 解除連接，已存下的對話會保留。

## 想直接在終端機用？

```
clio search "登入 bug"         # 找出有這些字的地方
clio ask "登入 bug 怎麼修的"    # 收集最相關的幾段原文
clio show <id>                # 讀完整段對話，id 是每筆搜尋結果最前面那串
clio tui                      # 在一個畫面裡搜尋和瀏覽
```

所有指令見[使用教學](./docs/USAGE.md)。

## 你需要它嗎？

如果你很少回頭查以前做過的事，或需要的東西都在眼前這個對話裡，大概用不到。隔了幾天或幾週才回到同一個專案，或同一件事分散在好幾個對話裡，clio 才派得上用場。

## 和同類工具差在哪？

好用的工具不只一個，看你需要什麼：

| 你想要… | 可以看 |
|---|---|
| 讓 Claude 搜尋對話原文，資料全留在自己電腦，也不必下載模型 | **clio** |
| 網頁或桌面程式、費用圖表、支援 50 種以上的 coding agent（像 Claude Code 這類工具） | [agentsview](https://github.com/kenn-io/agentsview) |
| 讓 AI 替每段對話寫筆記，再帶進下一段對話 | [claude-mem](https://github.com/thedotmack/claude-mem) |
| 一次搜尋好幾台電腦、很多種 agent | [cass](https://github.com/Dicklesworthstone/coding_agent_session_search) |
| 讓 agent 刻意記下決策，並透過 Git 分享 | [engram](https://github.com/Gentleman-Programming/engram) |
| 依意思搜尋，並從舊對話分出新的一條 | [claude-history](https://github.com/raine/claude-history) |

**clio 做不到的：** 依意思搜尋。對話裡寫的是「登入」，你搜「sign-in」，就可能找不到。讓 Claude 幫你搜時，可以請它換幾個說法試試。

功能有重疊。agentsview、cass、claude-history 也能在你的電腦上搜尋對話原文，關鍵字搜尋同樣不必下載模型，也都能讓 agent 來搜。agentsview、cass、claude-mem 也能依意思搜尋。詳見[完整比較](./docs/DETAILS_zh-TW.md#clio-和同類工具的比較)（2026 年 12 月的資料）。

## 安全嗎？

- clio 只讀取你的對話檔，絕不修改。
- 存進去之前，會先遮掉它認得的密碼和金鑰。它不可能每個都認得，所以不要只靠這一層。
- 不想被存的內容，在跟 Claude 說的時候用 `<private>…</private>` 包起來：Claude 還是看得到，但 clio 不會存這一段。如果 Claude 在回覆裡提到它，那則回覆照樣會存。想從 clio 刪掉某段對話，用 `clio forget <id>`。
- Claude 從 clio 查到的內容會成為你和它對話的一部分，和它讀到的其他東西一樣。
- 你把 clio 接上哪個程式，那個程式就讀得到裡面的所有對話。

詳見[隱私說明](./docs/DETAILS_zh-TW.md#隱私)。

## 補充

- **Codex CLI 和 Antigravity CLI**（OpenAI 和 Google 的 coding agent）的對話也能搜，搜尋時加上 `--source codex` 或 `--source antigravity`。
- **怪怪的？** 執行 `clio doctor`，它會檢查安裝狀況並告訴你怎麼修。
- **找得準不準？** [用真實對話量過的結果](https://github.com/linhn0617/clio-search-eval)。
- **想看細節？** [索引哪些內容、如何保持更新、Claude 拿到哪些工具](./docs/DETAILS_zh-TW.md)。

[![Listed on mcpservers.org](https://mcpservers.org/badge.svg)](https://mcpservers.org/servers/linhn0617/clio)
[![clio MCP server](https://glama.ai/mcp/servers/linhn0617/clio/badges/score.svg)](https://glama.ai/mcp/servers/linhn0617/clio)
[![Go Reference](https://pkg.go.dev/badge/github.com/linhn0617/clio.svg)](https://pkg.go.dev/github.com/linhn0617/clio)
[![codecov](https://codecov.io/gh/linhn0617/clio/branch/main/graph/badge.svg)](https://app.codecov.io/gh/linhn0617/clio)

[MIT 授權](./LICENSE)
