package claudeconfig

import "fmt"

// Read-only accessors for diagnostics (clio doctor). They reuse the same
// recognisers install/uninstall use, so doctor and install agree on what counts
// as "a clio hook".

// HookEntry is one clio hook entry in settings.json, as diagnostics see it.
type HookEntry struct {
	Binary string // the binary path the recogniser resolved
	// Unquoted marks the legacy shape: an absolute path with whitespace, unquoted,
	// which the shell splits, so the hook cannot run.
	Unquoted bool
	// OldMatcher marks a file-history entry under the matcher an older clio wrote
	// ("Read"), which install-hook upgrades to Read|Bash.
	OldMatcher bool
	// Uncovered, Pattern and Conditional say why the file-history hook does not, or
	// may not, run on every Read and Bash; all stay empty when the entries without an
	// "if" are known to cover the two between them. install-hook leaves such entries
	// alone: they are the user's.
	Uncovered string // this entry's matcher, when it misses Read or Bash
	Pattern   string // this entry's matcher, when clio does not know what it covers
	// Conditional marks an entry with an "if"; on a recall entry, only when every
	// recall entry has one.
	Conditional bool
}

// ClioHookCommands returns every clio recall hook (SessionStart) and file-history
// hook (PreToolUse) in settingsPath regardless of matcher, each with the binary
// path the recogniser resolved (so a legacy unquoted path containing spaces comes
// back whole). A missing file yields empty results; a malformed one an error.
func ClioHookCommands(settingsPath string) (recall, fileHistory []HookEntry, err error) {
	root, err := load(settingsPath)
	if err != nil {
		return nil, nil, err
	}
	hooks, _ := root["hooks"].(map[string]any)
	ss, _ := hooks["SessionStart"].([]any)
	pt, _ := hooks["PreToolUse"].([]any)
	return entriesMatching(ss, recallBinary, false), entriesMatching(pt, fileHistoryBinary, true), nil
}

// entriesMatching collects the hook entries resolve recognises. With fileHistory set
// it also judges them with install-hook's rules: the older "Read" shape it upgrades,
// and why the entries together do not, or may not, cover both Read and Bash.
func entriesMatching(groups []any, resolve func(string) (string, bool, bool), fileHistory bool) []HookEntry {
	coverage, _ := fileHistoryCoverage(groups)
	allConditional := recallConditional(groups)
	var out []HookEntry
	for _, e := range clioEntries(groups, func(cmd string) bool { _, _, ok := resolve(cmd); return ok }) {
		bin, unquoted, _ := resolve(e.fields["command"].(string))
		entry := HookEntry{Binary: bin, Unquoted: unquoted}
		switch {
		case !fileHistory:
			entry.Conditional = allConditional
		case isExactReadMatcher(e.matcher) && !isUserEntry(e.fields):
			entry.OldMatcher = true
		case coverage == Covered:
		case coverage == Unknown:
			// The other entries' gaps may be filled by the pattern.
			if isPattern(e.matcher) && !hasCondition(e.fields) {
				entry.Pattern = fmt.Sprint(e.matcher)
			}
		case hasCondition(e.fields):
			entry.Conditional = true
		case !matcherCoversTool(e.matcher, "Read") || !matcherCoversTool(e.matcher, "Bash"):
			entry.Uncovered = fmt.Sprint(e.matcher)
		}
		out = append(out, entry)
	}
	return out
}

// ServerKind classifies a named mcpServers entry for diagnostics.
type ServerKind int

const (
	ServerAbsent    ServerKind = iota // no such entry (or no mcpServers / no config file)
	ServerLocal                       // has a command to run
	ServerRemote                      // an object without a command (sse/http: url-based)
	ServerMalformed                   // present but not a usable object (null, string, bad command)
)

// LookupServer reports how the named server is registered and, for a local one,
// its command. A missing config file means ServerAbsent; an unparsable file or a
// non-object mcpServers is an error.
func LookupServer(configPath, name string) (command string, kind ServerKind, err error) {
	root, err := load(configPath)
	if err != nil {
		return "", ServerAbsent, err
	}
	v, ok := root["mcpServers"]
	if !ok || v == nil {
		return "", ServerAbsent, nil
	}
	servers, ok := v.(map[string]any)
	if !ok {
		return "", ServerAbsent, fmt.Errorf("mcpServers in config is not a JSON object (found %T)", v)
	}
	raw, found := servers[name]
	if !found {
		return "", ServerAbsent, nil
	}
	entry, ok := raw.(map[string]any)
	if !ok {
		return "", ServerMalformed, nil
	}
	c, has := entry["command"]
	if !has {
		return "", ServerRemote, nil
	}
	if s, ok := c.(string); ok && s != "" {
		return s, ServerLocal, nil
	}
	return "", ServerMalformed, nil
}
