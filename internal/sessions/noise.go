package sessions

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/linhn0617/clio/internal/shellwords"
)

// tempRoots are scratch locations, under both spellings macOS uses for them.
var tempRoots = []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}

var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// noiseCommand reports a command that says nothing about where work stands: a
// wait, a lone look around, or work on temp files. Where output was sent does
// not count as working on temp files, and neither does project's own path.
// Anything it cannot read is kept: a stray line costs less than a lost command.
// debt: 引號內含空白的字串（bash -c "…"、python -c "…"）裡的暫存路徑不辨識，
// 截斷到儲存上限的指令也一律保留；這類雜訊常擠掉有用指令時再補。
func noiseCommand(cmd, project string) bool {
	toks, ok := shellwords.Scan(StripHeredocBodies(cmd))
	if !ok {
		return false
	}
	project = strings.TrimRight(project, "/")
	var segments [][]string // words of each simple command, output targets left out
	var words []string
	end := func() {
		if len(words) > 0 {
			segments = append(segments, words)
			words = nil
		}
	}
	var redirect string // the redirect operator whose target comes next
	heredoc, wrote := false, false
	for _, t := range toks {
		if t.Op {
			redirect = ""
			isRedirect := strings.ContainsAny(t.Text, "<>")
			if strings.ContainsAny(t.Text, ";()\n") || (!isRedirect && strings.ContainsAny(t.Text, "|&")) {
				end()
			}
			// `<(` and `>(` open a command, not a target.
			if isRedirect && !strings.Contains(t.Text, "(") {
				redirect = t.Text
				heredoc = heredoc || strings.Contains(t.Text, "<<")
			}
			continue
		}
		op := redirect
		redirect = ""
		switch {
		case strings.Contains(op, "<<"): // a delimiter or here-string: data
		case strings.Contains(op, ">"):
			if strings.Trim(t.Text, "0123456789-") != "" && t.Text != "/dev/null" && !isTempPath(t.Text, project) {
				wrote = true
			}
		default:
			words = append(words, t.Text)
		}
	}
	end()

	// What follows a wait says what the wait was for.
	for len(segments) > 1 && commandName(segments[0]) == "sleep" {
		segments = segments[1:]
	}
	for _, seg := range segments {
		if commandName(seg) == "tee" {
			continue // its arguments are where output went
		}
		if slices.ContainsFunc(seg, func(w string) bool { return refersToTemp(w, project) }) {
			return true
		}
	}
	if len(segments) != 1 {
		return false
	}
	switch commandName(segments[0]) {
	case "sleep":
		return true
	case "cd", "ls", "pwd", "cat", "echo":
		return !(heredoc && wrote) // writing a file is not a look around
	}
	return false
}

// commandName is the base name of a simple command, past its assignments.
func commandName(words []string) string {
	for _, w := range words {
		if !envAssignment.MatchString(w) {
			return path.Base(w)
		}
	}
	return ""
}

// refersToTemp reports whether one shell word names a temp location, alone or
// as the value of NAME=, --flag= or -o. A word with spaces is prose or a script
// unless it is itself an absolute path.
func refersToTemp(word, project string) bool {
	if name, value, ok := strings.Cut(word, "="); ok && !strings.ContainsAny(name, " \t\n/") {
		word = value
	} else if len(word) > 2 && word[0] == '-' && word[1] != '-' && word[2] == '/' {
		word = word[2:]
	}
	if strings.ContainsAny(word, " \t\n") && !path.IsAbs(word) {
		return false
	}
	return isTempPath(strings.TrimRight(word, "`"), project)
}

// isTempPath reports a path under a temp root, or with a "scratchpad" element.
// A path inside project is judged below it, so a project that itself lives in a
// temp directory keeps its files.
func isTempPath(p, project string) bool {
	if project != "" && (p == project || strings.HasPrefix(p, project+"/")) {
		p = "." + p[len(project):]
	}
	if !strings.Contains(p, "/") {
		return false // a bare word is as likely a search term as a directory
	}
	if path.IsAbs(p) {
		p = path.Clean(p)
		for _, root := range tempRoots {
			if p == root || strings.HasPrefix(p, root+"/") {
				return true
			}
		}
	}
	return slices.Contains(strings.Split(p, "/"), "scratchpad")
}

// heredocStart finds `<<WORD`, `<<-WORD`, `<<'WORD'` or `<<"WORD"` (not `<<<`). A delimiter never
// starts with a digit and `<<` is not preceded by `(`, so `$((1<<2))` and `((x<<2))` shifts are not heredocs.
var heredocStart = regexp.MustCompile(`(?:^|[^<(])<<(-?)\s*(?:'([^']+)'|"([^"]+)"|\\?([^\s;|&()<>'"\\0-9][^\s;|&()<>'"\\]*))`)

// StripHeredocBodies removes heredoc bodies (the lines after a `<<WORD` line up
// to the terminator line) so text that is only data is never read as part of a
// command and stray quotes inside it cannot unbalance a scan. The command line
// itself is kept. A heredoc marker inside a quoted string over-strips; that
// only drops words.
func StripHeredocBodies(command string) string {
	lines := strings.Split(command, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		out = append(out, lines[i])
		for _, m := range heredocStart.FindAllStringSubmatch(lines[i], -1) {
			word := m[2] + m[3] + m[4]
			for i++; i < len(lines); i++ {
				l := lines[i]
				if m[1] == "-" {
					l = strings.TrimLeft(l, "\t")
				}
				if l == word {
					break
				}
			}
		}
	}
	return strings.Join(out, "\n")
}
