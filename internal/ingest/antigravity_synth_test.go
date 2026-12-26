package ingest

import "testing"

// Transcripts written by hand for shapes no capture from agy holds. They record
// clio's assumptions, not observed behaviour; if a real sample disagrees, the
// sample wins. The parser's tests read them.
const (
	// SYNTHESIZED. Not observed: a main file that lost its beginning, for example
	// by compaction of a very long conversation. The first step_index is above 0.
	agySynthLostBeginning = `{"step_index":40,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"<USER_REQUEST>\nlater turn\n</USER_REQUEST>"}
{"step_index":41,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-26T09:00:01Z","model":"m","input_tokens":1,"cache_read_tokens":0,"output_tokens":1,"response_id":"synth-lost-1","content":"later answer"}
`
	// SYNTHESIZED. Not observed: two lines with the same step_index.
	agySynthRepeatedStep = `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"<USER_REQUEST>\nfirst text\n</USER_REQUEST>"}
{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"<USER_REQUEST>\nsecond text\n</USER_REQUEST>"}
`
	// SYNTHESIZED. Not observed: a step type clio does not know, or USER_INPUT from
	// a source other than USER_EXPLICIT.
	agySynthUnknownSteps = `{"step_index":0,"source":"MODEL","type":"SOMETHING_NEW","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"unknown type"}
{"step_index":1,"source":"SYSTEM","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:01Z","content":"not typed by the user"}
`
	// SYNTHESIZED. Not observed: user input without the <USER_REQUEST> wrapper, or
	// with the opening tag and no closing one.
	agySynthOddWrappers = `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:00Z","content":"no wrapper\n<ADDITIONAL_METADATA>\nx\n</ADDITIONAL_METADATA>"}
{"step_index":1,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-26T09:00:01Z","content":"<USER_REQUEST>\nnever closed"}
`
	// SYNTHESIZED. Not observed: a non-zero exit_code on a step whose status is
	// ERROR (the captured failure was DONE).
	agySynthErrorExitCode = `{"step_index":0,"source":"MODEL","type":"GENERIC","status":"ERROR","exit_code":2,"created_at":"2026-12-26T09:00:00Z","content":"Created At: 2026-12-26T17:00:00+08:00\nCompleted At: 2026-12-26T17:00:01+08:00\nCommand exited with code 2.","error":"exit status 2"}
`
)

func TestAntigravitySynthesizedTranscriptsAreJSONLines(t *testing.T) {
	for name, s := range map[string]string{
		"lost beginning":  agySynthLostBeginning,
		"repeated step":   agySynthRepeatedStep,
		"unknown steps":   agySynthUnknownSteps,
		"odd wrappers":    agySynthOddWrappers,
		"error exit code": agySynthErrorExitCode,
	} {
		assertJSONLines(t, name, []byte(s))
	}
}
