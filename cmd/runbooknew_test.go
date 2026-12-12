package cmd

import (
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/uitext"
)

// /runbook new sends the preface and the operator's words as one turn,
// refuses without the drafting tools, and leaves other lines alone
// (design §28.6, J-Q7).
func TestExpandRunbookNew(t *testing.T) {
	m := uitext.For(uitext.EN)
	for _, c := range []struct {
		in       string
		drafting bool
		turn     string
		handled  bool
		errMsg   string
	}{
		{"/runbook new summarize the inbox every morning", true, runbookNewPreface + "summarize the inbox every morning", true, ""},
		{"  /runbook   new   label  issues  ", true, runbookNewPreface + "label  issues", true, ""},
		{"/runbook new", true, "", true, m.RbNewUsage},
		{"/runbook new   ", true, "", true, m.RbNewUsage},
		{"/runbook new summarize", false, "", true, m.RbNewNoDesk},
		{"/runbook new", false, "", true, m.RbNewNoDesk},
		{"/runbook", true, "", false, ""},
		{"/runbook list", true, "", false, ""},
		{"/runbook newer x", true, "", false, ""},
		{"/runbooks new x", true, "", false, ""},
		{"please /runbook new x", true, "", false, ""},
	} {
		turn, handled, errMsg := expandRunbookNew(c.in, c.drafting, m)
		if turn != c.turn || handled != c.handled || errMsg != c.errMsg {
			t.Errorf("%q (drafting %v): got %q %v %q", c.in, c.drafting, turn, handled, errMsg)
		}
	}
	for _, w := range []string{"Draft it with runbook_options and propose_runbook", "do not do the job now",
		"If something the job needs cannot be reached from a runbook, say so."} {
		if !strings.Contains(runbookNewPreface, w) {
			t.Errorf("the preface lacks %q", w)
		}
	}
}

// /runbook new is the model's turn, not a /runbook command; the others
// still are (§28.6).
func TestRunbookSlashTurnLeavesNew(t *testing.T) {
	for in, want := range map[string]bool{
		"/runbook new x": false, "/runbook  new": false,
		"/runbook": true, "/runbook list": true, "/runbook save #1": true, "/runbook newer": true,
		"/ledger": true, "/worker": false, "/worker pause": true,
	} {
		if got := runbookSlashTurn(in); got != want {
			t.Errorf("runbookSlashTurn(%q) = %v, want %v", in, got, want)
		}
	}
}

// Both front ends rewrite through one function, /runbook new first: a
// session without the drafting tools (the plain REPL) refuses it, never
// letting it fall to an unknown command.
func TestSessionExpandsRunbookNew(t *testing.T) {
	sess := &liveSession{msgs: uitext.For(uitext.EN), projectContent: &projectContent{}}
	if _, handled, errMsg := sess.expandInput("/runbook new tidy up"); !handled || errMsg != sess.msgs.RbNewNoDesk {
		t.Fatalf("without the drafting tools: %v %q", handled, errMsg)
	}
	sess.runbooks = newRunbookDesk()
	if turn, handled, errMsg := sess.expandInput("/runbook new tidy up"); !handled || errMsg != "" || turn != runbookNewPreface+"tidy up" {
		t.Fatalf("with them: %q %v %q", turn, handled, errMsg)
	}
	if _, handled, errMsg := sess.expandInput("/skill"); !handled || !strings.HasPrefix(errMsg, "usage: /skill") {
		t.Fatalf("/skill no longer expands: %v %q", handled, errMsg)
	}
	if _, handled, _ := sess.expandInput("/runbook list"); handled {
		t.Fatal("/runbook list was rewritten")
	}
	_, src := cmdSources(t)
	for _, w := range []string{"ExpandInput: sess.expandInput,", "if turn, handled, errMsg := sess.expandInput(input); handled {"} {
		if !strings.Contains(strings.Join(strings.Fields(src["frontends.go"]), " "), w) {
			t.Errorf("frontends.go no longer has %q", w)
		}
	}
	if strings.Contains(src["frontends.go"], "expandSkillInput(") {
		t.Error("a front end expands /skill without /runbook new")
	}
}
