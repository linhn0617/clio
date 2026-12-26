package ingest

import (
	"strconv"
	"strings"
	"testing"
)

// The step shape agy 1.1 writes around a request (fixture 3ea644d0).
func agyWrappedRequest(i int, request string) string {
	return agyContent(i, agyUserInput, "<USER_REQUEST>\n"+request+"\n</USER_REQUEST>\n"+
		"<ADDITIONAL_METADATA>\nThe current local time is: 2026-12-26T16:33:03+08:00.\n</ADDITIONAL_METADATA>\n"+
		"<USER_SETTINGS_CHANGE>\nThe user changed setting `Model Selection` from None to Gemini.\n</USER_SETTINGS_CHANGE>")
}

// A request ending in "token:" must not let redaction eat the closing tag, which
// would pull agy's metadata into the user's message.
func TestAntigravityRequestIsUnwrappedBeforeRedaction(t *testing.T) {
	for _, ending := range []string{"the token:", "password="} {
		e := agyRun(t, agyWrappedRequest(0, "set api_key=Zq8vN2mK4xR7tY1wB3cD5fG9 then paste "+ending))
		got := e.messages(t)
		if len(got) != 1 {
			t.Fatalf("messages = %q", got)
		}
		text := got[0].content
		for _, leaked := range []string{"ADDITIONAL_METADATA", "current local time", "USER_SETTINGS_CHANGE", "Model Selection", "USER_REQUEST", "Zq8vN2mK4xR7tY1wB3cD5fG9"} {
			if strings.Contains(text, leaked) {
				t.Errorf("%s: user message holds %q: %q", ending, leaked, text)
			}
		}
		if !strings.Contains(text, "[REDACTED") || !strings.HasSuffix(text, ending) {
			t.Errorf("%s: user message = %q", ending, text)
		}
	}
}

// SYNTHESIZED. Not observed: first lines without a step_index, and a file with no
// readable step at all. Neither may replace what is indexed.
func TestAntigravityLostBeginningWithoutReadableStepIndex(t *testing.T) {
	original := agyWrappedRequest(0, "first turn") + agyContent(1, agyPlannerResponse, "first answer")
	later := agyContent(40, agyPlannerResponse, "much later")
	for name, transcript := range map[string]string{
		"empty object":  "{}\n" + later,
		"null":          "null\n" + later,
		"no step_index": `{"type":"PLANNER_RESPONSE","content":"x"}` + "\n" + later,
		"all broken":    "{not json\n{nor this\n",
		"only objects":  "{}\n{}\n",
		"blank lines":   "\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := agyRun(t, original)
			before := e.messages(t)
			if err := e.ingest(t, transcript, true); err == nil {
				t.Errorf("accepted; messages now %q", e.messages(t))
			}
			assertAgyMessages(t, e.messages(t), before...)
		})
	}
}

// A conversation first indexed without its beginning keeps being indexed as it
// grows; one that later loses more is refused.
func TestAntigravityPartialFirstIngestCanGrow(t *testing.T) {
	e := newAgyEnv(t)
	start := agyContent(40, agyPlannerResponse, "forty")
	grown := start + agyContent(41, agyPlannerResponse, "forty-one")
	for _, step := range []struct {
		transcript string
		force      bool
	}{{start, false}, {grown, false}, {grown, true}} {
		if err := e.ingest(t, step.transcript, step.force); err != nil {
			t.Fatalf("force=%v: %v", step.force, err)
		}
	}
	assertAgyMessages(t, e.messages(t), agyA("forty"), agyA("forty-one"))

	lostMore := agyContent(41, agyPlannerResponse, "forty-one")
	for _, force := range []bool{false, true} {
		if err := e.ingest(t, lostMore, force); err == nil {
			t.Errorf("force=%v: a file that lost more of its beginning was accepted", force)
		}
	}
	assertAgyMessages(t, e.messages(t), agyA("forty"), agyA("forty-one"))

	// A restored beginning is accepted, and from then on losing it is refused.
	if err := e.ingest(t, agyContent(0, agyPlannerResponse, "zero")+grown, false); err != nil {
		t.Fatal(err)
	}
	if err := e.ingest(t, grown, true); err == nil {
		t.Error("losing the restored beginning was accepted")
	}
}

func TestAntigravityUsageSkippedForStepWithoutTokens(t *testing.T) {
	bare := map[string]any{"response_id": "r", "model": "m"}
	full := map[string]any{"response_id": "r", "model": "m", "input_tokens": 5, "output_tokens": 2}
	for name, transcript := range map[string]string{
		"tokens later":   agyLine(0, agyPlannerResponse, bare) + agyLine(1, agyPlannerResponse, full),
		"tokens earlier": agyLine(0, agyPlannerResponse, full) + agyLine(1, agyPlannerResponse, bare),
	} {
		e := agyRun(t, transcript)
		var skipped, input int
		if err := e.db.QueryRow(`SELECT usage_skipped, (SELECT COALESCE(SUM(input_tokens),0) FROM session_usage) FROM ingest_state`).Scan(&skipped, &input); err != nil {
			t.Fatal(err)
		}
		if skipped != 1 || input != 5 {
			t.Errorf("%s: skipped=%d input=%d, want 1 and 5", name, skipped, input)
		}
	}
}

// The step that called clio may be unreadable, so no result after an unreadable
// line can be told from clio's own.
func TestAntigravityResultsAfterAnUnreadableLineAreDropped(t *testing.T) {
	for name, broken := range map[string]string{
		"type mismatch": `{"step_index":1,"type":"PLANNER_RESPONSE","content":["not a string"]}` + "\n",
		"not json":      "{cut\n",
		"over cap":      `{"x":"` + strings.Repeat("a", maxLineBytes) + `"}` + "\n",
	} {
		e := agyRun(t, agyContent(0, agyPlannerResponse, "calling")+broken+
			agyContent(2, agyGeneric, "maybe clio output")+
			agyContent(3, agyGeneric, "more of it")+
			agyContent(4, agyPlannerResponse, "readable again")+
			agyContent(5, agyGeneric, "kept"))
		assertAgyMessages(t, e.messages(t), agyA("calling"), agyA("readable again"), agyRes("kept"))
		if t.Failed() {
			t.Fatal(name)
		}
	}
}

// SYNTHESIZED. Not observed: a clio call that agy turns into a background task. The
// shapes of the running step and of the report follow fixture 3ea644d0.
func TestAntigravityClioBackgroundReportIsDropped(t *testing.T) {
	clio := agyCallOf(agyMCPTool, map[string]any{"ServerName": "clio", "ToolName": "search"})
	running := func(i, task int) string {
		return agyContent(i, agyGeneric, "Created At: 2026-12-26T16:33:08+08:00\nTool is running as a background task with task id: "+
			agyTestConv+"/task-"+strconv.Itoa(task)+"\nTask Description: x")
	}
	report := func(i, task int, out string) string {
		return agyContent(i, agySystemMessage, "preamble\n\n<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-26T08:33:48Z sender="+
			agyTestConv+"/task-"+strconv.Itoa(task)+" priority=MESSAGE_PRIORITY_HIGH content=Task id \""+agyTestConv+
			"/task-"+strconv.Itoa(task)+"\" finished with result:\n"+out+"\n</SYSTEM_MESSAGE>")
	}
	e := agyRun(t, agyCalls(0, clio)+running(1, 2)+
		agyContent(2, agyPlannerResponse, "waiting")+
		agyCalls(3, agyCallOf("run_command", map[string]any{"CommandLine": "pwd"}))+running(4, 3)+
		report(5, 2, "clio search hits")+report(6, 3, "own command output"))
	all := ""
	for _, m := range e.messages(t) {
		all += m.content + "\n"
	}
	if strings.Contains(all, "clio search hits") {
		t.Errorf("clio's report was indexed:\n%s", all)
	}
	if !strings.Contains(all, "own command output") {
		t.Errorf("another task's report is missing:\n%s", all)
	}
}
