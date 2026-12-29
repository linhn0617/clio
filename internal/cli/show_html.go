package cli

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"os"
	"os/user"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/linhn0617/clio/internal/ingest"
	"github.com/linhn0617/clio/internal/model"
	"github.com/linhn0617/clio/internal/sessions"
	"github.com/linhn0617/clio/internal/termsafe"
)

// html/template escapes every value for the place it is printed in. Never pass it
// template.HTML or another "already safe" type: all of this text comes from
// transcripts.
//
//go:embed show.html.tmpl
var showHTMLSource string

var showHTMLTemplate = template.Must(template.New("show").Parse(showHTMLSource))

type htmlPage struct {
	Title, Project, Started, ID, Note string
	Turns                             int
	ToolsOmitted, SubagentsOmitted    bool
	Main                              htmlTranscript
	Subagents                         []htmlSubagent
}

type htmlSubagent struct {
	N               int // position in the list; the ids start alike
	ID, Type, Title string
	Transcript      *htmlTranscript // nil when only listed
}

type htmlTranscript struct {
	Messages []htmlMessage
	CutAt    int // the --limit that left messages out, else 0
}

type htmlMessage struct {
	Class, Label, Time, Preview, Text string
	Folded                            bool
	LeftOut                           bool // it holds control codes: a notice stands in for it
}

var (
	// homeFolder is someone's home folder, on any machine and however it is mounted.
	homeFolder = regexp.MustCompile(`(?i)(?:^|/)(?:users|homes?|documents and settings)/[^/]+$|^/root$`)
	cutMark    = "\n…[truncated]…\n"
	notAlnum   = regexp.MustCompile(`[^0-9a-z]`)
	// cutWord is the unfinished word at a cut. Token characters are ASCII.
	cutWord = regexp.MustCompile(`[!-~]+$`)
	// aroundCut is the same on both sides of the mark ingest leaves in a very long message.
	aroundCut = regexp.MustCompile(`[^\n]*(\n…\[truncated\]…\n)[^\n]*`)
)

// htmlText prepares indexed text for a page that will be shared; ok is false when
// the text must not be shown. That is text with terminal control characters: one
// can hide a secret from the masking rules, and taking it out joins words that
// were apart, so there is no safe way to clean it. The rest is masked again, since
// the rules may have grown since it was indexed. Beyond that the page shows what
// the other formats show: what the rules miss, they miss here too.
func htmlText(s string) (text string, ok bool) {
	s = wholeRunes(strings.ReplaceAll(s, "\r\n", "\n"))
	if termsafe.Strip(s) != s {
		return "", false
	}
	return strings.ToValidUTF8(ingest.RedactText(s), "\uFFFD"), true
}

// wholeRunes drops the half character that a cut to a byte length leaves at the
// end. It is not a control code, though its bytes look like one.
func wholeRunes(s string) string {
	for i := len(s) - 1; i >= 0 && i >= len(s)-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			if !utf8.FullRuneInString(s[i:]) {
				return s[:i]
			}
			break
		}
	}
	return s
}

// htmlLabel is htmlText for a short field, which is left empty when it cannot be shown.
func htmlLabel(s string) string {
	text, _ := htmlText(s)
	return strings.TrimSpace(text)
}

// htmlCut is text that ingest cut to a length: its last word goes, because a
// secret under the cut is too short for the rule that would mask it.
func htmlCut(s string) string {
	if kept := cutWord.ReplaceAllString(s, ""); kept != s {
		return strings.TrimRight(kept, " ") + " …"
	}
	return s
}

// htmlTitle is a stored title, which ingest cuts to 100 characters.
func htmlTitle(title string) string {
	text := htmlLabel(title)
	if utf8.RuneCountInString(title) >= 100 {
		text = htmlCut(text)
	}
	return text
}

// htmlProject is the project folder's name, or "" when recorded is false: the path
// is then a guess from a folder name, in which a home folder cannot be told from a
// project. The full path would name the author's account; so would a home folder's
// own name, or a folder named after the account. Only this machine's account is
// known, and the home folder layouts above: the page says so.
func htmlProject(p string, recorded bool) string {
	if !recorded {
		return ""
	}
	slashed := func(p string) string { return strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/") }
	p = slashed(p)
	if p == "" {
		return ""
	}
	home, _ := os.UserHomeDir()
	home = slashed(home)
	if home != "" && strings.EqualFold(p, home) || homeFolder.MatchString(p) {
		return "~"
	}
	name := path.Base(p)
	accounts := []string{path.Base(home)}
	if u, err := user.Current(); err == nil {
		accounts = append(accounts, u.Username[strings.LastIndexByte(u.Username, '\\')+1:])
	}
	// Claude Code names a transcript folder after the path, each other character a dash.
	plain := func(s string) string { return notAlnum.ReplaceAllString(strings.ToLower(s), "-") } // debt: an account name with no ASCII letter or digit is all dashes and hides any folder of that length; compare runes if such accounts turn up
	for _, a := range accounts {
		if len(a) > 1 && a != "/" && strings.Contains(plain(name), plain(a)) {
			return ""
		}
	}
	return htmlLabel(name)
}

// htmlTime names the UTC offset, since the reader may be elsewhere.
func htmlTime(ts int64) string {
	if ts == 0 {
		return ""
	}
	return time.Unix(ts, 0).Format("2006-01-02 15:04 -07:00")
}

// htmlTranscriptOf converts sess's messages; more says that limit left some out.
func htmlTranscriptOf(sess sessions.Session, msgs []sessions.Message, more bool, limit int) htmlTranscript {
	var t htmlTranscript
	if more {
		t.CutAt = limit
	}
	for _, m := range msgs {
		hm := htmlMessage{Class: "other", Label: orPlaceholder(htmlLabel(m.Role), "Message"), Time: htmlTime(m.TS)}
		// The whole message is checked and masked, and then the lines at a cut go: a
		// rule may need one of them to see a secret below it. Only when a rule took
		// the mark itself for a value do the lines go first.
		text, ok := htmlText(m.Content)
		if ok && ingest.CutContent(m.Content) {
			if strings.Count(text, cutMark) < strings.Count(m.Content, cutMark) {
				text, _ = htmlText(aroundCut.ReplaceAllString(m.Content, "$1"))
			} else {
				text = aroundCut.ReplaceAllString(text, "$1")
			}
		}
		if ok && strings.TrimSpace(text) == "" {
			continue
		}
		// A tool call is "name summary", the summary cut to 200 bytes.
		if i := strings.IndexByte(m.Content, ' '); m.Role == model.RoleToolUse && i >= 0 && len(m.Content)-i-1 >= 200 && !strings.Contains(m.Content, "\n") {
			text = htmlCut(text)
		}
		hm.Text, hm.LeftOut = text, !ok
		switch m.Role {
		case model.RoleUser:
			hm.Class, hm.Label = "user", "User"
			if sess.ParentSession != "" {
				hm.Label = "Task" // written by the agent that started this one
			}
		case model.RoleAssistant:
			hm.Class, hm.Label = "assistant", "Assistant"
		case model.RoleToolUse:
			hm.Class, hm.Label = "tool", "Tool call"
		case model.RoleToolResult:
			hm.Class, hm.Label, hm.Folded = "tool", "Tool result", true
		case model.RoleThinking:
			hm.Class, hm.Label, hm.Folded = "thinking", "Thinking", true
		}
		if hm.Folded {
			hm.Preview = termsafe.OneLine(hm.Text, 80)
		}
		t.Messages = append(t.Messages, hm)
	}
	return t
}

// newHTMLPage builds the page without its subagents; see addSubagent.
// projectRecorded is the session's project_recorded column.
func newHTMLPage(sess sessions.Session, projectRecorded bool, main htmlTranscript) htmlPage {
	note := ""
	if sess.ParentSession != "" {
		note = "↳ subagent"
		if typ := htmlLabel(sess.AgentType); typ != "" {
			note += " (" + typ + ")"
		}
		note += " of " + shortID(sess.ParentSession)
	}
	return htmlPage{
		Title:   orPlaceholder(htmlTitle(sess.Title), "(untitled session)"),
		Project: htmlProject(sess.ProjectPath, projectRecorded),
		Started: htmlTime(sess.StartedAt),
		ID:      shortID(sess.UUID),
		Note:    note,
		Turns:   sess.TurnCount,
		Main:    main,
	}
}

// addSubagent appends a subagent; transcript is nil when it is only listed.
func (p *htmlPage) addSubagent(c sessions.Session, transcript *htmlTranscript) {
	p.Subagents = append(p.Subagents, htmlSubagent{
		N:          len(p.Subagents) + 1,
		ID:         shortID(c.UUID),
		Type:       htmlLabel(c.AgentType),
		Title:      orPlaceholder(termsafe.OneLine(htmlTitle(c.Title), 100), "(untitled)"),
		Transcript: transcript,
	})
}

func writeShowHTML(w io.Writer, p htmlPage) error {
	return showHTMLTemplate.Execute(w, p)
}

// htmlShareNote reminds the author to read the file before passing it on.
func htmlShareNote(w io.Writer) {
	fmt.Fprintln(w, "note: read the page before you share it, folded parts included. clio masks the passwords and keys it recognises, not every one, and leaves names, file paths and other private details in the conversation as they are. Messages with terminal control characters are left out, and the page says where.")
}
