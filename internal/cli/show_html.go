package cli

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"os"
	"strings"
	"time"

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
}

// htmlText prepares indexed text for a page that will be shared. It is masked
// again: the rules may have grown since it was indexed, and dropping control codes
// can join the halves of a secret they had split.
func htmlText(s string) string {
	return strings.ToValidUTF8(ingest.RedactText(termsafe.Strip(s)), "\uFFFD")
}

// htmlProject is the project folder's name. The full path would name the author's
// account; so would the home folder's own name.
func htmlProject(path string) string {
	path = strings.TrimRight(termsafe.Strip(path), `/\`)
	if home, err := os.UserHomeDir(); err == nil && path != "" && path == strings.TrimRight(home, `/\`) {
		return "~"
	}
	return htmlText(path[strings.LastIndexAny(path, `/\`)+1:])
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
		hm := htmlMessage{Class: "other", Label: htmlText(m.Role), Time: htmlTime(m.TS), Text: htmlText(m.Content)}
		if strings.TrimSpace(hm.Text) == "" {
			continue
		}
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
func newHTMLPage(sess sessions.Session, main htmlTranscript) htmlPage {
	return htmlPage{
		Title:   orPlaceholder(strings.TrimSpace(htmlText(sess.Title)), "(untitled session)"),
		Project: htmlProject(sess.ProjectPath),
		Started: htmlTime(sess.StartedAt),
		ID:      shortID(sess.UUID),
		Note:    htmlText(subagentNote(sess)),
		Turns:   sess.TurnCount,
		Main:    main,
	}
}

// addSubagent appends a subagent; transcript is nil when it is only listed.
func (p *htmlPage) addSubagent(c sessions.Session, transcript *htmlTranscript) {
	p.Subagents = append(p.Subagents, htmlSubagent{
		N:          len(p.Subagents) + 1,
		ID:         shortID(c.UUID),
		Type:       htmlText(c.AgentType),
		Title:      orPlaceholder(termsafe.OneLine(htmlText(c.Title), 100), "(untitled)"),
		Transcript: transcript,
	})
}

func writeShowHTML(w io.Writer, p htmlPage) error {
	return showHTMLTemplate.Execute(w, p)
}

// htmlShareNote reminds the author to read the file before passing it on.
func htmlShareNote(w io.Writer) {
	fmt.Fprintln(w, "note: read the page before you share it, folded parts included. clio masks the passwords and keys it recognises, not every one, and leaves names, file paths and other private details in the conversation as they are.")
}
