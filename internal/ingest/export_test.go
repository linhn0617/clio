package ingest

// AntigravitySourceForTest lets the external tests (which can import doctor and
// watcher) build the adapter with a root of their own.
func AntigravitySourceForTest(root string) Source { return antigravitySource{root: root} }

// AntigravitySourceHookForTest runs duringParse while a transcript is being parsed.
func AntigravitySourceHookForTest(root string, duringParse func()) Source {
	return antigravitySource{root: root, afterCopy: duringParse}
}
