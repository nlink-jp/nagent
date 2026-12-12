package cmd

import (
	"strings"

	"github.com/nlink-jp/nagent/internal/uitext"
)

// runbookNewPreface starts the turn /runbook new sends (design §28.6,
// J-Q7). The operator's words follow it; the model drafts, and only the
// operator saves.
const runbookNewPreface = "The operator typed /runbook new: they ask for a runbook for nagent's worker for the job below. " +
	"Draft it with runbook_options and propose_runbook; do not do the job now, and do not write scripts, plists, " +
	"crontab lines or another scheduler for it. If something the job needs cannot be reached from a runbook, say so. " +
	"The job: "

// expandRunbookNew turns "/runbook new <what to automate>" into the text
// of a turn, as /skill is (gem-agent ADR-0010): the operator's line is
// shown, the expanded text runs. handled is false for any other input;
// an errMsg means handled with nothing to run. drafting says whether
// the session has the drafting tools (only the TUI does, §28.2).
func expandRunbookNew(input string, drafting bool, msgs *uitext.Messages) (turn string, handled bool, errMsg string) {
	f := strings.Fields(input)
	if len(f) < 2 || f[0] != "/runbook" || f[1] != "new" {
		return "", false, ""
	}
	if !drafting {
		return "", true, msgs.RbNewNoDesk
	}
	rest := strings.TrimSpace(input)
	rest = strings.TrimSpace(strings.TrimPrefix(rest, "/runbook"))
	rest = strings.TrimSpace(strings.TrimPrefix(rest, "new"))
	if rest == "" {
		return "", true, msgs.RbNewUsage
	}
	return runbookNewPreface + rest, true, ""
}

// expandInput is every rewrite of an input line into a turn, in order:
// /runbook new, then /skill.
func (sess *liveSession) expandInput(input string) (string, bool, string) {
	if turn, handled, errMsg := expandRunbookNew(input, sess.runbooks != nil, sess.msgs); handled {
		return turn, handled, errMsg
	}
	return expandSkillInput(input, sess.skillsList)
}
