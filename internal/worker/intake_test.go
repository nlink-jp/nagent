package worker

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/intake"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// intakeHarness is a set with a discovery feeding a task runbook, the
// five default perspectives, the ledger on the harness's clock.
func intakeHarness(t *testing.T) (*harness, *fakeLaunch) {
	t.Helper()
	find := runbook.Runbook{Name: "find", Body: "Read new issues.", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, f := newFakeHarness(t, 50, find, rbTask("label", "Label it."))
	for _, p := range intake.Defaults {
		h.set.Intake = append(h.set.Intake, runbook.IntakePerspective{Perspective: p})
	}
	h.set.Decl.Budget.DailyIntake = 100
	h.d.Ledger.Now = func() time.Time { return h.now }
	h.d.Reload()
	return h, f
}

// found is an entry a discovery put in.
func (h *harness) found(discovery string) ledger.Entry {
	h.t.Helper()
	e, err := h.d.Ledger.Add(ledger.New{Runbook: "label", Title: "t", Body: "the task", Key: "k" + time.Now().Format("150405.000000000"),
		RunbookHash: "h-label", MaxAttempts: 1, State: ledger.Review, Discovery: discovery, DiscoveryHash: "h-find"})
	if err != nil {
		h.t.Fatal(err)
	}
	h.d.Refresh()
	return e
}

// answer finishes the last evaluation child with these verdicts, one per
// default perspective in order ("" leaves the perspective out).
func (f *fakeLaunch) answer(t *testing.T, h *harness, verdicts ...string) Spec {
	t.Helper()
	f.mu.Lock()
	c, spec := f.children[len(f.children)-1], f.started[len(f.started)-1]
	f.mu.Unlock()
	if spec.Kind != KindIntake {
		t.Fatalf("the last child is a %s", spec.Kind)
	}
	runDir := filepath.Join(RunsDir(h.dir), spec.RunID)
	for i, v := range verdicts {
		if v == "" {
			continue
		}
		code := intake.CodeNone
		if v == string(intake.Rejected) {
			code = "instruction"
		}
		if err := AppendIntake(runDir, IntakeLine{RunID: spec.RunID, EntryID: spec.EntryID, Perspective: spec.Intake.Perspectives[i].Name, Verdict: v, Code: code}); err != nil {
			t.Fatal(err)
		}
	}
	close(c.done)
	h.step(false, false)
	return spec
}

func all(v string) []string { return []string{v, v, v, v, v} }

// Every perspective approving puts the entry in the queue, approved by
// intake, and the run follows; the slot went to the evaluation first
// (design §15.2, Q15-5).
func TestIntakeApproves(t *testing.T) {
	h, f := intakeHarness(t)
	e := h.found("find")
	h.step(false, false)
	if len(f.started) != 1 || f.started[0].Kind != KindIntake || f.started[0].EntryID != e.ID || len(f.started[0].Intake.Perspectives) != 5 {
		t.Fatalf("%+v", f.started)
	}
	spec := f.started[0]
	if spec.Intake.Taking.Body != "Label it." || spec.Intake.Discovery.Body != "Read new issues." || spec.Intake.TakingHash != "h-label" || spec.Intake.Title != "t" {
		t.Fatalf("%+v", spec.Intake)
	}
	f.answer(t, h, all("approved")...)
	got := h.entry(e.ID)
	if got.State != ledger.Running || got.ApprovedBy != ledger.ApprovedByIntake || got.ApprovedHash != "h-label" {
		t.Fatalf("%+v", got)
	}
	if len(f.started) != 2 || f.started[1].Kind != runbook.KindTask {
		t.Fatalf("%+v", f.started)
	}
	if !h.ev.has("intake "+e.ID+" intake/injection approved none 1") || !h.ev.has("start label "+e.ID) || !h.ev.has("cleared "+e.ID+" intake") {
		t.Fatalf("%v", h.ev.lines)
	}
	ev, _ := h.d.Ledger.Evaluations(e.ID)
	if len(ev) != 5 || ev[0].Name != "intake/injection" || ev[0].RunID != spec.RunID {
		t.Fatalf("%+v", ev)
	}
}

// One rejection rejects, whatever the others said (design §15.2).
func TestIntakeRejects(t *testing.T) {
	h, f := intakeHarness(t)
	e := h.found("find")
	h.step(false, false)
	f.answer(t, h, "approved", "", "rejected", string(intake.Skipped), string(intake.Skipped))
	if got := h.entry(e.ID); got.State != ledger.Rejected || got.LastReason != ledger.ReasonIntakeRejected {
		t.Fatalf("%+v", got)
	}
}

// A missing verdict is no answer: tried again after 5 minutes of awake
// time, then 30, and rejected evaluator_unavailable on the third
// (design §15.6, Q15-4, I13).
func TestIntakeRetries(t *testing.T) {
	h, f := intakeHarness(t)
	e := h.found("find")
	h.step(false, false)
	f.answer(t, h, "approved", "approved", "approved", "approved", "")
	if got := h.entry(e.ID); got.State != ledger.Review || got.Intake.Tries != 1 {
		t.Fatalf("%+v", got)
	}
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatal("tried again at once")
	}
	h.awake += 5 * time.Minute
	h.step(false, false)
	if len(f.started) != 2 || f.started[1].Intake.Try != 2 {
		t.Fatalf("%+v", f.started)
	}
	f.answer(t, h, all("none")...)
	h.awake += 29 * time.Minute
	h.step(false, false)
	if len(f.started) != 2 {
		t.Fatal("the second wait is not 30 minutes")
	}
	h.awake += time.Minute
	h.step(false, false)
	f.answer(t, h, all("none")...)
	if got := h.entry(e.ID); got.State != ledger.Rejected || got.LastReason != ledger.ReasonEvaluatorUnavailable {
		t.Fatalf("%+v", got)
	}
	// Skipped without a rejection is not every perspective speaking.
	e2 := h.found("find")
	h.step(false, false)
	f.answer(t, h, "approved", "approved", "approved", "approved", string(intake.Skipped))
	if got := h.entry(e2.ID); got.State != ledger.Review || got.Intake.Tries != 1 {
		t.Fatalf("%+v", got)
	}
}

// Entries not evaluated wait at review, uncounted: an unconfirmed or
// disabled runbook, no discovery runbook, a gone discovery runbook
// (design §15.2, I5, I12).
func TestIntakeNotEvaluated(t *testing.T) {
	for name, tc := range map[string]struct {
		discovery string
		prepare   func(h *harness)
		why       string
	}{
		"unconfirmed":    {"find", func(h *harness) { h.unconfirm("label") }, "not confirmed"},
		"disabled":       {"find", func(h *harness) { h.set.Runbooks[1].Disabled = true; h.d.Reload() }, "disabled"},
		"from before":    {"", func(*harness) {}, "came in before"},
		"discovery gone": {"elsewhere", func(*harness) {}, "discovery runbook that found it is gone"},
	} {
		h, f := intakeHarness(t)
		tc.prepare(h)
		e := h.found(tc.discovery)
		notes := strings.Join(h.d.Step(h.now, h.awake, false, false), "\n")
		if len(f.started) != 0 || !strings.Contains(notes, "are not evaluated now") {
			t.Fatalf("%s: %+v\n%s", name, f.started, notes)
		}
		if got := h.entry(e.ID); got.State != ledger.Review || got.Intake.Tries != 0 || !strings.Contains(h.d.IntakeWhy(e.ID), tc.why) {
			t.Fatalf("%s: %+v %q", name, got, h.d.IntakeWhy(e.ID))
		}
	}
}

// The operator's review keeps a passed entry at review; turning it off
// evaluates it again rather than queueing it on old verdicts (design
// §15.5, Q15-7).
func TestIntakeOperatorReview(t *testing.T) {
	h, f := intakeHarness(t)
	h.set.Decl.Intake.OperatorReview = true
	h.d.Reload()
	e := h.found("find")
	h.step(false, false)
	f.answer(t, h, all("approved")...)
	if got := h.entry(e.ID); got.State != ledger.Review || !got.Intake.Passed {
		t.Fatalf("%+v", got)
	}
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatal("evaluated again while the review is on")
	}
	h.set.Decl.Intake.OperatorReview = false
	h.d.Reload()
	notes := strings.Join(h.d.Step(h.now, h.awake, false, false), "\n")
	if len(f.started) != 2 || f.started[1].Kind != KindIntake || !strings.Contains(notes, "operator's review after the evaluators is off") {
		t.Fatalf("%+v\n%s", f.started, notes)
	}
	if got := h.entry(e.ID); got.Intake.Passed {
		t.Fatalf("%+v", got)
	}
}

// Approving needs the taking runbook as the evaluation began: changed
// meanwhile, the entry is evaluated again, uncounted (design §15.2).
func TestIntakeRunbookChangedMeanwhile(t *testing.T) {
	h, f := intakeHarness(t)
	e := h.found("find")
	h.step(false, false)
	h.set.Runbooks[1].Hash = "h-label-2"
	h.set.Confirmed["label"] = runbook.Confirmation{Fingerprint: "h-label-2"}
	h.d.Reload()
	f.answer(t, h, all("approved")...)
	if got := h.entry(e.ID); got.State != ledger.Review || got.Intake.Tries != 0 || got.ApprovedBy != "" {
		t.Fatalf("%+v", got)
	}
	if len(f.started) != 2 || f.started[1].Intake.TakingHash != "h-label-2" {
		t.Fatalf("not evaluated again: %+v", f.started)
	}
}

// The day's evaluations stop at daily_intake, apart from the runs
// (design §15.6, Q15-6).
func TestIntakeDailyCap(t *testing.T) {
	h, f := intakeHarness(t)
	h.set.Decl.Budget.DailyIntake = 1
	h.d.Reload()
	h.found("find")
	h.found("find")
	h.step(false, false)
	f.answer(t, h, all("rejected")...)
	notes := strings.Join(h.d.Step(h.now, h.awake, false, false), "\n")
	if len(f.started) != 1 || !strings.Contains(notes, "daily_intake") {
		t.Fatalf("%+v\n%s", f.started, notes)
	}
	if day, n := h.d.runsToday(h.now); n != 0 {
		t.Fatalf("an evaluation counted as a run: %s %d", day, n)
	}
	h.now = h.now.Add(24 * time.Hour)
	h.step(false, false)
	if len(f.started) != 2 || f.started[1].EntryID == f.started[0].EntryID {
		t.Fatalf("%+v", f.started)
	}
}

// A child stopped on a perspective's own set holds all evaluation until
// a reload succeeds; one that ended before calling a model holds it too;
// neither is counted (design §15.6, I10, I23).
func TestIntakeHolds(t *testing.T) {
	h, f := intakeHarness(t)
	e := h.found("find")
	h.step(false, false)
	spec := f.started[0]
	runDir := filepath.Join(RunsDir(h.dir), spec.RunID)
	if err := WriteChildInfo(runDir, ChildInfo{Stopped: ReasonModelSetChanged, Perspective: "scope"}); err != nil {
		t.Fatal(err)
	}
	h.d.mu.Lock()
	h.d.reloadNow = false // as if the reload failed: the set in use stays
	h.d.mu.Unlock()
	f.answer(t, h)
	h.d.mu.Lock()
	h.d.reloadNow = false
	h.d.mu.Unlock()
	notes := strings.Join(h.d.Step(h.now, h.awake, false, false), "\n")
	if len(f.started) != 1 || !strings.Contains(notes, "a perspective's model set") {
		t.Fatalf("%+v\n%s", f.started, notes)
	}
	if got := h.entry(e.ID); got.Intake.Tries != 0 {
		t.Fatalf("%+v", got)
	}
	h.d.Reload()
	h.step(false, false)
	if len(f.started) != 2 {
		t.Fatal("not evaluated after the reload")
	}
	// Ended before calling a model: no verdicts.
	f.answer(t, h)
	notes = strings.Join(h.d.Step(h.now, h.awake, false, false), "\n")
	if len(f.started) != 2 || !strings.Contains(notes, "ended before calling a model") {
		t.Fatalf("%+v\n%s", f.started, notes)
	}
	if got := h.entry(e.ID); got.Intake.Tries != 0 {
		t.Fatalf("%+v", got)
	}
}

// A set without the five defaults evaluates nothing, and a spec without
// them approves nothing.
func TestIntakeNeedsTheDefaults(t *testing.T) {
	h, f := intakeHarness(t)
	h.set.Intake = h.set.Intake[:4]
	h.d.Reload()
	h.found("find")
	if notes := strings.Join(h.d.Step(h.now, h.awake, false, false), "\n"); len(f.started) != 0 || !strings.Contains(notes, "five default perspectives") {
		t.Fatalf("%+v\n%s", f.started, notes)
	}
	if o, _ := combine(Spec{RunID: "r", EntryID: "e", Intake: &IntakeSpec{}}, nil); o != ledger.OutcomeNoAnswer {
		t.Fatalf("%v", o)
	}
}

// A discovery's entries keep the discovery runbook (design §15.2, I5).
func TestIngestKeepsTheDiscovery(t *testing.T) {
	h, f := intakeHarness(t)
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.step(false, false)
	spec := f.started[0]
	runDir := filepath.Join(RunsDir(h.dir), spec.RunID)
	if err := AppendTask(runDir, []byte(`{"runbook":"label","key":"k1","title":"t","body":"b","source":"s"}`)); err != nil {
		t.Fatal(err)
	}
	f.end(t, h, "")
	list, _, _ := h.d.Ledger.List()
	if len(list) != 1 || list[0].Discovery != "find" || list[0].DiscoveryHash != "h-find" {
		t.Fatalf("%+v", list)
	}
}

// A freed slot goes to the evaluation before a queued task (design
// §15.2, Q15-5), and the two never run at once.
func TestIntakeGoesFirst(t *testing.T) {
	h, f := intakeHarness(t)
	q := h.queue("label", "")
	e := h.found("find")
	h.step(false, false)
	if len(f.started) != 1 || f.started[0].Kind != KindIntake || f.started[0].EntryID != e.ID {
		t.Fatalf("%+v", f.started)
	}
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatal("two children at once")
	}
	f.answer(t, h, all("rejected")...)
	if len(f.started) != 2 || f.started[1].EntryID != q.ID {
		t.Fatalf("%+v", f.started)
	}
	// The operator approved this one.
	if !h.ev.has("cleared " + q.ID + " ledger") {
		t.Fatalf("%v", h.ev.lines)
	}
}

// The lines are read against the spec (design §15.2, I13): another run's
// or entry's lines are not this evaluation's, and a perspective answering
// twice is not one answer.
func TestIntakeCombine(t *testing.T) {
	var ps []IntakeSpecPerspective
	for _, p := range intake.Defaults {
		ps = append(ps, IntakeSpecPerspective{Name: p.Name})
	}
	spec := Spec{RunID: "r", EntryID: "e", Intake: &IntakeSpec{Perspectives: ps}}
	line := func(run, entry, p, v string) IntakeLine {
		return IntakeLine{RunID: run, EntryID: entry, Perspective: p, Verdict: v}
	}
	var approve []IntakeLine
	for _, p := range ps {
		approve = append(approve, line("r", "e", p.Name, "approved"))
	}
	if o, _ := combine(spec, approve); o != ledger.OutcomeApproved {
		t.Fatalf("%v", o)
	}
	// Another run's rejection, or another entry's, is not this one's.
	for _, l := range []IntakeLine{line("other", "e", "scope", "rejected"), line("r", "other", "scope", "rejected")} {
		if o, _ := combine(spec, append(append([]IntakeLine{}, approve...), l)); o != ledger.OutcomeApproved {
			t.Fatalf("%+v counted: %v", l, o)
		}
	}
	// Another run's approvals do not stand in for this one's.
	var foreign []IntakeLine
	for _, p := range ps {
		foreign = append(foreign, line("other", "e", p.Name, "approved"))
	}
	if o, _ := combine(spec, foreign); o != ledger.OutcomeNoAnswer {
		t.Fatalf("%v", o)
	}
	// Twice is not one answer, even twice approving.
	twice := append(append([]IntakeLine{}, approve...), line("r", "e", "scope", "approved"))
	if o, out := combine(spec, twice); o != ledger.OutcomeNoAnswer || out[1].Problem != "answered twice" {
		t.Fatalf("%v %+v", o, out)
	}
	// A name not in the spec is ignored.
	if o, out := combine(spec, append(append([]IntakeLine{}, approve...), line("r", "e", "tone", "rejected"))); o != ledger.OutcomeApproved || len(out) != 5 {
		t.Fatalf("%v %+v", o, out)
	}
}
