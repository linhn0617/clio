package ingest

// Golden expectations for the captured fixtures, written by hand from the fixture
// files (not from parser output).

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/model"
)

type agyMsg struct{ role, content string }

func agyU(s string) agyMsg   { return agyMsg{model.RoleUser, s} }
func agyA(s string) agyMsg   { return agyMsg{model.RoleAssistant, s} }
func agyTh(s string) agyMsg  { return agyMsg{model.RoleThinking, s} }
func agyUse(s string) agyMsg { return agyMsg{model.RoleToolUse, s} }
func agyRes(s string) agyMsg { return agyMsg{model.RoleToolResult, s} }

// agyNumbersResult is the result of `cat numbers.txt` as agy shortened it and the
// fixture script cut it further: lines 1..head, the marker, then 19987..20000.
func agyNumbersResult(conv string, step, head, truncated int) agyMsg {
	var b strings.Builder
	fmt.Fprintf(&b, "The tool's output was truncated due to being too long. You can find the full output in a file at file:///Users/dev/.gemini/antigravity-cli/brain/%s/.system_generated/steps/%d/output.txt.\n\n", conv, step)
	b.WriteString("Here is a preview with the middle of the output truncated:\nCommand exited with code 0.\n\nCommand output:\n")
	for i := 1; i <= head; i++ {
		fmt.Fprintf(&b, "%d\r\n", i)
	}
	fmt.Fprintf(&b, "<truncated %d of 128957 bytes from the middle of the output>\n", truncated)
	for i := 19987; i < 20000; i++ {
		fmt.Fprintf(&b, "%d\r\n", i)
	}
	b.WriteString("20000")
	return agyRes(b.String())
}

const agyWorkdir = "/Users/dev/Projects/agy-test/"

type agyGolden struct {
	turns      int
	start, end string
	msgs       []agyMsg
}

func agyGoldens() map[string]agyGolden {
	multi := []agyMsg{agyU("這是格式測試。請在同一個步驟平行執行 10 次指令 cat numbers.txt，然後只回答「完成」，不要摘要輸出。")}
	for range 10 {
		multi = append(multi, agyUse("run_command cat numbers.txt"))
	}
	for step := 2; step <= 9; step++ {
		multi = append(multi, agyNumbersResult(agyMultiChunkConv, step, 65, 119069))
	}
	for step := 10; step <= 11; step++ {
		multi = append(multi, agyNumbersResult(agyMultiChunkConv, step, 64, 119071))
	}
	multi = append(multi, agyA("完成"), agyU("再平行執行 10 次 cat numbers.txt，然後只回答「完成」。"))
	for range 10 {
		multi = append(multi, agyUse("run_command cat numbers.txt"))
	}
	for step := 16; step <= 25; step++ {
		multi = append(multi, agyNumbersResult(agyMultiChunkConv, step, 64, 119071))
	}
	multi = append(multi, agyA("完成"))

	return map[string]agyGolden{
		agyMultiChunkConv: {2, "2026-12-26T09:00:48Z", "2026-12-26T09:01:21Z", multi},

		"3aa3a3ef-9a2b-42f0-9340-42b33d90cfe1": {1, "2026-12-26T08:08:17Z", "2026-12-26T08:08:17Z", []agyMsg{
			agyU("用一句話回答：1 加 1 等於多少？"),
			agyA("1 加 1 等於 2。"),
		}},

		"3ea644d0-c636-43df-846f-eee46c4b27f6": {1, "2026-12-26T08:33:03Z", "2026-12-26T08:33:48Z", []agyMsg{
			agyU("請執行指令 sleep 40 && echo done-long，並把 WaitMsBeforeAsync 設為 2000，讓它在背景執行。指令在背景跑的時候，先執行 echo meanwhile。等背景指令結束後，告訴我兩個指令各自的輸出。"),
			agyTh("Initial approach targets executing a delayed background process while concurrently running a secondary print command. The background timeout requires careful sequencing to ensure both outputs are captured and reported accurately."),
			agyUse("run_command sleep 40 && echo done-long"),
			// Only one time line, so the text is kept whole.
			agyRes("Created At: 2026-12-26T16:33:08+08:00\nTool is running as a background task with task id: 3ea644d0-c636-43df-846f-eee46c4b27f6/task-2\nTask Description: sleep 40 && echo done-long\nTask logs are available at: file:///Users/dev/.gemini/antigravity-cli/brain/3ea644d0-c636-43df-846f-eee46c4b27f6/.system_generated/tasks/task-2.log"),
			agyUse("run_command echo meanwhile"),
			agyRes("Command exited with code 0.\n\nCommand output:\nmeanwhile"),
			agyTh("Background execution completed successfully with the expected output string. User request requires compiling and presenting the outputs of both preceding commands now that execution has terminated."),
			agyA("背景指令 `sleep 40 && echo done-long` 正在背景執行中，同時已先執行 `echo meanwhile`（輸出為 `meanwhile`）。等待背景指令完成後會再回報兩個指令的完整輸出。"),
			agyRes("Task id \"3ea644d0-c636-43df-846f-eee46c4b27f6/task-2\" finished with result:\nDuration: 40s\nCommand exited with code 0.\n\nCommand output:\ndone-long\r\n\nLog: file:///Users/dev/.gemini/antigravity-cli/brain/3ea644d0-c636-43df-846f-eee46c4b27f6/.system_generated/tasks/task-2.log"),
			agyA("背景指令已完成，兩個指令各自的輸出如下：\n\n1. `echo meanwhile`（背景指令執行期間先執行）：\n   ```\n   meanwhile\n   ```\n\n2. `sleep 40 && echo done-long`（背景執行，耗時 40 秒，exit code 0）：\n   ```\n   done-long\n   ```"),
		}},

		agyContinuedConv: {2, "2026-12-26T08:24:48Z", "2026-12-26T08:25:08Z", []agyMsg{
			agyU("請在同一個步驟裡同時讀取 a.txt 和 b.txt 兩個檔案（平行呼叫兩次讀檔工具），然後告訴我各自的內容。"),
			agyTh("Target files located at absolute paths within the workspace. Executing parallel read operations for both documents to retrieve contents simultaneously."),
			agyUse("read_file " + agyWorkdir + "a.txt"),
			agyUse("read_file " + agyWorkdir + "b.txt"),
			agyRes("Showing lines 1-1 of 1\nalpha"),
			agyRes("Showing lines 1-1 of 1\nbeta"),
			agyA("兩個檔案的內容如下：\n\n- [a.txt](file:///Users/dev/Projects/agy-test/a.txt)：`alpha`\n- [b.txt](file:///Users/dev/Projects/agy-test/b.txt)：`beta`"),
			agyU("再把 a.txt 的內容改成 alpha2。"),
			agyUse("edit_file " + agyWorkdir + "a.txt"),
			agyRes("Made 1 replacement in /Users/dev/Projects/agy-test/a.txt starting at line 1 (+1/-1 lines)."),
			agyA("已將 [a.txt](file:///Users/dev/Projects/agy-test/a.txt) 的內容修改為 `alpha2`。"),
		}},

		"a3cc19a0-bb0e-4413-8b8e-cad9d08bdf37": {1, "2026-12-26T08:24:09Z", "2026-12-26T08:24:14Z", []agyMsg{
			agyU("執行 ls -la，然後只回答你看到幾個檔案。"),
			agyUse("run_command ls -la"),
			agyRes("Command exited with code 0.\n\nCommand output:\ntotal 248\r\n" +
				"drwxr-xr-x@  8 dev  staff     256 12月 26 16:24 .\r\n" +
				"drwxr-xr-x@ 11 dev  staff     352 12月 26 16:10 ..\r\n" +
				"-rw-r--r--@  1 dev  staff       6 12月 26 16:24 a.txt\r\n" +
				"-rw-r--r--@  1 dev  staff       5 12月 26 16:24 b.txt\r\n" +
				"-rw-r--r--@  1 dev  staff    2820 12月 26 16:09 FINDINGS.md\r\n" +
				"-rw-r--r--@  1 dev  staff      12 12月 26 16:08 hello.txt\r\n" +
				"-rw-r--r--@  1 dev  staff  108894 12月 26 16:24 numbers.txt\r\n" +
				"drwxr-xr-x@  5 dev  staff     160 12月 26 16:09 samples"),
			agyA("5 個檔案。"),
		}},

		"a70993e1-a7ee-4d56-870f-4426d4640059": {1, "2026-12-26T08:24:34Z", "2026-12-26T08:24:39Z", []agyMsg{
			agyU("執行 cat numbers.txt，然後只告訴我最後一行的數字。"),
			agyUse("run_command cat numbers.txt"),
			agyNumbersResult("a70993e1-a7ee-4d56-870f-4426d4640059", 2, 65, 119069),
			agyA("20000"),
		}},

		agyInteractiveConv: {4, "2026-12-26T08:55:53Z", "2026-12-26T08:56:44Z", []agyMsg{
			agyU("只執行 ls -la 這一個指令，告訴我這個資料夾有幾個檔案"),
			agyUse("run_command ls -la"),
			agyRes("Command exited with code 0.\n\nCommand output:\ntotal 264\r\n" +
				"drwxr-xr-x@  8 dev  staff     256 12月 26 16:24 .\r\n" +
				"drwxr-xr-x@ 11 dev  staff     352 12月 26 16:10 ..\r\n" +
				"-rw-r--r--@  1 dev  staff       7 12月 26 16:25 a.txt\r\n" +
				"-rw-r--r--@  1 dev  staff       5 12月 26 16:24 b.txt\r\n" +
				"-rw-r--r--@  1 dev  staff    8393 12月 26 16:34 FINDINGS.md\r\n" +
				"-rw-r--r--@  1 dev  staff      12 12月 26 16:08 hello.txt\r\n" +
				"-rw-r--r--@  1 dev  staff  108894 12月 26 16:24 numbers.txt\r\n" +
				"drwxr-xr-x@ 11 dev  staff     352 12月 26 16:34 samples"),
			agyTh("Directory listing confirms six files and one subdirectory present in the working path. Counting includes standard current and parent references alongside regular files and the samples directory."),
			agyA("這個資料夾內有 **5 個檔案**（另包含 1 個子資料夾 `samples`，不含 `.` 與 `..` 共 6 個項目）：\n\n- [a.txt](file:///Users/dev/Projects/agy-test/a.txt)\n- [b.txt](file:///Users/dev/Projects/agy-test/b.txt)\n- [FINDINGS.md](file:///Users/dev/Projects/agy-test/FINDINGS.md)\n- [hello.txt](file:///Users/dev/Projects/agy-test/hello.txt)\n- [numbers.txt](file:///Users/dev/Projects/agy-test/numbers.txt)"),
			agyU("用讀檔工具看 a.txt 跟 b.txt 的內容是什麼"),
			agyUse("read_file " + agyWorkdir + "a.txt"),
			agyUse("read_file " + agyWorkdir + "b.txt"),
			agyRes("Showing lines 1-1 of 1\nalpha2"),
			agyRes("Showing lines 1-1 of 1\nbeta"),
			agyA("- [a.txt](file:///Users/dev/Projects/agy-test/a.txt)：`alpha2`\n- [b.txt](file:///Users/dev/Projects/agy-test/b.txt)：`beta`"),
			agyU("好，把 b.txt 改成 beta2"),
			agyUse("edit_file " + agyWorkdir + "b.txt"),
			agyRes("Made 1 replacement in /Users/dev/Projects/agy-test/b.txt starting at line 1 (+1/-1 lines)."),
			agyA("已將 [b.txt](file:///Users/dev/Projects/agy-test/b.txt) 的內容修改為 `beta2`。"),
			agyU("現在進度"),
			agyA("目前已完成這三個步驟，沒有進行中的待辦事項：\n\n1. 執行 `ls -la` 確認資料夾內有 5 個檔案（及 1 個 `samples` 資料夾）。\n2. 讀取 [a.txt](file:///Users/dev/Projects/agy-test/a.txt)（`alpha2`）與 [b.txt](file:///Users/dev/Projects/agy-test/b.txt)（原本為 `beta`）。\n3. 將 [b.txt](file:///Users/dev/Projects/agy-test/b.txt) 修改為 `beta2`。\n\n請問接下來要做什麼？"),
		}},

		"adb32913-130e-420c-accb-1d10e4799d38": {1, "2026-12-26T08:54:59Z", "2026-12-26T08:55:04Z", []agyMsg{
			agyU("幫我看一下這個資料夾裡面有什麼"),
			agyTh("Target directory contents need examination. Executing a structural directory listing to identify key files, project type, and configuration markers within the workspace."),
			agyUse("run_command ls -la && find . -maxdepth 3 -not -path '*/.git/*' -not -path '*/node_modules/*'"),
			agyRes("Step was canceled"),
		}},

		// The read_file calls of clio's tool schemas are ordinary reads; the
		// call_mcp_tool call to clio and its result are dropped.
		"ca1373b0-9fc8-4776-b829-a02ebcb8a3d5": {1, "2026-12-26T08:59:02Z", "2026-12-26T08:59:10Z", []agyMsg{
			agyU("請用 clio 的 search 工具搜尋關鍵字 hello，只搜尋一次，然後告訴我找到幾筆結果。"),
			agyTh("Target directory houses the tool schemas and instructions for the search interface. Accessing the schema definition reveals the parameters required for querying the keyword."),
			agyUse("read_file /Users/dev/.gemini/antigravity-cli/mcp/clio/instructions.md"),
			agyUse("read_file /Users/dev/.gemini/antigravity-cli/mcp/clio/search.json"),
			agyRes("Showing lines 1-1 of 1\nclio exposes your Claude Code conversation history. Use `ask` to get a cited bundle of past excerpts answering a question (then synthesize the answer yourself), `search` to find past discussions, `read_session` to read one in full, `list_sessions` to browse, and `activity_summary` for what you worked on over a period.\n(no newline at end of file)"),
			// Redaction re-encodes embedded JSON, which sorts its keys.
			agyRes("Showing lines 1-1 of 1\n" + `{"description":"Full-text search across all past Claude Code conversations. Returns ranked snippets; tool output is excluded unless include_tool_output is true.","name":"search","parameters":{"properties":{"include_tool_output":{"default":false,"description":"Include tool output in results","type":"boolean"},"limit":{"default":10,"description":"Max results (default 10, max 50)","maximum":50,"minimum":1,"type":"number"},"max_chars":{"default":40000,"description":"Max characters (UTF-16 code units, so an emoji counts 2) in the serialized response (default 40000, min 4000, max 48000); rows beyond it are dropped, an oversized single row has its text cut, and the response carries truncated=true plus a next hint","maximum":48000,"minimum":4000,"type":"number"},"project":{"description":"Filter by project path prefix","type":"string"},"query":{"description":"Search terms; supports phrases in double quotes","type":"string"},"role":{"description":"Filter by role","enum":["user","assistant"],"type":"string"},"since":{"description":"Only results since this time: 7d, 12h, 30m, or YYYY-MM-DD","type":"string"},"source":{"default":"claude-code","description":"Which tool's history: claude-code (default), codex, or all","enum":["claude-code","codex","all"],"type":"string"}},"required":["query"],"type":"object"}}` + "\n(no newline at end of file)"),
			agyA("已使用 `clio` 的 `search` 工具搜尋關鍵字 `hello`（搜尋一次），共找到 **0 筆**結果。"),
		}},

		"cc77c385-cd6c-4bf8-a80e-1874d1cc9f85": {1, "2026-12-26T08:30:38Z", "2026-12-26T08:30:44Z", []agyMsg{
			agyU("執行 ls /nonexistent-dir-xyz 並告訴我結果，不要重試。"),
			agyUse("run_command ls /nonexistent-dir-xyz"),
			agyRes("Command exited with code 1.\n\nCommand output:\nls: /nonexistent-dir-xyz: No such file or directory"),
			agyA("執行 `ls /nonexistent-dir-xyz` 的結果如下：\n\n- **結束碼**：`1`\n- **輸出**：`ls: /nonexistent-dir-xyz: No such file or directory`"),
		}},

		"e18d3964-5a63-44c8-8076-3316a2ff18c7": {2, "2026-12-26T08:08:29Z", "2026-12-26T08:08:47Z", []agyMsg{
			agyU("請建立一個檔案 hello.txt，內容只有一行 hello，然後執行 ls -la 並告訴我看到哪些檔案。"),
			agyTh("File creation target identified for the workspace root with specified text content. Execution sequence requires writing the file before listing directory contents to ensure validation of the new entry."),
			agyUse("write_file " + agyWorkdir + "hello.txt"),
			agyRes("Created file."),
			agyUse("run_command ls -la"),
			agyRes("Encountered error in step execution: permission check failed for unsandboxed \"ls -la\": user denied permission to run command:\nls -la\nDo not attempt to circumvent this denial by rephrasing the command, using alternative tools/scripts (e.g. python, sh, curl), or accessing the same target resource. Proceed without performing this action."),
			agyU("把 hello.txt 的內容改成 hello world。"),
			agyTh("Target file modification requires changing the existing text to the requested string. Selecting file writing methods to replace the contents directly with the target string."),
			agyUse("edit_file " + agyWorkdir + "hello.txt"),
			agyRes("Made 1 replacement in /Users/dev/Projects/agy-test/hello.txt starting at line 1 (+1/-1 lines)."),
			agyA("已將 [hello.txt](file:///Users/dev/Projects/agy-test/hello.txt) 的內容修改為 `hello world`。"),
		}},
	}
}

const agyFixtureProject = "/Users/dev/Projects/agy-test"

// agyFixtureHome lays the fixtures out as agy does: brain/ with the summaries
// database beside it.
func agyFixtureHome(t *testing.T) (brain, summaries string) {
	t.Helper()
	home := t.TempDir()
	brain = filepath.Join(home, "brain")
	if err := os.CopyFS(brain, os.DirFS(agyFixtureBrain)); err != nil {
		t.Fatal(err)
	}
	return brain, newAgySummariesDB(t, home)
}

func agyMessages(t *testing.T, database interface {
	Query(string, ...any) (*sql.Rows, error)
}, uuid string) []agyMsg {
	t.Helper()
	rows, err := database.Query(`SELECT seq, role, content FROM messages WHERE session_uuid = ? ORDER BY seq`, uuid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []agyMsg
	for rows.Next() {
		var seq int
		var m agyMsg
		if err := rows.Scan(&seq, &m.role, &m.content); err != nil {
			t.Fatal(err)
		}
		if seq != len(out) {
			t.Fatalf("%s: seq %d at position %d", uuid, seq, len(out))
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAntigravityGoldenFixtures(t *testing.T) {
	brain, summaries := agyFixtureHome(t)
	dbBefore := readFixture(t, summaries)
	filesBefore := agyFileList(t, filepath.Dir(brain))

	database := openTestDB(t)
	ing := New(database, nil)
	ing.AddSource(antigravitySource{root: brain})
	if _, err := ing.IngestAll(context.Background(), t.TempDir(), false); err != nil {
		t.Fatal(err)
	}

	goldens := agyGoldens()
	if len(goldens) != len(agyFixtureConvs) {
		t.Fatalf("goldens cover %d of %d fixtures", len(goldens), len(agyFixtureConvs))
	}
	var sessions int
	if err := database.QueryRow(`SELECT count(*) FROM sessions`).Scan(&sessions); err != nil || sessions != len(goldens) {
		t.Fatalf("sessions = %d (err %v), want %d: chunks and transcript.jsonl must not be indexed", sessions, err, len(goldens))
	}
	for conv, want := range goldens {
		got := agyMessages(t, database, conv)
		for i := range max(len(got), len(want.msgs)) {
			var g, w agyMsg
			if i < len(got) {
				g = got[i]
			}
			if i < len(want.msgs) {
				w = want.msgs[i]
			}
			if g != w {
				t.Errorf("%s message %d:\n got %s %q\nwant %s %q", conv[:8], i, g.role, g.content, w.role, w.content)
				break
			}
		}
		var source, project, title string
		var turns int
		var start, end, unparsed int64
		if err := database.QueryRow(`SELECT s.source, COALESCE(s.project_path,''), s.title, s.turn_count, s.started_at, s.ended_at, i.unparsed_lines
			FROM sessions s JOIN ingest_state i ON i.source_file = s.source_file WHERE s.uuid = ?`, conv).
			Scan(&source, &project, &title, &turns, &start, &end, &unparsed); err != nil {
			t.Fatalf("%s: %v", conv, err)
		}
		if source != model.SourceAntigravity || project != agyFixtureProject || turns != want.turns || unparsed != 0 {
			t.Errorf("%s: source=%q project=%q turns=%d unparsed=%d, want antigravity, %s, %d, 0", conv[:8], source, project, turns, unparsed, agyFixtureProject, want.turns)
		}
		if start != parseTS(want.start) || end != parseTS(want.end) {
			t.Errorf("%s: started %d ended %d, want %s %s", conv[:8], start, end, want.start, want.end)
		}
		wantTitle := titleFrom(want.msgs[0].content)
		if conv == agyInteractiveConv || strings.HasPrefix(conv, "adb32913") {
			wantTitle = "Fixture title: " + agyFixtureConvs[conv]
		}
		if title != wantTitle {
			t.Errorf("%s: title %q, want %q", conv[:8], title, wantTitle)
		}
	}

	// The adapter reads transcripts only; the database beside them stays as it was.
	if !bytes.Equal(dbBefore, readFixture(t, summaries)) || agyFileList(t, filepath.Dir(brain)) != filesBefore {
		t.Error("the source directory changed during ingest")
	}
}

func agyFileList(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	if err := fs.WalkDir(os.DirFS(root), ".", func(path string, _ fs.DirEntry, err error) error {
		b.WriteString(path + "\n")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
