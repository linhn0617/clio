package claudeconfig

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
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

// What an entry must fire on to be complete; dropDuplicates compares entries by
// these. `fork` is not listed (see recallMatcher).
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
	Misplaced string // matcher of a clio entry left in place because it does not cover both Read and Bash
	Refresh
}

// RecallInstall is FileHistoryInstall's counterpart for the recall hook.
type RecallInstall struct {
	Added     bool // no clio recall entry existed; a matched group was added
	Upgraded  bool // an entry in an unmatched group got the matcher, in place or in its own group
	Collapsed int  // duplicate clio recall entries removed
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
	ss = dropDuplicates(ss, isClioRecall, recallSources)
	if !res.Added {
		res.Collapsed = before - countEntries(ss, isClioRecall)
	}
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

func countEntries(groups []any, match func(string) bool) int {
	n := 0
	for _, g := range groups {
		_, hs, _ := groupHooks(g)
		for _, h := range hs {
			if hookCommandMatches(h, match) {
				n++
			}
		}
	}
	return n
}

// dropDuplicates removes the clio entries (those match accepts) that would only
// repeat another one: every event their group's matcher covers is covered by an
// entry that stays. The entry covering most events stays, the first one on a tie.
// Entries the user split over different matchers therefore all stay, as does one
// whose matcher covers none of events, unless another has that same matcher.
// Foreign hooks stay; a group left empty is removed.
func dropDuplicates(groups []any, match func(string) bool, events []string) []any {
	type entry struct {
		group, hook int
		covers      []string
	}
	var entries []entry
	for i, g := range groups {
		gm, hs, _ := groupHooks(g)
		for j, h := range hs {
			if !hookCommandMatches(h, match) {
				continue
			}
			e := entry{group: i, hook: j}
			for _, ev := range events {
				if matcherCoversTool(gm["matcher"], ev) {
					e.covers = append(e.covers, ev)
				}
			}
			if len(e.covers) == 0 {
				e.covers = []string{fmt.Sprintf("matcher %v", gm["matcher"])}
			}
			entries = append(entries, e)
		}
	}
	sort.SliceStable(entries, func(a, b int) bool { return len(entries[a].covers) > len(entries[b].covers) })
	covered := map[string]bool{}
	drop := map[int]map[int]bool{} // group index → hook indexes
	for _, e := range entries {
		adds := false
		for _, ev := range e.covers {
			adds = adds || !covered[ev]
			covered[ev] = true
		}
		if !adds {
			if drop[e.group] == nil {
				drop[e.group] = map[int]bool{}
			}
			drop[e.group][e.hook] = true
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
// set) in place; from a group shared with foreign hooks the clio entries are
// removed, leaving the foreign hooks firing exactly as before, and move to a
// matched group of their own unless another entry already covers every source.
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
			if hookIsClioRecall(h) {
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
//   - A clio entry in a group whose matcher covers both counts as installed.
//   - The shape an older clio wrote, matcher exactly "Read", is upgraded when no
//     entry covers both: a clio-only group is retargeted in place (position and
//     other fields kept); from a group shared with foreign hooks only clio's entry
//     moves, to a new Read|Bash group (Upgraded).
//   - Entries that then only repeat another one are removed (Collapsed).
//   - With no entry covering both, one under any other matcher is the user's
//     placement: its matcher stays, it is reported in Misplaced, and no second
//     group is added (it would fire twice on the tool it already covers).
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
		pt = dropDuplicates(pt, isClioFileHistory, fileHistoryTools)
		res.Collapsed = before - countEntries(pt, isClioFileHistory)
		if !hasFullEntry(pt, isClioFileHistory, fileHistoryTools) {
			res.Misplaced = firstFileHistoryMatcher(pt)
		}
	}
	res.Refresh = refreshCommands(pt, fileHistoryBinary, command)
	hooks["PreToolUse"] = pt
	root["hooks"] = hooks
	return res, nil
}

// upgradeReadOnly turns one clio entry under the older "Read" matcher into a
// Read|Bash one, preferring a group it can retarget in place over moving the entry
// out of a group shared with foreign hooks.
func upgradeReadOnly(pt []any) (out []any, upgraded bool) {
	sharedGroup, sharedHook := -1, -1
	for i, g := range pt {
		gm, hs, ok := groupHooks(g)
		if !ok || !isExactReadMatcher(gm["matcher"]) {
			continue
		}
		first, clio := -1, 0
		for j, h := range hs {
			if hookCommandMatches(h, isClioFileHistory) {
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

// hasFullEntry reports whether an entry match accepts sits in a group whose
// matcher covers all of events.
func hasFullEntry(groups []any, match func(string) bool, events []string) bool {
	for _, g := range groups {
		gm, _, ok := groupHooks(g)
		if !ok || !groupsHave([]any{g}, match) {
			continue
		}
		full := true
		for _, ev := range events {
			full = full && matcherCoversTool(gm["matcher"], ev)
		}
		if full {
			return true
		}
	}
	return false
}

func firstFileHistoryMatcher(pt []any) string {
	for _, g := range pt {
		if gm, _, ok := groupHooks(g); ok && groupsHave([]any{g}, isClioFileHistory) {
			return fmt.Sprint(gm["matcher"])
		}
	}
	return ""
}

func groupCoversReadAndBash(gm map[string]any) bool {
	m := gm["matcher"]
	return matcherCoversTool(m, "Read") && matcherCoversTool(m, "Bash")
}

// exactListRe is Claude Code's "exact string / list" matcher alphabet: letters,
// digits, `_`, `-`, spaces, `,` and `|`.
var exactListRe = regexp.MustCompile(`^[A-Za-z0-9_\- ,|]+$`)

// matcherList splits an exact-list matcher on `|` and `,`, trimming each item.
func matcherList(m string) []string {
	items := strings.FieldsFunc(m, func(r rune) bool { return r == '|' || r == ',' })
	for i := range items {
		items[i] = strings.TrimSpace(items[i])
	}
	return items
}

// matcherCoversTool reports whether a hook matcher fires for the named tool,
// following Claude Code's hooks documentation (Matcher patterns): "*", "" or an
// absent matcher match everything; a matcher made only of letters, digits, `_`,
// `-`, spaces, `,` and `|` is a list of exact names; anything else is a
// JavaScript regex tested unanchored. Go's regexp stands in for the JS engine
// (equivalent on the simple patterns in real configs); a pattern that does not
// compile, or a non-string matcher, is treated as not covering.
func matcherCoversTool(matcher any, tool string) bool {
	if matcher == nil {
		return true
	}
	m, ok := matcher.(string)
	if !ok {
		return false
	}
	if m == "" || m == "*" {
		return true
	}
	if exactListRe.MatchString(m) {
		for _, item := range matcherList(m) {
			if item == tool {
				return true
			}
		}
		return false
	}
	re, err := regexp.Compile(m)
	return err == nil && re.MatchString(tool)
}

// isExactReadMatcher reports the shape an older clio wrote: an exact-list matcher
// whose every item is "Read" (so `Read` and ` Read `, but not `Read|Bash`).
func isExactReadMatcher(matcher any) bool {
	m, ok := matcher.(string)
	if !ok || !exactListRe.MatchString(m) {
		return false
	}
	items := matcherList(m)
	for _, it := range items {
		if it != readMatcher {
			return false
		}
	}
	return len(items) > 0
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
// registered: a clio entry sits in a group whose matcher covers both Read and
// Bash. An older Read-only entry is not (install-hook upgrades it).
func HasPreToolUseReadHook(settingsPath string) (bool, error) {
	root, err := load(settingsPath)
	if err != nil {
		return false, err
	}
	hooks, _ := root["hooks"].(map[string]any)
	pt, _ := hooks["PreToolUse"].([]any)
	return hasFullEntry(pt, isClioFileHistory, fileHistoryTools), nil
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
