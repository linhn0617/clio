package sessions

import (
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/linhn0617/clio/internal/shellwords"
)

// tempRoots are scratch locations, under both spellings macOS uses for them.
var tempRoots = []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}

var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// lookArounds only move around or print what is already there; idleCommands
// only wait, succeed or read a clock. A command joins either list only if its
// output can never say where work stands.
var (
	lookArounds  = []string{"cd", "ls", "pwd", "cat", "echo"}
	idleCommands = []string{"sleep", "uptime", "date", "true", ":", "wait"}
)

// simpleCommand is one command of a line: its words, output targets left out.
type simpleCommand struct {
	words []string
	wrote bool // output redirected to a file outside the temp locations
	temp  bool // touches temp files only
}

// noiseCommand reports a command that says nothing about where work stands:
// every part of it is a wait, a look around, or work on temp files. One part
// that is none of these keeps the whole line. Where output was sent does not
// count as working on temp files, and neither does project's own path.
// Anything it cannot read is kept: a stray line costs less than a lost command.
// debt: a temp path inside a quoted string with spaces (bash -c "…", python -c
// "…") is not recognised, and a command cut at the storage limit is always kept;
// handle them if such noise starts crowding out real commands.
func noiseCommand(cmd, project string) bool {
	toks, ok := shellwords.Scan(StripHeredocBodies(cmd))
	if !ok {
		return false
	}
	project = strings.TrimRight(project, "/")
	// Scripts name their scratch directory once and then use the variable.
	vars := map[string]string{}
	expand := func(w string) string {
		return os.Expand(w, func(name string) string {
			if v, ok := vars[name]; ok {
				return v
			}
			return "$" + name
		})
	}
	var commands []simpleCommand
	var cur simpleCommand
	inTemp := false // a cd into a temp directory is in effect
	end := func() {
		words := cur.words
		if len(words) == 0 {
			cur = simpleCommand{}
			return
		}
		name := commandName(words)
		refers := slices.ContainsFunc(words, func(w string) bool { return refersToTemp(expand(w), project) })
		switch {
		case name == "tee": // its arguments are where output went
			cur.temp = !slices.ContainsFunc(words[1:], func(w string) bool {
				w = expand(w)
				return !strings.HasPrefix(w, "-") && w != "/dev/null" && !refersToTemp(w, project)
			})
		case name == "cd":
			inTemp = refers
			cur.temp = refers
		default:
			// Relative names are temp files too once inside a temp directory.
			cur.temp = refers || inTemp && !slices.ContainsFunc(words, func(w string) bool {
				w = expand(w)
				return path.IsAbs(w) && !refersToTemp(w, project)
			})
		}
		if name == "" || name == "export" {
			for _, w := range words {
				if envAssignment.MatchString(w) {
					k, v, _ := strings.Cut(w, "=")
					vars[k] = expand(v)
				}
			}
		}
		commands = append(commands, cur)
		cur = simpleCommand{}
	}
	var redirect string // the redirect operator whose target comes next
	for _, t := range toks {
		if t.Op {
			redirect = ""
			isRedirect := strings.ContainsAny(t.Text, "<>")
			if strings.ContainsAny(t.Text, ";()\n") || (!isRedirect && strings.ContainsAny(t.Text, "|&")) {
				end()
			}
			if strings.Contains(t.Text, ")") {
				inTemp = false // the subshell's cd ends with it
			}
			// `<(` and `>(` open a command, not a target.
			if isRedirect && !strings.Contains(t.Text, "(") {
				redirect = t.Text
			}
			continue
		}
		op := redirect
		redirect = ""
		switch {
		case strings.Contains(op, "<<"): // a delimiter or here-string: data
		case strings.Contains(op, ">"):
			target := expand(t.Text)
			if strings.Trim(target, "0123456789-") != "" && target != "/dev/null" && !isTempPath(target, project) {
				cur.wrote = true
			}
		default:
			cur.words = append(cur.words, t.Text)
		}
	}
	end()

	return len(commands) > 0 && !slices.ContainsFunc(commands, substantive)
}

// substantive reports a command that says something about the work.
func substantive(c simpleCommand) bool {
	name := commandName(c.words)
	switch {
	case c.temp || name == "": // a bare assignment does nothing by itself
		return false
	case slices.Contains(lookArounds, name) || slices.Contains(idleCommands, name):
		return c.wrote // writing a file is work
	}
	return true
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
