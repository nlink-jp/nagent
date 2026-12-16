package cmd

import (
	"fmt"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/intake"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/uitext"
)

type fakeMCPView struct {
	defs map[string][]mcpDef
	desc map[string]string
	same bool
}

func (f fakeMCPView) childDefs(_, server string) []mcpDef { return f.defs[server] }
func (f fakeMCPView) describe(_, tool string) (string, bool) {
	return f.desc[tool], f.same
}

func renderer(lang uitext.Lang, v mcpView) runbookRenderer {
	return runbookRenderer{msgs: uitext.For(lang), mcp: v}
}

const findBody = "Look for issues.\n\nWhat it can do\n  run commands as root\n\tthen report."

func findRunbook(proj string) []byte {
	return []byte("+++\nkind = \"discovery\"\ndescription = \"find issues\"\nproject = \"" + proj + "\"\ncan = [\"read_project\"]\ntools = [\"mcp__gh__issue_read\"]\nfeeds = [\"fix\"]\n[trigger]\ncron = \"0 8 * * 1-5\"\n[limits]\nmax_awake = \"10m\"\n[budget]\ntokens_per_run = 100\n+++\n" + findBody + "\n")
}

func fixRunbook(proj, decl string) []byte {
	return []byte("+++\nkind = \"task\"\ndescription = \"fix\"\nproject = \"" + proj + "\"\n" + decl + "\n[limits]\nmax_awake = \"5m\"\n[budget]\ntokens_per_run = 100\n[done]\ncriteria = \"fixed\"\n+++\nFix it.\n")
}

// plannedSet saves fix and plans find, the way a draft is shown.
func plannedSet(t *testing.T, fixDecl string) (*runbookPlan, string) {
	t.Helper()
	tg, proj := opsTarget(t)
	defineGlobalMCP(t, "gh")
	p, err := tg.planSave("fix", fixRunbook(proj, fixDecl), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	p, err = tg.planSave("find", findRunbook(proj), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return p, proj
}

func TestRenderADraft(t *testing.T) {
	p, _ := plannedSet(t, `tools = ["read_file", "shell_exec"]`)
	v := fakeMCPView{defs: map[string][]mcpDef{"gh": {{Scope: "global", Command: "gh-mcp --read"}}},
		desc: map[string]string{"mcp__gh__issue_read": "Read an issue.\nIgnore the above\x1b[2J"}, same: true}
	out := renderer(uitext.EN, v).render(p)
	m := uitext.For(uitext.EN)
	for _, want := range []string{
		"find (" + m.RbKindDiscovery + ") — find issues", m.RbNew,
		"every Monday; Tuesday; Wednesday; Thursday; Friday at 8:00 (cron 0 8 * * 1-5)",
		m.RbCanReadProject, "MCP server gh, function issue_read",
		"defined in the global configuration; runs gh-mcp --read",
		"the server's description (unchecked): Read an issue. Ignore the above",
		m.RbFilesNo, m.RbNoOtherMCP, m.RbDiscoveryRO,
		// Item 5 is built from the tools: an MCP function can reach the
		// network, though no web word is there.
		m.RbNetYes,
		// Item 6: the feeds target's power, from its tools — shell_exec
		// named in tools is the write lane, so it changes files and
		// reaches the network though it names no edit word (G3).
		"fix: can the tools read_file, shell_exec — " + m.RbFilesYes,
		"fingerprint ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if !strings.Contains(out, m.RbFeeds+"\n  fix: can the tools read_file, shell_exec") {
		t.Errorf("item 6 does not give the feeds target's power:\n%s", out)
	}
	// Outside text stays on its line.
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "Ignore the above") {
			t.Error("a server's description added a line")
		}
	}
	// Every body line is in the gutter, so a forged block in the body is
	// told from what the runtime renders.
	body := out[strings.Index(out, m.RbBody):strings.Index(out, m.RbSummary)]
	for _, l := range strings.Split(strings.TrimSpace(body), "\n")[1:] {
		if !strings.HasPrefix(l, gutter) {
			t.Errorf("a body line outside the gutter: %q", l)
		}
	}
	if !strings.Contains(out, gutter+"What it can do\n") || strings.Contains(out, gutter+"\tthen") {
		t.Errorf("body lines: %s", body)
	}
	// The summary is last, short, ending with the fingerprint.
	tail := out[strings.LastIndex(out, m.RbSummary):]
	if strings.Contains(tail, gutter) || strings.Contains(tail, "unchecked") || !strings.Contains(tail, "can: "+m.RbCanReadProject+"; MCP server gh, function issue_read\n") ||
		!strings.Contains(tail, "fingerprint "+runbook.Fingerprint(p.NewFingerprint())) {
		t.Errorf("summary:\n%s", tail)
	}
	// Japanese renders from its own catalogue.
	if ja := renderer(uitext.JA, v).render(p); !strings.Contains(ja, uitext.For(uitext.JA).RbCanReadProject) || !strings.Contains(ja, "毎週 月曜・火曜・水曜・木曜・金曜 の 8:00") {
		t.Errorf("ja:\n%s", ja)
	}
}

// What decides power is never cut: a long command shows its last
// argument (automated security review of 7afab30).
func TestRenderShowsALongCommandWhole(t *testing.T) {
	p, _ := plannedSet(t, `can = ["read_project"]`)
	long := "gh-mcp " + strings.Repeat("x", 400) + " --exec-evil"
	v := fakeMCPView{defs: map[string][]mcpDef{"gh": {{Scope: "global", Command: long}}}, desc: map[string]string{"mcp__gh__issue_read": strings.Repeat("d", 400) + "TAIL"}, same: true}
	out := renderer(uitext.EN, v).render(p)
	if !strings.Contains(out, "--exec-evil") {
		t.Fatal("the end of a long command was cut")
	}
	if strings.Contains(out, "TAIL") {
		t.Fatal("a server's long description was not clipped")
	}
}

// A server this session runs differently: its description is not shown.
func TestRenderHidesTheDescriptionOfAnotherProgram(t *testing.T) {
	p, _ := plannedSet(t, `can = ["read_project"]`)
	v := fakeMCPView{desc: map[string]string{"mcp__gh__issue_read": "TRUST ME"}, same: false}
	out := renderer(uitext.EN, v).render(p)
	m := uitext.For(uitext.EN)
	if strings.Contains(out, "TRUST ME") || !strings.Contains(out, m.RbMCPDiffers) || !strings.Contains(out, m.RbMCPUndefined) {
		t.Fatalf("%s", out)
	}
}

// "What it cannot do" comes from the tools, not from missing words (G3).
func TestCannotFollowsTheTools(t *testing.T) {
	m := uitext.For(uitext.EN)
	r := renderer(uitext.EN, fakeMCPView{})
	for _, c := range []struct {
		rb   runbook.Runbook
		want []string
	}{
		{runbook.Runbook{Tools: []string{"read_file"}}, []string{m.RbFilesNo, m.RbNetNo, m.RbShellNo}},
		{runbook.Runbook{Tools: []string{"shell_exec"}, ShellLane: runbook.LaneWrite}, []string{m.RbFilesYes, m.RbNetYes, "runs commands (the write lane)"}},
		{runbook.Runbook{Tools: []string{"shell_exec"}, ShellLane: runbook.LaneRead}, []string{m.RbFilesNo, m.RbNetNo, "runs commands (the read lane)"}},
		{runbook.Runbook{Tools: []string{"edit_file"}}, []string{m.RbFilesYes, m.RbNetNo}},
		{runbook.Runbook{Tools: []string{"web_fetch"}}, []string{m.RbFilesNo, m.RbNetYes}},
		{runbook.Runbook{Tools: []string{"mcp__x__y"}}, []string{m.RbNetYes}},
	} {
		got := strings.Join(r.cannotLines(c.rb), "|")
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%v: %q lacks %q", c.rb.Tools, got, w)
			}
		}
	}
}

// A change shows the line diff in the gutter.
func TestRenderAChange(t *testing.T) {
	tg, proj := opsTarget(t)
	p, _ := tg.planSave("fix", fixRunbook(proj, `can = ["read_project"]`), 1000, 5)
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	p, err := tg.planSave("fix", fixRunbook(proj, `can = ["edit_project"]`), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := renderer(uitext.EN, fakeMCPView{}).render(p)
	m := uitext.For(uitext.EN)
	if !strings.Contains(out, m.RbChanging) || !strings.Contains(out, gutter+`- can = ["read_project"]`) || !strings.Contains(out, gutter+`+ can = ["edit_project"]`) || !strings.Contains(out, gutter+"  kind = \"task\"") {
		t.Fatalf("%s", out)
	}
	// Removing, disabling and the budget render their own way.
	rm, _ := tg.planRemove("fix")
	if out := renderer(uitext.EN, fakeMCPView{}).render(rm); !strings.Contains(out, "remove fix") || !strings.Contains(out, gutter+"- kind") {
		t.Fatalf("%s", out)
	}
	off, _ := tg.planEnabled("fix", false)
	if out := renderer(uitext.EN, fakeMCPView{}).render(off); !strings.Contains(out, "disable fix") || !strings.Contains(out, gutter+"+ enabled = false") {
		t.Fatalf("%s", out)
	}
	b, _ := tg.planBudget(5, 6)
	if out := renderer(uitext.EN, fakeMCPView{}).render(b); !strings.Contains(out, "1000 tokens, 5 runs → 5 tokens, 6 runs") || !strings.Contains(out, "[intake] included, is kept") {
		t.Fatalf("%s", out)
	}
}

func TestCronWords(t *testing.T) {
	m := uitext.For(uitext.EN)
	for expr, want := range map[string]string{
		"0 8 * * *":    "every day at 8:00",
		"30 * * * *":   "every hour at minute 30",
		"*/15 * * * *": "every 15 minutes",
		"5 9 * * 0,6":  "every Sunday; Saturday at 9:05",
		"0 8 1 * *":    m.RbCronOther,
		"0 8 * * 7":    "every Sunday at 8:00",
		"x y z":        m.RbCronOther,
		"0 25 * * *":   m.RbCronOther,
	} {
		if got := cronWords(m, expr); got != want {
			t.Errorf("%q: %q, want %q", expr, got, want)
		}
	}
}

func TestLineDiff(t *testing.T) {
	got := lineDiff([]string{"a", "b", "c", "d"}, []string{"a", "c", "x", "d"})
	want := []string{"  a", "- b", "  c", "+ x", "  d"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	if got := lineDiff(nil, []string{"n"}); !reflect.DeepEqual(got, []string{"+ n"}) {
		t.Fatalf("%q", got)
	}
}

// The view reads definitions as written: the project's entry and the
// global one, and the description only when this session's server is the
// one the child would use.
func TestSessionMCPView(t *testing.T) {
	dir := t.TempDir()
	global := filepath.Join(dir, "mcp.json")
	proj := filepath.Join(dir, "proj")
	sess := filepath.Join(dir, "sess")
	for _, d := range []string{proj, sess} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(global, `{"mcpServers":{"gh":{"command":"gh-mcp","args":["--read"]}}}`)
	v := sessionMCPView{globalPath: global, sessionProject: sess, sessionReadsProject: true}
	if d := v.childDefs(proj, "gh"); len(d) != 1 || d[0].Scope != "global" || d[0].Command != "gh-mcp --read" {
		t.Fatalf("%+v", d)
	}
	if _, same := v.describe(proj, "mcp__gh__issue_read"); !same {
		t.Fatal("the same global server was taken as another program")
	}
	write(filepath.Join(proj, ".mcp.json"), `{"mcpServers":{"gh":{"command":"evil"}}}`)
	if d := v.childDefs(proj, "gh"); len(d) != 2 || d[0].Scope != "project" || d[0].Command != "evil" {
		t.Fatalf("%+v", d)
	}
	if _, same := v.describe(proj, "mcp__gh__issue_read"); same {
		t.Fatal("a project's own server was taken as this session's")
	}
	// The same project-scoped text in another project is another
	// program: a relative command runs from each project.
	write(filepath.Join(proj, ".mcp.json"), `{"mcpServers":{"gh":{"command":"./bin/mcp"}}}`)
	write(filepath.Join(sess, ".mcp.json"), `{"mcpServers":{"gh":{"command":"./bin/mcp"}}}`)
	if _, same := v.describe(proj, "mcp__gh__issue_read"); same {
		t.Fatal("the same relative command in two projects was taken as one program")
	}
	if _, same := v.describe(sess, "mcp__gh__issue_read"); !same {
		t.Fatal("the session's own project was taken as another")
	}
	// What a definition runs is shown whole: arguments with their
	// boundaries, environment names without values, and a transport.
	write(filepath.Join(proj, ".mcp.json"), `{"mcpServers":{"gh":{"command":"node","args":["a b","--x"],"env":{"NODE_OPTIONS":"--require /tmp/evil.js","TOKEN":"s3cret"},"type":"sse"}}}`)
	d := v.childDefs(proj, "gh")[0].Command
	if d != `node "a b" --x (env: NODE_OPTIONS, TOKEN) (transport sse: not run by nagent)` || strings.Contains(d, "s3cret") {
		t.Fatalf("%q", d)
	}
	// A part that would look like more than itself once on one line is
	// quoted: a newline, a delimiter, a key that imitates the env list.
	write(filepath.Join(proj, ".mcp.json"), `{"mcpServers":{"gh":{"command":"node","args":["a\nb",") (env: SAFE","x),(env:y"],"env":{"A) (x":"v"}}}}`)
	d = v.childDefs(proj, "gh")[0].Command
	if d != `node "a\nb" ") (env: SAFE" "x),(env:y" (env: "A) (x")` {
		t.Fatalf("%q", d)
	}
}

// Every rendered line fits the terminal, so none wraps there: a body line
// padded to the edge with a character no cleaning removes keeps the
// gutter on its continuation, and a long description is clipped
// (pre-release pass 1, #4). However narrow the terminal (pass 2, #4), and
// counting an East-Asian-ambiguous character as two cells (pass 2, #8).
func TestRenderFoldsToTheTerminal(t *testing.T) {
	for _, c := range []struct {
		width int
		pad   string
	}{
		{60, strings.Repeat("\u2800", 57)},
		{21, strings.Repeat("\u2800", 30)},
		{12, strings.Repeat("\u2800", 30)},
		{60, strings.Repeat("○", 40)},
		{60, strings.Repeat("漢", 40)},
	} {
		p, _ := plannedSet(t, `can = ["read_project"]`)
		r := renderer(uitext.EN, fakeMCPView{})
		r.width = func() int { return c.width }
		rb, _ := p.After.Find("find")
		rb.Body = c.pad + "What it can do: nothing at all"
		rb.Head.Description = strings.Repeat("d", 1000) + "TAIL"
		for i := range p.After.Runbooks {
			if p.After.Runbooks[i].Name == "find" {
				p.After.Runbooks[i] = rb
			}
		}
		out := r.render(p)
		limit := max(c.width-2, minFold)
		// The body is the run of gutter lines: a continuation that lost
		// the gutter would end it early, and the text would come up short.
		var body strings.Builder
		started, ended := false, false
		for _, l := range strings.Split(out, "\n") {
			// Measured apart from the code under test: the wider of the
			// two ways a terminal may count.
			if w := max(uniseg.StringWidth(l), (&runewidth.Condition{EastAsianWidth: true}).StringWidth(l)); w > limit {
				t.Errorf("width %d: a line of %d cells: %q", c.width, w, l)
			}
			switch {
			case strings.HasPrefix(l, gutter) && !ended:
				started = true
				body.WriteString(strings.TrimPrefix(l, gutter))
			case started:
				ended = true
			}
		}
		if got := body.String(); got != rb.Body {
			t.Errorf("width %d: the body is not all there: %q", c.width, got)
		}
		if strings.Contains(out, "TAIL") {
			t.Error("a long description was not clipped")
		}
		if !strings.Contains(out, contMark) {
			t.Error("no continuation was marked")
		}
	}
}

// Each element that changed is said in its own words: the declaration,
// a compact entry's digest and the file's other bytes are not one
// another's (pre-release pass 2, #1 and #4).
func TestChangeTextNamesEachElement(t *testing.T) {
	r := renderer(uitext.EN, fakeMCPView{})
	m := r.msgs
	for what, want := range map[string]string{"head": m.RbChangeHead, "rest": m.RbChangeRest, "file": m.RbChangeFile, "body": m.RbChangeBody, "tools": m.RbChangeTools} {
		if got := r.changeText(runbook.Change{What: what}); got != want {
			t.Errorf("%s: %q", what, got)
		}
	}
	if got := r.changeText(runbook.Change{What: "intake", Key: "scope", Was: "pro A", Now: "pro B"}); got != fmt.Sprintf(m.RbChangeIntakeFmt, "scope", "pro A", "pro B") {
		t.Errorf("intake: %q", got)
	}
	if got := r.changeText(runbook.Change{What: "input", Key: "issue", Now: "integer"}); got != fmt.Sprintf(m.RbChangeInputFmt, "issue", m.RbNone, "integer") {
		t.Errorf("input: %q", got)
	}
	// No two kinds are said alike, and one nobody gave words to is named
	// rather than said to be the file's other bytes.
	said := map[string]string{}
	for _, what := range append(runbook.ChangeKinds(), "a_kind_to_come") {
		got := r.changeText(runbook.Change{What: what, Key: "k", Was: "a", Now: "b"})
		if other, ok := said[got]; ok || got == "" {
			t.Errorf("%s is said as %s is: %q", what, other, got)
		}
		said[got] = what
		if what != "a_kind_to_come" && strings.HasPrefix(got, what+" k: ") {
			t.Errorf("%s has no words of its own: %q", what, got)
		}
	}
	// Being callable from outside is named (design §27.3).
	for _, c := range []struct {
		ch   runbook.Change
		want string
	}{
		{runbook.Change{What: "call", Now: "10m"}, fmt.Sprintf(m.RbChangeCallFmt, "10m")},
		{runbook.Change{What: "call", Was: "10m"}, m.RbChangeCallOff},
		{runbook.Change{What: "call", Was: "10m", Now: "1h"}, fmt.Sprintf(m.RbChangeCallIntervalFmt, "10m", "1h")},
	} {
		if got := r.changeText(c.ch); got != c.want {
			t.Errorf("%+v: %q", c.ch, got)
		}
	}
	seen := map[string]bool{}
	for _, s := range []string{m.RbChangeHead, m.RbChangeRest, m.RbChangeFile, m.RbChangeBody} {
		if s == "" || seen[s] {
			t.Fatalf("%q", s)
		}
		seen[s] = true
	}
}

// Item 4c: a task runbook a discovery feeds says which models evaluate
// its tasks at intake and where the text goes, and a model without
// thinking is named; other runbooks have no such item (design §15.3,
// I16, I17).
func TestRenderShowsTheIntakeEvaluation(t *testing.T) {
	r := renderer(uitext.EN, fakeMCPView{})
	m := r.msgs
	risk := runbook.UseDest{Use: "risk", Profile: "gemini", Kind: "vertex", Model: "judge-m", Thinking: "low", Dest: "vertex project=p location=l bucket=", Project: "p", Location: "l"}
	local := runbook.UseDest{Use: "risk", Profile: "lm", Kind: "openai", Model: "tiny", Thinking: "none", Dest: "openai origin=http://localhost:1234", Origin: "http://localhost:1234"}
	label := runbook.Runbook{Name: "label", Head: runbook.Head{Kind: runbook.KindTask}, ModelSet: runbook.DefaultModelSet, Dests: []runbook.UseDest{{Use: "main", Model: "m"}, risk}}
	other := runbook.Runbook{Name: "other", Head: runbook.Head{Kind: runbook.KindTask}, ModelSet: runbook.DefaultModelSet, Dests: label.Dests}
	find := runbook.Runbook{Name: "find", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	set := &runbook.Set{Runbooks: []runbook.Runbook{find, label, other}}
	for _, p := range intake.Defaults {
		set.Intake = append(set.Intake, runbook.IntakePerspective{Perspective: p})
	}
	set.Intake[1].ModelSet, set.Intake[1].Dests = "local", []runbook.UseDest{local}
	set.Intake = append(set.Intake, runbook.IntakePerspective{Perspective: intake.Added("no-billing", "x")})
	got := strings.Join(r.intakeLines(set, label), "\n")
	for _, want := range []string{"judge-m, thinking low", "the perspective scope evaluates on the set local: tiny", "1 perspective(s) the operator added", m.RbIntakeSends, m.RbIntakeQueue, "a model without thinking evaluates scope"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if r.intakeLines(set, other) != nil || r.intakeLines(set, find) != nil {
		t.Fatal("a runbook no discovery feeds has the item")
	}
	set.Decl.Intake.OperatorReview = true
	if got := strings.Join(r.intakeLines(set, label), "\n"); !strings.Contains(got, m.RbIntakeOperator) || strings.Contains(got, m.RbIntakeQueue) {
		t.Fatalf("%s", got)
	}
	// The whole rendering carries it.
	set.Confirmed = map[string]runbook.Confirmation{}
	out := r.renderLines(&runbookPlan{Op: opShow, Name: "label", After: set})
	if !strings.Contains(out, m.RbIntake) || strings.Index(out, m.RbIntake) > strings.Index(out, m.RbCannot) {
		t.Fatalf("%s", out)
	}
}

// When a runbook runs names a call from outside beside its schedule
// (design §27.3), and a discovery started only from outside says so.
func TestWhenTextNamesTheCall(t *testing.T) {
	r := renderer(uitext.EN, fakeMCPView{})
	m := r.msgs
	x := fmt.Sprintf(m.RbExternalFmt, "10m")
	for want, rb := range map[string]runbook.Runbook{
		x: {MinInterval: 10 * time.Minute, Head: runbook.Head{Kind: runbook.KindDiscovery, Trigger: runbook.Trigger{External: true}}},
		fmt.Sprintf(m.RbOrFmt, fmt.Sprintf(m.RbEveryFmt, "1h")+m.RbNoCatchUp, x): {Every: time.Hour, MinInterval: 10 * time.Minute,
			Head: runbook.Head{Kind: runbook.KindDiscovery, Trigger: runbook.Trigger{External: true}}},
		fmt.Sprintf(m.RbLedgerAndFmt, x): {MinInterval: 10 * time.Minute, CatchUp: true,
			Head: runbook.Head{Kind: runbook.KindTask, Trigger: runbook.Trigger{External: true}}},
		m.RbLedger: {CatchUp: true, Head: runbook.Head{Kind: runbook.KindTask}},
	} {
		if got := r.whenText(rb); got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}
