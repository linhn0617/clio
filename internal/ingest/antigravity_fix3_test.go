package ingest

import (
	"strconv"
	"strings"
	"testing"
)

// SYNTHESIZED, like the shapes of fix_test: the running step and the report follow
// fixture 3ea644d0.
func agyRunning(i, task int) string {
	return agyContent(i, agyGeneric, "Created At: 2026-12-26T16:33:08+08:00\nTool is running as a background task with task id: "+
		agyTestConv+"/task-"+strconv.Itoa(task)+"\nTask Description: x")
}

func agyReport(i, task int, out string) string {
	id := agyTestConv + "/task-" + strconv.Itoa(task)
	return agyContent(i, agySystemMessage, "preamble\n\n<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-26T08:33:48Z sender="+
		id+" priority=MESSAGE_PRIORITY_HIGH content=Task id \""+id+"\" finished with result:\n"+out+"\n</SYSTEM_MESSAGE>")
}

func agyText3(t *testing.T, transcript string) string {
	t.Helper()
	var all strings.Builder
	for _, m := range agyRun(t, transcript).messages(t) {
		all.WriteString(m.content + "\n")
	}
	return all.String()
}

var (
	agyClioCall = agyCallOf(agyMCPTool, map[string]any{"ServerName": "clio", "ToolName": "search"})
	agyShell    = agyCallOf("run_command", map[string]any{"CommandLine": "pwd"})
)

// A clio result that quotes this conversation's own task notice starts no task.
func TestAntigravityQuotedTaskNoticeInAClioResultIsNotATask(t *testing.T) {
	quoted := "Created At: 2026-12-26T16:33:08+08:00\nfound: \"Tool is running as a background task with task id: " +
		agyTestConv + "/task-3\"\nbackground task with task id: " + agyTestConv + "/task-3"
	all := agyText3(t, agyCalls(0, agyClioCall)+agyContent(1, agyGeneric, quoted)+
		agyContent(2, agyPlannerResponse, "found it")+agyReport(3, 3, "own command output"))
	if !strings.Contains(all, "own command output") {
		t.Errorf("the user's own report was dropped:\n%s", all)
	}
}

// When the line after a clio call cannot be read, its task number is lost, so only
// reports of tasks seen starting elsewhere are kept.
func TestAntigravityUnreadableLineAfterAClioCall(t *testing.T) {
	bad := "{not json\n"
	for name, tc := range map[string]struct {
		transcript string
		want       map[string]bool
	}{
		"after a clio call": {
			agyCalls(0, agyShell) + agyRunning(1, 1) + agyCalls(2, agyClioCall) + bad +
				agyContent(4, agyPlannerResponse, "waiting") + agyCalls(5, agyShell) + agyRunning(6, 3) +
				agyReport(7, 1, "earlier command output") + agyReport(8, 2, "clio search hits") + agyReport(9, 3, "later command output"),
			map[string]bool{"earlier command output": true, "clio search hits": false, "later command output": true},
		},
		"over an unknown type": {
			agyCalls(0, agyClioCall) + agyContent(1, "SOMETHING_NEW", "x") + agyReport(2, 2, "clio search hits"),
			map[string]bool{"clio search hits": false},
		},
		"elsewhere": {
			agyCalls(0, agyClioCall) + agyContent(1, agyGeneric, "hits") + agyContent(2, agyPlannerResponse, "done") +
				bad + agyCalls(4, agyShell) + agyReport(5, 4, "unannounced command output"),
			map[string]bool{"unannounced command output": true},
		},
	} {
		t.Run(name, func(t *testing.T) {
			all := agyText3(t, tc.transcript)
			for text, want := range tc.want {
				if strings.Contains(all, text) != want {
					t.Errorf("%q indexed = %v, want %v:\n%s", text, !want, want, all)
				}
			}
		})
	}
}
