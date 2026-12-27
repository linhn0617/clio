package claudeconfig

import (
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/linhn0617/clio/internal/shellwords"
)

// recallMatcher is every SessionStart source except `fork`: a forked session
// already carries its parent's context, so a digest would only repeat it.
const recallMatcher = "startup|resume|clear|compact"

// fileHistoryMatcher: the file-history hook also fires on Bash, where it stays
// silent unless the command names an existing file under cwd. Older clio wrote
// readMatcher alone.
const (
	fileHistoryMatcher = "Read|Bash"
	readMatcher        = "Read"
)

// recallTimeout (seconds) replaces Claude Code's 600 s default: a cold-cache
// read of a large index must not hold session startup hostage.
const recallTimeout = 10

// fileHistoryTimeout (seconds): the hook runs on every Read and Bash.
const fileHistoryTimeout = 10

// What an entry must fire on to be complete. `fork` is not listed (see
// recallMatcher).
var (
	recallSources    = []string{"startup", "resume", "clear", "compact"}
	fileHistoryTools = []string{"Read", "Bash"}
)

// FileHistoryInstall reports what installing the file-history hook actually did,
// so callers describe the real mutation instead of guessing beforehand.
type FileHistoryInstall struct {
	Added     bool   // no clio file-history entry existed; a Read|Bash group was added
	Upgraded  bool   // an older matcher:"Read" entry was retargeted or moved to Read|Bash
	Collapsed int    // duplicate clio file-history entries removed
	Misplaced string // matcher of a clio entry left in place, when the entries together miss Read or Bash
	Limited   bool   // Read or Bash is missed (instead of Misplaced) and an entry has an "if"
	Pattern   string // instead of either: a matcher left in place whose reach clio does not know
	Refresh
}

// RecallInstall is FileHistoryInstall's counterpart for the recall hook.
type RecallInstall struct {
	Added     bool // no clio recall entry existed; a matched group was added
	Upgraded  bool // an entry in an unmatched group got the matcher, in place or in its own group
	Collapsed int  // duplicate clio recall entries removed
	// Conditional: every recall entry has an "if" (hasCondition), so none runs: Claude
	// Code evaluates "if" only for tool events. They stay, and none is added.
	Conditional bool
	Refresh
}

// Refresh counts the entries whose command was rewritten to the current binary.
type Refresh struct {
	Updated  int // ran another binary, or the same one written differently
	Unquoted int // had the broken unquoted space-path shape
}

// HookInstall reports what one install did to each hook.
type HookInstall struct {
	Recall      RecallInstall
	FileHistory FileHistoryInstall
}

// AddClioHooks registers the recall SessionStart hook and the file-history
// PreToolUse(Read|Bash) hook in ONE mutation, so the settings file's .bak is the
// pre-install content and the install is atomic. An empty fileHistoryCmd means
// the user opted out: any existing clio file-history hook is removed instead.
func AddClioHooks(settingsPath, recallCmd, fileHistoryCmd string) error {
	_, err := InstallClioHooks(settingsPath, recallCmd, fileHistoryCmd)
	return err
}

// InstallClioHooks is AddClioHooks that also reports what happened to the
// file-history hook (the zero value when it was opted out or already settled).
func InstallClioHooks(settingsPath, recallCmd, fileHistoryCmd string) (FileHistoryInstall, error) {
	res, err := InstallHooks(settingsPath, recallCmd, fileHistoryCmd)
	return res.FileHistory, err
}

// InstallHooks is AddClioHooks that reports what happened to both hooks. Every
// clio entry that stays runs the given commands: an entry left from another
// install may name a binary that has since moved.
func InstallHooks(settingsPath, recallCmd, fileHistoryCmd string) (HookInstall, error) {
	var res HookInstall
	err := mutate(settingsPath, func(root map[string]any) error {
		var err error
		if res.Recall, err = installRecall(root, recallCmd); err != nil {
			return err
		}
		if fileHistoryCmd == "" {
			return removeHookEntriesIn(root, "PreToolUse", isClioFileHistory)
		}
		res.FileHistory, err = installFileHistory(root, fileHistoryCmd)
		return err
	})
	return res, err
}

// RemoveClioHooks removes both of clio's hooks in one mutation, keeping foreign
// hooks (co-grouped ones included) and dropping emptied event keys.
func RemoveClioHooks(settingsPath string) error {
	return mutate(settingsPath, func(root map[string]any) error {
		if err := removeHookEntriesIn(root, "SessionStart", isClioRecall); err != nil {
			return err
		}
		if err := removeHookEntriesIn(root, "PreToolUse", isClioFileHistory); err != nil {
			return err
		}
		if hooks, ok := root["hooks"].(map[string]any); ok && len(hooks) == 0 {
			delete(root, "hooks") // leave no empty object behind
		}
		return nil
	})
}

// installRecall makes clio's recall hook fire once per SessionStart source, running
// command. An entry the user placed under their own matcher keeps that matcher.
func installRecall(root map[string]any, command string) (res RecallInstall, err error) {
	hooks, err := objKey(root, "hooks")
	if err != nil {
		return res, err
	}
	ss, err := arrKey(hooks, "SessionStart")
	if err != nil {
		return res, err
	}
	before := countEntries(ss, isClioRecall)
	ss, res.Upgraded = upgradeLegacyRecall(ss)
	if before == 0 {
		ss = append(ss, clioGroup(recallMatcher, command, recallTimeout))
		res.Added = true
	}
	ss = dropDuplicates(ss, isClioRecall)
	if !res.Added {
		res.Collapsed = before - countEntries(ss, isClioRecall)
	}
	res.Conditional = recallConditional(ss)
	res.Refresh = refreshCommands(ss, recallBinary, command)
	hooks["SessionStart"] = ss
	root["hooks"] = hooks
	return res, nil
}

// clioGroup is the group a fresh install writes. The timeout is explicit because
// the reference default is 600 s: a stall must fail fast.
func clioGroup(matcher, command string, timeout int) map[string]any {
	return map[string]any{
		"matcher": matcher,
		"hooks": []any{
			map[string]any{"type": "command", "command": command, "timeout": timeout},
		},
	}
}

// clioEntry is one hook entry the recognisers accept, with its place in the file.
type clioEntry struct {
	group, hook int
	matcher     any
	fields      map[string]any
}

func clioEntries(groups []any, match func(string) bool) []clioEntry {
	var out []clioEntry
	for i, g := range groups {
		gm, hs, _ := groupHooks(g)
		for j, h := range hs {
			if hookCommandMatches(h, match) {
				out = append(out, clioEntry{group: i, hook: j, matcher: gm["matcher"], fields: h.(map[string]any)})
			}
		}
	}
	return out
}

func countEntries(groups []any, match func(string) bool) int {
	return len(clioEntries(groups, match))
}

// isUserEntry reports whether a clio entry carries a field clio never writes, such
// as "if". Such a field can narrow when the entry fires in ways clio does not
// evaluate, so install only updates its command: it is neither merged with nor
// counted as covering another entry, and its matcher stays.
func isUserEntry(fields map[string]any) bool {
	for k := range fields {
		if k != "type" && k != "command" && k != "timeout" {
			return true
		}
	}
	return false
}

// hasCondition reports whether an entry has an "if" that can keep it from running.
// Claude Code treats an empty one as none; the entry is still the user's (isUserEntry).
func hasCondition(fields map[string]any) bool {
	cond, has := fields["if"]
	return has && cond != ""
}

// dropDuplicates removes the clio entries (those match accepts) that would only
// repeat another one, whose matcher is known to fire on everything theirs does
// (matcherWithin: only name lists are compared, so a pattern stays unless the other
// one has the same pattern or matches everything). Of two equal ones the first stays.
// Entries that each fire on something of their own all stay, as do the user's
// (isUserEntry) and foreign hooks; a group left empty is removed.
func dropDuplicates(groups []any, match func(string) bool) []any {
	var entries []clioEntry
	for _, e := range clioEntries(groups, match) {
		if !isUserEntry(e.fields) {
			entries = append(entries, e)
		}
	}
	drop := map[int]map[int]bool{} // group index → hook indexes
	for i, e := range entries {
		for j, other := range entries {
			if i == j || !matcherWithin(e.matcher, other.matcher) || (i < j && matcherWithin(other.matcher, e.matcher)) {
				continue
			}
			if drop[e.group] == nil {
				drop[e.group] = map[int]bool{}
			}
			drop[e.group][e.hook] = true
			break
		}
	}
	out := make([]any, 0, len(groups))
	for i, g := range groups {
		if len(drop[i]) == 0 {
			out = append(out, g)
			continue
		}
		gm, hs, _ := groupHooks(g)
		kept := make([]any, 0, len(hs))
		for j, h := range hs {
			if !drop[i][j] {
				kept = append(kept, h)
			}
		}
		if len(kept) > 0 {
			gm["hooks"] = kept
			out = append(out, g)
		}
	}
	return out
}

// refreshCommands makes every clio entry resolve recognises run command.
func refreshCommands(groups []any, resolve func(string) (string, bool, bool), command string) (res Refresh) {
	for _, g := range groups {
		_, hs, _ := groupHooks(g)
		for _, h := range hs {
			hm, _ := h.(map[string]any)
			old, _ := hm["command"].(string)
			_, unquoted, ok := resolve(old)
			switch {
			case !ok || old == command:
				continue
			case unquoted:
				res.Unquoted++
			default:
				res.Updated++
			}
			hm["command"] = command
		}
	}
	return res
}

// isUnmatchedGroup reports whether a group has no matcher (absent or ""), the
// shape older clio versions wrote; a user-chosen matcher is left alone.
func isUnmatchedGroup(gm map[string]any) bool {
	m, has := gm["matcher"]
	return !has || m == ""
}

// upgradeLegacyRecall rewrites clio recall entries in unmatched groups: a group
// holding only clio entries gains the matcher (and the timeout, unless one is
// set) in place; from a group shared with foreign hooks, or with a clio entry the
// user customised (isUserEntry), the other clio entries are removed, leaving the
// rest firing exactly as before, and move to a matched group of their own unless
// another entry already covers every source.
// Commands are left to refreshCommands.
func upgradeLegacyRecall(ss []any) (out []any, upgraded bool) {
	moved := ""
	for _, g := range ss {
		gm, hs, ok := groupHooks(g)
		if !ok || !isUnmatchedGroup(gm) {
			continue
		}
		var foreign, clio []any
		for _, h := range hs {
			if hookIsClioRecall(h) && !isUserEntry(h.(map[string]any)) {
				clio = append(clio, h)
			} else {
				foreign = append(foreign, h)
			}
		}
		switch {
		case len(clio) == 0:
		case len(foreign) == 0:
			gm["matcher"] = recallMatcher
			for _, h := range clio {
				if hm := h.(map[string]any); hm["timeout"] == nil {
					hm["timeout"] = recallTimeout
				}
			}
			upgraded = true
		default:
			gm["hooks"] = foreign
			if moved == "" {
				moved = clio[0].(map[string]any)["command"].(string)
			}
		}
	}
	if moved != "" && !hasFullEntry(ss, isClioRecall, recallSources) {
		ss = append(ss, clioGroup(recallMatcher, moved, recallTimeout))
		upgraded = true
	}
	return ss, upgraded
}

// HasSessionStartHook reports whether clio's recall hook is registered.
func HasSessionStartHook(settingsPath string) (bool, error) {
	root, err := load(settingsPath)
	if err != nil {
		return false, err
	}
	hooks, ok := root["hooks"].(map[string]any)
	if !ok {
		return false, nil
	}
	ss, ok := hooks["SessionStart"].([]any)
	if !ok {
		return false, nil
	}
	return sessionStartHasClio(ss), nil
}

// HasLegacySessionStartHook reports whether a clio recall entry sits in an
// unmatched SessionStart group — the shape install-hook upgrades.
func HasLegacySessionStartHook(settingsPath string) (bool, error) {
	root, err := load(settingsPath)
	if err != nil {
		return false, err
	}
	hooks, ok := root["hooks"].(map[string]any)
	if !ok {
		return false, nil
	}
	ss, ok := hooks["SessionStart"].([]any)
	if !ok {
		return false, nil
	}
	for _, g := range ss {
		if gm, ok := g.(map[string]any); ok && isUnmatchedGroup(gm) && groupIsClioRecall(gm) {
			return true, nil
		}
	}
	return false, nil
}

// objKey returns root[key] as an object, creating an empty one if absent/null,
// and refusing if it holds meaningful non-object data.
func objKey(m map[string]any, key string) (map[string]any, error) {
	v, ok := m[key]
	if !ok || v == nil {
		nm := map[string]any{}
		m[key] = nm
		return nm, nil
	}
	o, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s in config is not a JSON object (found %T); refusing to modify", key, v)
	}
	return o, nil
}

// arrKey returns m[key] as an array, empty if absent/null, refusing non-array data.
func arrKey(m map[string]any, key string) ([]any, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return []any{}, nil
	}
	a, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s in config is not a JSON array (found %T); refusing to modify", key, v)
	}
	return a, nil
}

func sessionStartHasClio(ss []any) bool {
	for _, g := range ss {
		if groupIsClioRecall(g) {
			return true
		}
	}
	return false
}

// groupIsClioRecall reports whether a SessionStart group contains clio's recall hook.
func groupIsClioRecall(group any) bool {
	gm, ok := group.(map[string]any)
	if !ok {
		return false
	}
	hs, ok := gm["hooks"].([]any)
	if !ok {
		return false
	}
	for _, h := range hs {
		if hookIsClioRecall(h) {
			return true
		}
	}
	return false
}

// hookIsClioRecall reports whether one hook entry is clio's recall hook.
func hookIsClioRecall(h any) bool {
	hm, ok := h.(map[string]any)
	if !ok {
		return false
	}
	cmd, ok := hm["command"].(string)
	return ok && isClioRecall(cmd)
}

// installFileHistory makes one clio file-history entry fire for both Read and Bash,
// running command.
//   - Clio entries whose matchers cover both between them count as installed.
//   - The shape an older clio wrote, matcher exactly "Read", is upgraded when no
//     entry covers both: a clio-only group is retargeted in place (position and
//     other fields kept); from a group shared with foreign hooks only clio's entry
//     moves, to a new Read|Bash group (Upgraded).
//   - Entries that then only repeat another one are removed (Collapsed).
//   - Entries that still miss one of the two are the user's placement: their
//     matchers stay, the gap is reported (Misplaced, Limited or Pattern), and no second
//     group is added (it would fire twice on the tool they already cover).
//   - An entry with a field clio does not write (isUserEntry) is left as it is.
//   - With no clio entry at all, a Read|Bash group is added (Added).
func installFileHistory(root map[string]any, command string) (res FileHistoryInstall, err error) {
	hooks, err := objKey(root, "hooks")
	if err != nil {
		return res, err
	}
	pt, err := arrKey(hooks, "PreToolUse")
	if err != nil {
		return res, err
	}
	before := countEntries(pt, isClioFileHistory)
	if before == 0 {
		pt = append(pt, clioGroup(fileHistoryMatcher, command, fileHistoryTimeout))
		res.Added = true
	} else {
		if !hasFullEntry(pt, isClioFileHistory, fileHistoryTools) {
			pt, res.Upgraded = upgradeReadOnly(pt)
		}
		pt = dropDuplicates(pt, isClioFileHistory)
		res.Collapsed = before - countEntries(pt, isClioFileHistory)
		switch c, pattern := fileHistoryCoverage(pt); c {
		case Unknown:
			res.Pattern = fmt.Sprint(pattern)
		case Limited:
			res.Limited = true
		case NotCovered:
			res.Misplaced = fmt.Sprint(clioEntries(pt, isClioFileHistory)[0].matcher)
		}
	}
	res.Refresh = refreshCommands(pt, fileHistoryBinary, command)
	hooks["PreToolUse"] = pt
	root["hooks"] = hooks
	return res, nil
}

// upgradeReadOnly turns one clio entry under the older "Read" matcher into a
// Read|Bash one, preferring a group it can retarget in place over moving the entry
// out of a group shared with foreign hooks or entries the user customised.
func upgradeReadOnly(pt []any) (out []any, upgraded bool) {
	sharedGroup, sharedHook := -1, -1
	for i, g := range pt {
		gm, hs, ok := groupHooks(g)
		if !ok || !isExactReadMatcher(gm["matcher"]) {
			continue
		}
		first, clio := -1, 0
		for j, h := range hs {
			if hookCommandMatches(h, isClioFileHistory) && !isUserEntry(h.(map[string]any)) {
				if clio++; first < 0 {
					first = j
				}
			}
		}
		switch {
		case clio == 0:
		case clio == len(hs):
			if hm := hs[first].(map[string]any); hm["timeout"] == nil {
				hm["timeout"] = fileHistoryTimeout
			}
			gm["matcher"] = fileHistoryMatcher
			return pt, true
		case sharedGroup < 0:
			sharedGroup, sharedHook = i, first
		}
	}
	if sharedGroup < 0 {
		return pt, false
	}
	gm, hs, _ := groupHooks(pt[sharedGroup])
	moved := hs[sharedHook].(map[string]any)["command"].(string)
	gm["hooks"] = append(append([]any{}, hs[:sharedHook]...), hs[sharedHook+1:]...)
	return append(pt, clioGroup(fileHistoryMatcher, moved, fileHistoryTimeout)), true
}

// hasFullEntry reports whether one entry match accepts, not customised by the user
// (isUserEntry), sits under a matcher covering all of events.
func hasFullEntry(groups []any, match func(string) bool, events []string) bool {
	for _, e := range clioEntries(groups, match) {
		full := !isUserEntry(e.fields)
		for _, ev := range events {
			full = full && matcherCoversTool(e.matcher, ev)
		}
		if full {
			return true
		}
	}
	return false
}

// Coverage says whether clio's file-history entries run on every Read and Bash.
type Coverage int

const (
	NotCovered Coverage = iota // Read or Bash is missed
	Covered                    // the entries cover the two between them
	Limited                    // Read or Bash is missed, but an entry with an "if" exists
	Unknown                    // the name lists miss one, and what a pattern covers is not known
)

// fileHistoryCoverage judges the clio file-history entries together. An entry with
// an "if" does not count, since it fires only when that matches, and neither does
// one under a pattern (see matcherNames). For Unknown, pattern is the first such
// matcher.
func fileHistoryCoverage(pt []any) (c Coverage, pattern any) {
	entries := clioEntries(pt, isClioFileHistory)
	covered := true
	for _, tool := range fileHistoryTools {
		found := false
		for _, e := range entries {
			found = found || (!hasCondition(e.fields) && matcherCoversTool(e.matcher, tool))
		}
		covered = covered && found
	}
	if covered {
		return Covered, nil
	}
	for _, e := range entries {
		if hasCondition(e.fields) {
			c = Limited
		} else if isPattern(e.matcher) {
			return Unknown, e.matcher
		}
	}
	return c, nil
}

// recallConditional reports whether clio recall entries exist and all have an "if".
func recallConditional(ss []any) bool {
	entries := clioEntries(ss, isClioRecall)
	for _, e := range entries {
		if !hasCondition(e.fields) {
			return false
		}
	}
	return len(entries) > 0
}

// matchesAll reports a matcher that fires on everything: absent, "" or "*".
func matchesAll(matcher any) bool {
	return matcher == nil || matcher == "" || matcher == "*"
}

// matcherNames splits a matcher that is a plain list of names: separated by `|` or
// `,`, each made of letters, digits, `_` and `-`, with spaces allowed around it.
// Anything else but a match-all is a pattern (ok is false). Claude Code runs a
// pattern as a JavaScript regex, which Go's regexp reads differently, so clio does
// not interpret one: a wrong guess would remove the entry that works.
func matcherNames(matcher any) (names []string, ok bool) {
	m, _ := matcher.(string)
	names = strings.FieldsFunc(m, func(r rune) bool { return r == '|' || r == ',' })
	for i, n := range names {
		names[i] = strings.Trim(n, " ")
		if names[i] == "" || strings.Trim(names[i], nameChars) != "" {
			return nil, false
		}
	}
	return names, len(names) > 0
}

const nameChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-"

// isPattern reports a matcher whose reach clio does not know (see matcherNames).
func isPattern(matcher any) bool {
	_, ok := matcherNames(matcher)
	return !ok && !matchesAll(matcher)
}

// matcherCoversTool reports whether a matcher is known to fire for the named tool:
// it matches everything or lists the name.
func matcherCoversTool(matcher any, tool string) bool {
	names, _ := matcherNames(matcher)
	return matchesAll(matcher) || slices.Contains(names, tool)
}

// matcherWithin reports whether matcher b is known to fire on everything a does: b
// matches everything, the two are the same, or both are name lists and b has every
// name of a.
func matcherWithin(a, b any) bool {
	if matchesAll(b) || reflect.DeepEqual(a, b) {
		return true
	}
	names, ok := matcherNames(a)
	for _, n := range names {
		ok = ok && matcherCoversTool(b, n)
	}
	return ok
}

// isExactReadMatcher reports the shape an older clio wrote: a name list whose every
// item is "Read" (so `Read` and ` Read `, but not `Read|Bash`).
func isExactReadMatcher(matcher any) bool {
	names, ok := matcherNames(matcher)
	for _, n := range names {
		ok = ok && n == readMatcher
	}
	return ok
}

// groupHooks returns a group's hooks array, or nil/false for a malformed group.
func groupHooks(g any) (gm map[string]any, hs []any, ok bool) {
	gm, ok = g.(map[string]any)
	if !ok {
		return nil, nil, false
	}
	hs, ok = gm["hooks"].([]any)
	return gm, hs, ok
}

// HasPreToolUseReadHook reports whether clio's file-context hook is fully
// registered: its entries fire on every Read and Bash between them. An older
// Read-only entry is not (install-hook upgrades it).
func HasPreToolUseReadHook(settingsPath string) (bool, error) {
	c, err := FileHistoryCoverage(settingsPath)
	return c == Covered, err
}

// FileHistoryCoverage reports how far the file-history entries in settingsPath
// cover Read and Bash.
func FileHistoryCoverage(settingsPath string) (Coverage, error) {
	pt, err := eventGroups(settingsPath, "PreToolUse")
	c, _ := fileHistoryCoverage(pt)
	return c, err
}

// RecallConditional reports whether every clio recall entry in settingsPath has an
// "if" (false when there is none).
func RecallConditional(settingsPath string) (bool, error) {
	ss, err := eventGroups(settingsPath, "SessionStart")
	return recallConditional(ss), err
}

func eventGroups(settingsPath, event string) ([]any, error) {
	root, err := load(settingsPath)
	if err != nil {
		return nil, err
	}
	hooks, _ := root["hooks"].(map[string]any)
	groups, _ := hooks[event].([]any)
	return groups, nil
}

// HasAnyClioHookEntries reports whether any clio hook entry exists at all,
// regardless of matcher — what uninstall needs, since a misplaced entry still
// deserves removal even though it would never fire.
func HasAnyClioHookEntries(settingsPath string) (recall, fileHistory bool, err error) {
	recall, err = hasHookEntry(settingsPath, "SessionStart", isClioRecall)
	if err != nil {
		return false, false, err
	}
	fileHistory, err = hasHookEntry(settingsPath, "PreToolUse", isClioFileHistory)
	return recall, fileHistory, err
}

// removeHookEntriesIn drops every hook entry under event whose command matches,
// preserving co-grouped foreign entries and deleting an emptied event key.
func removeHookEntriesIn(root map[string]any, event string, match func(string) bool) error {
	hooks, err := objKey(root, "hooks")
	if err != nil {
		return err
	}
	groups, err := arrKey(hooks, event)
	if err != nil {
		return err
	}
	kept := make([]any, 0, len(groups))
	for _, g := range groups {
		gm, ok := g.(map[string]any)
		if !ok {
			kept = append(kept, g)
			continue
		}
		hs, ok := gm["hooks"].([]any)
		if !ok {
			kept = append(kept, g)
			continue
		}
		keptHooks := make([]any, 0, len(hs))
		for _, h := range hs {
			if !hookCommandMatches(h, match) {
				keptHooks = append(keptHooks, h)
			}
		}
		if len(keptHooks) == 0 {
			continue // the group held only clio's entries; drop it
		}
		gm["hooks"] = keptHooks
		kept = append(kept, gm)
	}
	if len(kept) == 0 {
		delete(hooks, event)
	} else {
		hooks[event] = kept
	}
	root["hooks"] = hooks
	return nil
}

// hasHookEntry reports whether any entry under event has a matching command.
func hasHookEntry(settingsPath, event string, match func(string) bool) (bool, error) {
	root, err := load(settingsPath)
	if err != nil {
		return false, err
	}
	hooks, ok := root["hooks"].(map[string]any)
	if !ok {
		return false, nil
	}
	groups, ok := hooks[event].([]any)
	if !ok {
		return false, nil
	}
	return groupsHave(groups, match), nil
}

func groupsHave(groups []any, match func(string) bool) bool {
	for _, g := range groups {
		gm, ok := g.(map[string]any)
		if !ok {
			continue
		}
		hs, ok := gm["hooks"].([]any)
		if !ok {
			continue
		}
		for _, h := range hs {
			if hookCommandMatches(h, match) {
				return true
			}
		}
	}
	return false
}

func hookCommandMatches(h any, match func(string) bool) bool {
	hm, ok := h.(map[string]any)
	if !ok {
		return false
	}
	cmd, ok := hm["command"].(string)
	return ok && match(cmd)
}

// ShellQuote makes path safe to embed as the first word of a hook command
// (Claude Code runs it through a shell). A path with no whitespace or shell
// metacharacter is returned unchanged so existing installs stay byte-identical;
// otherwise POSIX single quotes, with an embedded ' written as '\”.
func ShellQuote(path string) string {
	if path != "" && !strings.ContainsAny(path, " \t\n\r'\"\\$`&|;<>()*?[]{}!#~") {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// clioNameRe is the base names clio is installed under: `clio`, or a release
// asset left as downloaded (`clio-<os>-<arch>`, the OS and arch names
// release.yml builds with), each optionally with .exe. Deliberately not `clio-*`:
// a hook recognised here is removed on uninstall, so another tool's hook must
// never match.
var clioNameRe = regexp.MustCompile(`^clio(-(darwin|linux|windows)-(amd64|arm64))?(\.exe)?$`)

// IsClioName reports whether a binary path's base name is one of clio's. Hooks
// written for any other name would not be recognised again.
func IsClioName(path string) bool {
	return clioNameRe.MatchString(filepath.Base(path))
}

// clioBinaryOf returns the binary path of a `<…/clio> args…` command: the exact
// argument shape is required, the binary may live anywhere. The legacy unquoted
// shape (a path with spaces) is resolved to the whole path and reported as
// unquoted, since the shell splits it and that hook never runs.
func clioBinaryOf(command, suffix string, args ...string) (bin string, unquoted, ok bool) {
	f, split := shellwords.Split(command)
	if split && len(f) == 1+len(args) && IsClioName(f[0]) {
		match := true
		for i, a := range args {
			if f[1+i] != a {
				match = false
				break
			}
		}
		if match {
			return f[0], false, true
		}
	}
	if isUnquotedClio(command, suffix) {
		return strings.TrimRight(strings.TrimSuffix(command, suffix), " \t"), true, true
	}
	return "", false, false
}

func fileHistoryBinary(command string) (string, bool, bool) {
	return clioBinaryOf(command, " file-history --hook", "file-history", "--hook")
}

func recallBinary(command string) (string, bool, bool) {
	return clioBinaryOf(command, " recall", "recall")
}

// isClioFileHistory identifies the `<…/clio> file-history --hook` command with
// the same exact-shape rule as isClioRecall: any binary path, exact arguments.
func isClioFileHistory(command string) bool {
	_, _, ok := fileHistoryBinary(command)
	return ok
}

// isClioRecall identifies a `<…/clio> recall` hook command, regardless of the
// binary's absolute path so it stays removable across reinstalls, but tightly
// enough that unrelated commands (e.g. `clio-helper recall`) do not match.
func isClioRecall(command string) bool {
	_, _, ok := recallBinary(command)
	return ok
}

// isUnquotedClio recognises the shape clio wrote before it quoted the binary path:
// an absolute path containing whitespace, unquoted, so the shell splits it and the
// hook never ran. It must stay recognisable so install can repair it and uninstall
// can remove it. Only a bare absolute path qualifies (no quote or shell
// metacharacter), so a foreign command that merely ends in `/clio recall` is not
// taken for ours. A wrapper such as `/usr/bin/env /opt/clio recall` is told apart
// heuristically: a split path's later pieces continue a directory name, while a
// wrapper's later argument is a path of its own, so any piece after the first that
// starts with /, ~, ./ or ../ (or is . or ..) marks a foreign command. The limits: a real path with a
// space followed by / (`/a /b/clio`) is not recognised, and a wrapper whose
// argument is relative without ./ or ../ (`/usr/bin/env bin/clio recall`) is
// still taken for clio's; `./` and `../` pieces are told apart, at the cost of a
// real directory name ending in ` .` (`/a/My ./clio`) no longer being recognised.
func isUnquotedClio(command, suffix string) bool {
	if !strings.HasSuffix(command, suffix) {
		return false
	}
	exe := strings.TrimRight(strings.TrimSuffix(command, suffix), " \t")
	if !strings.HasPrefix(exe, "/") || !strings.ContainsAny(exe, " \t") ||
		strings.ContainsAny(exe, "\n\r'\"\\$`&|;<>()*?[]{}!#~") || !IsClioName(exe) {
		return false
	}
	for _, f := range strings.Fields(exe)[1:] {
		if strings.HasPrefix(f, "/") || strings.HasPrefix(f, "~") ||
			strings.HasPrefix(f, "./") || strings.HasPrefix(f, "../") || f == "." || f == ".." {
			return false
		}
	}
	return true
}
