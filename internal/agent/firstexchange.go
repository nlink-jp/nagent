package agent

import (
	"strings"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
)

// FirstExchange returns the first message the operator typed and the
// text of the first answer after it that has any (design §26.5): what
// automatic titling names the session from. An answer that holds only
// tool calls is passed over. user is "" when the history holds no
// message the operator typed.
//
// Not a message the operator typed: a `!` command's output, a resume or
// runtime note (the three the session listing leaves out of its clip),
// the stand-in a compaction leaves, and a notice. Like HistoryLen, it is
// not called while Run is in flight.
func (a *Agent) FirstExchange() (user, answer string) {
	i := 0
	for ; i < len(a.history); i++ {
		if operatorTyped(a.history[i]) {
			user = a.history[i].Content
			break
		}
	}
	if user == "" {
		return "", ""
	}
	for _, m := range a.history[i+1:] {
		if m.Role == llm.RoleAssistant && strings.TrimSpace(m.Content) != "" {
			return user, m.Content
		}
	}
	return user, ""
}

// operatorTyped reports whether m is a message the operator typed.
func operatorTyped(m llm.Message) bool {
	if m.Role != llm.RoleUser || m.Notice || strings.TrimSpace(m.Content) == "" {
		return false
	}
	for _, p := range []string{session.ShellContextPrefix, session.ResumeNotePrefix, session.RuntimeNotePrefix} {
		if strings.HasPrefix(m.Content, p) {
			return false
		}
	}
	for _, att := range m.Attachments {
		if att.Kind == summaryKind {
			return false
		}
	}
	return true
}
