package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/uitext"
)

func TestRunbookToolsAllowed(t *testing.T) {
	for _, c := range []struct {
		oneShot, in, out, child, want bool
	}{
		{false, true, true, false, true},
		{true, true, true, false, false},   // -p
		{false, false, true, false, false}, // piped standard input
		{false, true, false, false, false}, // piped standard output
		{false, true, true, true, false},   // a worker's child
	} {
		if got := runbookToolsAllowed(c.oneShot, c.in, c.out, c.child); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	// The guide reaches the model only in runbook_options' description,
	// registered only where runbookToolsAllowed is true: a session
	// without the drafting tools has no guide (design §28.11).
	_, src := cmdSources(t)
	for name, s := range src {
		if n := strings.Count(s, "runbookGuide("); name != "runbookguide.go" && name != "runbookdesk.go" && n > 0 && !strings.HasSuffix(name, "_test.go") {
			t.Errorf("%s calls runbookGuide", name)
		}
	}
	if n := strings.Count(src["runbookdesk.go"], "runbookGuide("); n != 1 || !strings.Contains(src["runbookdesk.go"], "func registerRunbookTools(") {
		t.Errorf("runbookdesk.go calls runbookGuide %d times", n)
	}
	for _, n := range []string{RunbookOptionsName, ProposeRunbookName, SaveRunbookName, FindToolsName, MCPLoadName, MCPCallName} {
		found := false
		for _, r := range workerRefused {
			found = found || r == n
		}
		if !found {
			t.Errorf("a worker's child does not refuse %s", n)
		}
	}
}

// deskFor is a desk on the default set of a home of its own, asking
// through answer and recording what it emits.
type deskRec struct {
	asked   [][]string
	answer  int
	emitted []string
	message int64
	onAsk   func()
}

func deskFor(t *testing.T) (*runbookDesk, *deskRec, string) {
	t.Helper()
	return deskForWith(t, "")
}

// deskForWith is deskFor with extra in the configuration (opsTargetWith).
func deskForWith(t *testing.T, extra string) (*runbookDesk, *deskRec, string) {
	t.Helper()
	tg, proj := opsTargetWith(t, extra)
	rec := &deskRec{answer: 1}
	d := newRunbookDesk()
	d.msgs = uitext.For(uitext.EN)
	d.target = func() (runbookTarget, error) { return tg, nil }
	d.render = runbookRenderer{msgs: d.msgs, mcp: fakeMCPView{}}
	d.ask = func(_ context.Context, q string, options []string) (int, error) {
		rec.asked = append(rec.asked, append([]string{q}, options...))
		if rec.onAsk != nil {
			rec.onAsk()
		}
		if rec.answer < 0 {
			return 0, errAskDeclined
		}
		return rec.answer, nil
	}
	d.emit = func(lines []string) { rec.emitted = append(rec.emitted, lines...) }
	d.message = func() int64 { return rec.message }
	d.catalogue = func() []string { return []string{"mcp__gh__issue_read: Read an issue."} }
	d.written = func(p *runbookPlan, set *runbook.Set) []string { return []string{"written " + p.Op} }
	return d, rec, proj
}

func taskDraft(proj, body string) runbook.Draft {
	return runbook.Draft{Name: "label", Kind: runbook.KindTask, Description: "label issues", Project: proj, ModelSet: "default",
		Can: []string{"read_project"}, Limits: runbook.Limits{MaxAwake: "5m"}, Budget: runbook.Budget{TokensPerRun: 100},
		Criteria: "labelled", Body: body}
}

// A directory given from the session's project is saved whole: the worker
// reads the runbook from another directory.
func TestProposeWritesDirectoriesWhole(t *testing.T) {
	d, _, proj := deskFor(t)
	if err := os.MkdirAll(filepath.Join(proj, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(proj)
	here, err := currentProject()
	if err != nil {
		t.Fatal(err)
	}
	dr := taskDraft(".", "Label it.")
	dr.ReadDirs = []string{"notes"}
	if _, err := d.propose(dr, 1000, 5); err != nil {
		t.Fatal(err)
	}
	one, _ := d.draft(1)
	for _, want := range []string{fmt.Sprintf("project = %q\n", here), fmt.Sprintf("read_dirs = [%q]\n", filepath.Join(here, "notes"))} {
		if !strings.Contains(string(one.Raw), want) {
			t.Errorf("no %s in\n%s", want, one.Raw)
		}
	}
}

// A draft that fails the checks gets no number; one that passes is
// numbered and fixed (design §12.3).
func TestProposeRunbook(t *testing.T) {
	d, _, proj := deskFor(t)
	bad := taskDraft(proj, "b")
	bad.Can = []string{"read_everything"}
	if _, err := d.propose(bad, 1000, 5); err == nil || len(d.Drafts()) != 0 {
		t.Fatalf("a bad draft: %v, %d drafts", err, len(d.Drafts()))
	}
	feeds := taskDraft(proj, "b")
	feeds.Name, feeds.Kind, feeds.Feeds, feeds.Criteria = "find", runbook.KindDiscovery, []string{"nothing"}, ""
	feeds.Trigger.Every = "1h"
	if _, err := d.propose(feeds, 1000, 5); err == nil || !strings.Contains(err.Error(), `feeds names "nothing"`) {
		t.Fatalf("the feeds cross-check: %v", err)
	}
	// A draft that does not survive being written and read back: loading
	// turns the body's CRLF into LF.
	if _, err := d.propose(taskDraft(proj, "a\r\nb"), 1000, 5); err == nil || !strings.Contains(err.Error(), "body does not survive") {
		t.Fatalf("a draft that does not round-trip: %v", err)
	}
	if _, err := d.propose(taskDraft(proj, "b"), 0, 0); err == nil || !strings.Contains(err.Error(), "daily limits") {
		t.Fatalf("a first draft without daily limits: %v", err)
	}
	out, err := d.propose(taskDraft(proj, "Label it."), 1000, 5)
	if err != nil || !strings.Contains(out, "draft #1") || !strings.Contains(out, "/runbook save #1") {
		t.Fatalf("%v %q", err, out)
	}
	out, _ = d.propose(taskDraft(proj, "Label it better."), 1000, 5)
	if !strings.Contains(out, "draft #2") {
		t.Fatalf("%q", out)
	}
	if one, _ := d.draft(1); !strings.Contains(string(one.Raw), "Label it.\n") {
		t.Fatal("draft #1 changed")
	}
	big := taskDraft(proj, strings.Repeat("x", runbook.MaxRunbookBytes))
	if _, err := d.propose(big, 1000, 5); err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("an oversized draft: %v", err)
	}
	for i := len(d.Drafts()); i < maxDrafts; i++ {
		if _, err := d.propose(taskDraft(proj, "n"), 1000, 5); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.propose(taskDraft(proj, "n"), 1000, 5); err == nil || !strings.Contains(err.Error(), "already has 20 drafts") {
		t.Fatalf("past the cap: %v", err)
	}
}

// Only the operator's "save" writes; "do not save" is first, the
// default (G2); the result holds none of the rendering (Q12-1).
func TestSaveRunbookAsksTheOperator(t *testing.T) {
	d, rec, proj := deskFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	tg, _ := d.target()
	rec.answer = 0
	if got := d.save(context.Background(), 1, true); got != "the operator did not save" {
		t.Fatalf("%q", got)
	}
	if raw, _ := runbook.ReadCurrent(tg.Dir, "", "label"); raw != nil {
		t.Fatal("written on \"do not save\"")
	}
	m := d.msgs
	if q := rec.asked[0]; q[0] != m.RbAskSave || q[1] != m.RbDontSave || q[2] != m.RbSave {
		t.Fatalf("question %q", q)
	}
	if !strings.Contains(strings.Join(rec.emitted, "\n"), m.RbSummary) {
		t.Fatal("nothing was rendered before the question")
	}
	// Asked once in this operator message: the model cannot ask again.
	if got := d.save(context.Background(), 1, true); !strings.Contains(got, "already asked in this message") || len(rec.asked) != 1 {
		t.Fatalf("%q, asked %d times", got, len(rec.asked))
	}
	// Closing the question unanswered is "do not save" too.
	rec.message++
	rec.answer = -1
	if got := d.save(context.Background(), 1, true); got != "the operator did not save" {
		t.Fatalf("%q", got)
	}
	// The operator typed again; this time "save".
	rec.message++
	rec.answer = 1
	got := d.save(context.Background(), 1, true)
	if !strings.HasPrefix(got, "saved (") || strings.Contains(got, m.RbSummary) || strings.Contains(got, "Label it.") {
		t.Fatalf("%q", got)
	}
	if raw, _ := runbook.ReadCurrent(tg.Dir, "", "label"); raw == nil {
		t.Fatal("not written")
	}
	if !strings.Contains(strings.Join(rec.emitted, "\n"), "written create") {
		t.Fatal("the write was not followed up")
	}
	// The operator's own /runbook save asks even in the same message.
	if _, err := d.propose(taskDraft(proj, "Label it twice."), 0, 0); err != nil {
		t.Fatal(err)
	}
	if got := d.save(context.Background(), 2, false); !strings.HasPrefix(got, "saved (") {
		t.Fatalf("%q", got)
	}
}

// A draft made before the version on disk changed is not saved (G6).
func TestSaveRefusesADraftOfAnOlderVersion(t *testing.T) {
	d, _, proj := deskFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	tg, _ := d.target()
	p, err := tg.planSave("label", taskDraft(proj, "By hand.").Bytes(), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := d.save(context.Background(), 1, false); !strings.Contains(got, "changed on disk after draft #1") {
		t.Fatalf("%q", got)
	}
	if got := d.save(context.Background(), 9, false); !strings.Contains(got, "no draft #9") {
		t.Fatalf("%q", got)
	}
}

func TestRunbookOptions(t *testing.T) {
	d, _, proj := deskFor(t)
	out, err := d.options()
	if err != nil || !strings.Contains(out, "read_project: read inside") || !strings.Contains(out, "untrusted data") ||
		!strings.Contains(out, "mcp__gh__issue_read: Read an issue.") || !strings.Contains(out, "none yet") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if got := d.save(context.Background(), 1, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	out, _ = d.options()
	if !strings.Contains(out, "- label (task, model_set default)") || !strings.Contains(out, "1000 tokens, 5 runs") {
		t.Fatalf("%s", out)
	}
}

// A call from outside comes through the drafting tool (design §27.3).
func TestDraftFromArgsTakesTheCall(t *testing.T) {
	d, _, _, err := draftFromArgs(map[string]any{"name": "label", "kind": "task",
		"trigger": map[string]any{"external": true, "min_interval": "10m"}})
	if err != nil || !d.Trigger.External || d.Trigger.MinInterval != "10m" {
		t.Fatalf("%v %+v", err, d.Trigger)
	}
}

func TestDraftFromArgs(t *testing.T) {
	args := map[string]any{"name": "find", "kind": "discovery", "description": "d", "project": "/p",
		"can": []any{"read_project"}, "feeds": []any{"label"}, "max_tasks": float64(3),
		"trigger": map[string]any{"cron": "0 8 * * *", "catch_up": false},
		"limits":  map[string]any{"max_awake": "5m", "max_turns": float64(9)},
		"budget":  map[string]any{"tokens_per_run": float64(100)}, "body": "b", "enabled": false,
		"daily_tokens": float64(1000), "daily_runs": float64(5)}
	d, tokens, runs, err := draftFromArgs(args)
	if err != nil || d.MaxTasks != 3 || *d.Trigger.CatchUp || d.Limits.MaxTurns != 9 || d.Budget.TokensPerRun != 100 ||
		*d.Enabled || tokens != 1000 || runs != 5 || d.Can[0] != "read_project" {
		t.Fatalf("%v %+v", err, d)
	}
	for _, bad := range []map[string]any{
		{"name": "x", "extra": 1},
		{"name": float64(1)},
		{"can": "read_project"},
		{"limits": map[string]any{"max_awake": "5m", "other": 1}},
		{"max_tasks": 1.5},
		{"enabled": "no"},
		{"trigger": map[string]any{"external": "yes"}},
	} {
		if _, _, _, err := draftFromArgs(bad); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
}

// refusingGate refuses every call it is asked about.
type refusingGate struct{ asked int }

func (g *refusingGate) Approve(string, string, string, string, bool) (bool, bool, string) {
	g.asked++
	return false, false, "no"
}
func (g *refusingGate) ApproveLift(string, string, string, string) (bool, string) { return false, "" }

// save_runbook's question is raised whatever the gate would decide:
// under auto-approval, and with a gate that refuses everything, the
// operator is still the one asked (design §12.3, G13).
func TestSaveRunbookIsNotTheGatesCall(t *testing.T) {
	d, rec, proj := deskFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	reg, err := tools.New(t.TempDir(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := registerRunbookTools(reg, d); err != nil {
		t.Fatal(err)
	}
	rec.answer = 0
	backend := &scriptBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: SaveRunbookName, Args: map[string]any{"number": float64(1)}}}},
		{Content: "done"},
	}}
	gate := &refusingGate{}
	ag := agent.New(agent.Options{Backend: backend, Registry: reg, Gate: gate, System: "s", MaxTurns: 4, AutoApprove: true})
	if _, err := ag.Run(context.Background(), "save it", nil); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(rec.asked) != 1 || gate.asked != 0 {
		t.Fatalf("asked the operator %d times, the gate %d", len(rec.asked), gate.asked)
	}
	tg, _ := d.target()
	if raw, _ := runbook.ReadCurrent(tg.Dir, "", "label"); raw != nil {
		t.Fatal("the tool call itself saved")
	}
	if _, err := os.Stat(filepath.Join(tg.Dir, "label.md")); err == nil {
		t.Fatal("written")
	}
}

// The wiring the pure checks rely on (pre-release pass 1, #10): the
// drafting tools are registered on both ends being a terminal, and the
// "once per operator message" count moves only on an operator's turn.
// G3's "cannot reach the network" is the read lane's, held by
// internal/sandbox's profile and real-kernel tests.
func TestRunbookToolsWiring(t *testing.T) {
	_, src := cmdSources(t)
	for file, want := range map[string][]string{
		"startup.go": {
			"sess.atTerminal = term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))",
			"if runbookToolsAllowed(rs.oneShot, sess.atTerminal, sess.atTerminal, sess.workerChild) {",
		},
		"live.go": {"func (sess *liveSession) turn(ctx context.Context, input string, out func(string)) error {\n\treturn sess.turnWith(ctx, input, nil, out)",
			"func (sess *liveSession) turnWith(ctx context.Context, input string, notices []background.Notice, out func(string)) error {\n\tsess.operatorMessages.Add(1)"},
		"runbookdesk.go": {"d.message = sess.operatorMessages.Load"},
	} {
		for _, w := range want {
			if !strings.Contains(src[file], w) {
				t.Errorf("%s no longer has %q", file, w)
			}
		}
	}
	// Only sess.turnWith counts: nothing else adds to the count — not a
	// turn notices started (design §20.5).
	n := 0
	for _, s := range src {
		n += strings.Count(s, "operatorMessages.Add(")
	}
	if n != 1 {
		t.Errorf("operatorMessages is added to in %d places", n)
	}
}

// An input comes through the drafting tool as strictly as the rest (design
// §29.11).
func TestDraftFromArgsTakesTheInputs(t *testing.T) {
	with := func(in any) (runbook.Draft, error) {
		d, _, _, err := draftFromArgs(map[string]any{"name": "fix", "trigger": map[string]any{"external": true, "input": in}})
		return d, err
	}
	d, err := with([]any{
		map[string]any{"name": "kind", "type": "choice", "description": "which", "values": []any{"bug", "other"}, "required": false},
		map[string]any{"name": "note", "type": "text", "description": "what", "max_bytes": float64(4096)},
	})
	if err != nil || len(d.Trigger.Input) != 2 {
		t.Fatalf("%v %+v", err, d.Trigger)
	}
	a, b := d.Trigger.Input[0], d.Trigger.Input[1]
	if a.Name != "kind" || a.Type != "choice" || a.Description != "which" || strings.Join(a.Values, " ") != "bug other" || a.IsRequired() ||
		b.MaxBytes != 4096 || b.Required != nil {
		t.Fatalf("%+v", d.Trigger.Input)
	}
	for _, bad := range []any{"issue", map[string]any{"name": "x"}, []any{"issue"},
		[]any{map[string]any{"name": "x", "default": "1"}}, []any{map[string]any{"name": 1.0}},
		[]any{map[string]any{"values": "a"}}, []any{map[string]any{"max_bytes": "2k"}}, []any{map[string]any{"required": "no"}}} {
		if _, err := with(bad); err == nil || !strings.Contains(err.Error(), "trigger.input") {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

// The daily limits are taken from budget too, where set.toml has them; two
// different ones are not guessed between (design §29.11).
func TestDraftFromArgsTakesTheDailyLimitsInBudget(t *testing.T) {
	for _, tc := range []struct {
		out, in map[string]any
		tokens  int64
		runs    int
		err     string
	}{
		{map[string]any{}, map[string]any{"daily_tokens": 1000.0, "daily_runs": 5.0}, 1000, 5, ""},
		{map[string]any{"daily_tokens": 1000.0}, map[string]any{"daily_tokens": 1000.0, "daily_runs": 5.0}, 1000, 5, ""},
		{map[string]any{"daily_tokens": 1000.0, "daily_runs": 5.0}, map[string]any{}, 1000, 5, ""},
		{map[string]any{"daily_runs": 6.0}, map[string]any{"daily_runs": 5.0}, 0, 0, "daily_runs is given twice"},
		{map[string]any{}, map[string]any{"daily_runs": "5"}, 0, 0, "daily_runs must be a number"},
	} {
		tc.in["tokens_per_run"] = 100.0
		tc.out["budget"] = tc.in
		d, tokens, runs, err := draftFromArgs(tc.out)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%v: %v", tc.out, err)
			}
			continue
		}
		if err != nil || tokens != tc.tokens || runs != tc.runs || d.Budget.TokensPerRun != 100 {
			t.Errorf("%v: %v %d %d %+v", tc.out, err, tokens, runs, d.Budget)
		}
	}
}

// What the tool refuses, it refuses in its own argument names, and the
// answer to a runbook that can be called ends with a line the command
// takes (design §29.11).
func TestProposeSaysWhatToSendAndHowToCall(t *testing.T) {
	d, _, proj := deskFor(t)
	noCriteria := taskDraft(proj, "b")
	noCriteria.Criteria = " "
	if _, err := d.propose(noCriteria, 1000, 5); err == nil || !strings.Contains(err.Error(), "needs the criteria argument") || strings.Contains(err.Error(), "[done]") {
		t.Errorf("%v", err)
	}
	disc := taskDraft(proj, "b")
	disc.Kind = runbook.KindDiscovery
	if _, err := d.propose(disc, 1000, 5); err == nil || !strings.Contains(err.Error(), "leave the criteria argument out") || strings.Contains(err.Error(), "[done]") {
		t.Errorf("%v", err)
	}
	if _, err := d.propose(taskDraft(proj, "b"), 0, 0); err == nil || !strings.Contains(err.Error(), "pass daily_tokens and daily_runs as arguments") {
		t.Errorf("%v", err)
	}

	called := taskDraft(proj, "Label the issue whose number was given as issue, from what comment says.")
	called.Trigger = runbook.Trigger{External: true, MinInterval: "10m", Input: []runbook.Input{
		{Name: "issue", Type: runbook.InputInteger, Description: "its number"},
		{Name: "comment", Type: runbook.InputText, Description: "what was written", MaxBytes: 2048}}}
	for _, bad := range []string{"Label the issue.", "Label {{issue}} from comment.", "Label $ISSUE, the issue, from comment."} {
		x := called
		x.Body = bad
		if _, err := d.propose(x, 1000, 5); err == nil || !strings.Contains(err.Error(), "by its name") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	out, err := d.propose(called, 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	const lead = "Once saved it is called with: nagent worker fire label "
	_, rest, ok := strings.Cut(out, lead)
	args, _, ok2 := strings.Cut(rest, " — give the operator this line as it is.")
	if !ok || !ok2 || strings.Contains(out, "takes no input") {
		t.Fatalf("%q", out)
	}
	args = strings.NewReplacer("<integer>", "7", "<path, or - for standard input>", "-").Replace(args)
	f := strings.Fields(args)
	if len(f) != 4 || f[0] != "--input" || f[2] != "--input-file" {
		t.Fatalf("%q", f)
	}
	given, err := parseFireInputs([]string{f[1]}, []string{f[3]})
	if err != nil {
		t.Fatal(err)
	}
	rb := runbook.Runbook{Name: "label", Head: runbook.Head{Kind: runbook.KindTask, Trigger: called.Trigger}}
	in, refused, err := readFireInputs(rb, given, strings.NewReader("text"))
	if err != nil || refused != nil || in["issue"] != "7" || in["comment"] != "text" {
		t.Fatalf("%v %v %v", in, refused, err)
	}

	plain := taskDraft(proj, "Label them.")
	plain.Trigger = runbook.Trigger{External: true, MinInterval: "10m"}
	if out, err := d.propose(plain, 1000, 5); err != nil || !strings.Contains(out, "nagent worker fire label — give") || !strings.Contains(out, "It takes no input") {
		t.Errorf("%v %q", err, out)
	}
	if out, err := d.propose(taskDraft(proj, "Label them."), 1000, 5); err != nil || strings.Contains(out, "worker fire") {
		t.Errorf("%v %q", err, out)
	}
}
