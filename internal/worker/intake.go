package worker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/intake"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// KindIntake is the evaluation child's kind (design §15.2).
const KindIntake = "intake"

// IntakeFile is where the evaluation child adds each perspective's
// verdict as its answer arrives (design §15.2, I22).
const IntakeFile = "intake.jsonl"

// intakeTodayFile counts the day's evaluations (design §15.6, Q15-6).
const intakeTodayFile = "intake-today.json"

// Bounds of an evaluation.
const (
	maxIntakeBytes = 64 << 10
	// IntakeCallCap bounds one evaluator call, and IntakePerPerspective
	// the child, per perspective (design §15.2, §15.11). Measured: a call
	// on Vertex averaged 7 to 11 seconds and its longest took 62; a local
	// model's first call, loading it, 86.
	IntakeCallCap        = 120 * time.Second
	IntakePerPerspective = 150 * time.Second
)

// IntakeSpec is what an evaluation child is handed beside Spec's set and
// destinations (the taking runbook's): the perspectives with their own
// sets, the task as taken in (its body on standard input) and the two
// runbooks the operator wrote.
type IntakeSpec struct {
	Perspectives []IntakeSpecPerspective `json:"perspectives"`
	Title        string                  `json:"title,omitempty"`
	Key          string                  `json:"key,omitempty"`
	Source       string                  `json:"source,omitempty"`
	Taking       intake.RunbookText      `json:"taking"`
	Discovery    intake.RunbookText      `json:"discovery"`
	// TakingHash is the taking runbook's fingerprint when the evaluation
	// began: approval needs it unchanged (design §15.2).
	TakingHash string `json:"taking_hash"`
	Try        int    `json:"try"`
}

// IntakeSpecPerspective is one perspective in a spec. ModelSet "" is the
// taking runbook's set (Spec.ModelSet and Spec.Dests).
type IntakeSpecPerspective struct {
	Name     string            `json:"name"`
	Persona  string            `json:"persona"`
	Codes    []string          `json:"codes"`
	Default  bool              `json:"default,omitempty"`
	ModelSet string            `json:"model_set,omitempty"`
	Dests    []runbook.UseDest `json:"dests,omitempty"`
}

// Perspective is the evaluator's point of view as internal/intake has it.
func (p IntakeSpecPerspective) Perspective() intake.Perspective {
	return intake.Perspective{Name: p.Name, Persona: p.Persona, Codes: p.Codes, Default: p.Default}
}

// IntakeLine is one line of intake.jsonl.
type IntakeLine struct {
	RunID       string  `json:"run_id"`
	EntryID     string  `json:"entry_id"`
	Perspective string  `json:"perspective"`
	Verdict     string  `json:"verdict"`
	Confidence  float64 `json:"confidence,omitempty"`
	Code        string  `json:"code,omitempty"`
	Reason      string  `json:"reason,omitempty"`
	ModelSet    string  `json:"model_set,omitempty"`
	Model       string  `json:"model,omitempty"`
	Problem     string  `json:"problem,omitempty"`
}

// AppendIntake adds one verdict to the run's intake.jsonl.
func AppendIntake(runDir string, l IntakeLine) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(runDir, IntakeFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(b, '\n'))
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// readIntake reads intake.jsonl, bounded; a missing file is no lines.
func readIntake(runDir string) ([]IntakeLine, error) {
	b, err := readNoFollow(filepath.Join(runDir, IntakeFile), maxIntakeBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// b is bounded already: split, not scanned.
	var out []IntakeLine
	for _, raw := range bytes.Split(b, []byte("\n")) {
		var l IntakeLine
		if len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &l) == nil {
			out = append(out, l)
		}
	}
	return out, nil
}

// combine reads an evaluation's lines against the spec (design §15.2,
// I13): every perspective of the spec needs a verdict for this run and
// entry; a missing one is no answer and a name not in the spec is
// ignored. One rejection rejects; a skipped perspective counts only
// after a rejection.
func combine(spec Spec, lines []IntakeLine) (ledger.Outcome, []IntakeLine) {
	got := map[string]IntakeLine{}
	for _, l := range lines {
		if l.RunID != spec.RunID || l.EntryID != spec.EntryID {
			continue
		}
		if _, seen := got[l.Perspective]; seen {
			// A perspective answered twice is not one answer.
			got[l.Perspective] = IntakeLine{RunID: l.RunID, EntryID: l.EntryID, Perspective: l.Perspective, Verdict: string(intake.None), Problem: "answered twice"}
			continue
		}
		got[l.Perspective] = l
	}
	if len(spec.Intake.Perspectives) < len(intake.Defaults) {
		// No evaluator, no approval: a spec without the five defaults is
		// not an evaluation.
		return ledger.OutcomeNoAnswer, nil
	}
	rejected, missing := false, false
	var out []IntakeLine
	for _, p := range spec.Intake.Perspectives {
		l, ok := got[p.Name]
		if !ok {
			l = IntakeLine{RunID: spec.RunID, EntryID: spec.EntryID, Perspective: p.Name, Verdict: string(intake.None), Problem: "no verdict"}
		}
		switch intake.Verdict(l.Verdict) {
		case intake.Rejected:
			rejected = true
		case intake.Approved, intake.Skipped:
		default:
			l.Verdict = string(intake.None)
			missing = true
		}
		out = append(out, l)
	}
	switch {
	case rejected:
		return ledger.OutcomeRejected, out
	case missing:
		return ledger.OutcomeNoAnswer, out
	}
	for _, l := range out {
		if l.Verdict == string(intake.Skipped) {
			// Skipped without a rejection: not every perspective spoke.
			return ledger.OutcomeNoAnswer, out
		}
	}
	return ledger.OutcomeApproved, out
}

// Whom an entry at review waits for (design §31.6).
const (
	WaitsForOperator  = "operator"
	WaitsForEvaluator = "evaluator"
	WaitsForRetry     = "retry"
)

// Why an entry at review waits for the operator.
const (
	WhyPassed             = "passed"
	WhyReturned           = "returned"
	WhyRunbookGone        = "runbook_gone"
	WhyRunbookDisabled    = "runbook_disabled"
	WhyRunbookUnconfirmed = "runbook_unconfirmed"
	WhyBeforeEvaluation   = "before_evaluation"
	WhyDiscoveryGone      = "discovery_gone"
	WhyNotFed             = "not_fed"
	WhyModelSetHeld       = "model_set_held"
)

var intakeWhyText = map[string]string{
	WhyRunbookGone:        "its runbook is gone",
	WhyRunbookDisabled:    "its runbook is disabled",
	WhyRunbookUnconfirmed: "its runbook is not confirmed as it is",
	WhyBeforeEvaluation:   "it came in before the evaluation at intake, so it waits for your review",
	WhyDiscoveryGone:      "the discovery runbook that found it is gone, so it waits for your review",
	WhyNotFed:             "the discovery runbook that found it no longer feeds its runbook, so it waits for your review",
	WhyModelSetHeld:       "its runbook's model set did not reload",
}

// IntakeWhy says why an entry at review is not evaluated against set, ""
// when it is.
func IntakeWhy(set *runbook.Set, e ledger.Entry) string { return intakeWhyText[intakeWhyCode(set, e)] }

func intakeWhyCode(set *runbook.Set, e ledger.Entry) string {
	rb, ok := set.Find(e.Runbook)
	switch {
	case !ok:
		return WhyRunbookGone
	case rb.Disabled:
		return WhyRunbookDisabled
	case !set.IsConfirmed(rb):
		return WhyRunbookUnconfirmed
	case e.Discovery == "":
		return WhyBeforeEvaluation
	}
	disc, ok := set.Find(e.Discovery)
	if !ok {
		return WhyDiscoveryGone
	}
	if !slices.Contains(disc.Head.Feeds, e.Runbook) {
		// Its runbook's fingerprint holds the perspectives' own
		// destinations only while a discovery feeds it (design §15.4;
		// pre-release pass 1 of step 3, #4).
		return WhyNotFed
	}
	return ""
}

// WaitsFor says whom an entry at review waits for, and why when it is the
// operator: a discovered task is at review while it is evaluated too, and
// that is not a wait for a person (design §31.6). held says a runbook is
// held by its model set, which only the worker knows. Both are "" for an
// entry in another state.
func WaitsFor(set *runbook.Set, e ledger.Entry, held func(runbook string) bool, now time.Time) (who, why string) {
	if e.State != ledger.Review {
		return "", ""
	}
	if e.ApprovedBy != "" || e.Timed {
		return WaitsForOperator, WhyReturned
	}
	if e.Intake.Passed && set.Decl.Intake.OperatorReview {
		return WaitsForOperator, WhyPassed
	}
	if code := intakeWhyCode(set, e); code != "" {
		return WaitsForOperator, code
	}
	if held != nil && held(e.Runbook) {
		return WaitsForOperator, WhyModelSetHeld
	}
	if e.Intake.Tries > 0 && now.Before(e.Intake.Next) {
		return WaitsForRetry, ""
	}
	return WaitsForEvaluator, ""
}

func (d *RunbookDispatcher) intakeWhy(e ledger.Entry) string {
	if why := IntakeWhy(d.set, e); why != "" {
		return why
	}
	if d.setHeld(e.Runbook) {
		return intakeWhyText[WhyModelSetHeld]
	}
	return ""
}

// wantsIntake says whether an entry at review waits for an evaluation:
// not approved, not passed (or passed while the review was on, which is
// off now), and past its retry wait.
func (d *RunbookDispatcher) wantsIntake(e ledger.Entry, now time.Time, awake time.Duration) bool {
	if e.State != ledger.Review || e.ApprovedBy != "" || e.Timed {
		return false
	}
	if d.cur != nil && d.cur.info.Kind == KindIntake && d.cur.spec.EntryID == e.ID {
		// Being evaluated now.
		return false
	}
	if e.Intake.Passed {
		return !d.set.Decl.Intake.OperatorReview
	}
	if at, ok := d.intakeAt[e.ID]; ok {
		return awake >= at
	}
	return !now.Before(e.Intake.Next)
}

// intakeToday reads the day's count of evaluations, failing closed on a
// file it cannot read (§16.2, J15).
func (d *RunbookDispatcher) intakeToday(now time.Time) dayCount {
	return readDayCount(filepath.Join(d.Dir, intakeTodayFile), "runs", now)
}

// intakeView is where the evaluation at intake stands on one tick: the
// entries that may be evaluated now, what holds them, and the notes the
// heartbeat gives every tick, whatever the slot does (pre-release pass 1
// of step 3, #2).
type intakeView struct {
	ids  []string
	held bool
	// count is the day's evaluations (§15.6), read failing closed.
	count dayCount
	// unreadable says count's file could not be read (§16.2, J15).
	unreadable bool
	notes      []Condition
}

func (d *RunbookDispatcher) intakeView(now time.Time, awake time.Duration) intakeView {
	var v intakeView
	notEvaluated := 0
	for id, e := range d.index {
		if !d.wantsIntake(e, now, awake) {
			continue
		}
		if d.intakeWhy(e) != "" {
			notEvaluated++
			continue
		}
		v.ids = append(v.ids, id)
	}
	sort.Strings(v.ids)
	v.count = d.intakeToday(now)
	if v.count.Unreadable {
		// Taken as the day's limit reached, and written so: the next day
		// counts afresh (§16.2, J15).
		v.count.N, v.count.Unreadable, v.count.Taken = int64(d.set.Decl.Budget.DailyIntake), false, true
		v.unreadable = true
		_ = writeDayCount(filepath.Join(d.Dir, intakeTodayFile), "runs", v.count)
	}
	used, limit := num(v.count.N), num(d.set.Decl.Budget.DailyIntake)
	// What runs and what waits to be tried again (§15.7; pre-release
	// pass 2, #9).
	if d.cur != nil && d.cur.info.Kind == KindIntake {
		v.notes = append(v.notes, newCondition(CondEvaluating).on(SubjectEntry, d.cur.spec.EntryID).with(Values{Runbook: d.cur.info.Runbook}))
	}
	again := 0
	for _, e := range d.index {
		if e.State == ledger.Review && e.ApprovedBy == "" && !e.Timed && !e.Intake.Passed && e.Intake.Tries > 0 && !d.wantsIntake(e, now, awake) &&
			(d.cur == nil || d.cur.spec.EntryID != e.ID) {
			again++
		}
	}
	if again > 0 {
		v.notes = append(v.notes, newCondition(CondEvaluationsRetrying).with(Values{Count: num(again), Used: used, Max: limit}))
	}
	if len(v.ids) > 0 {
		v.notes = append(v.notes, newCondition(CondEvaluationsWaiting).with(Values{Count: num(len(v.ids)), Used: used, Max: limit}))
	}
	if notEvaluated > 0 {
		v.notes = append(v.notes, newCondition(CondEntriesNotEvaluated).with(Values{Count: num(notEvaluated)}))
	}
	if len(v.ids) == 0 {
		return v
	}
	// What holds evaluation is said while something waits for it.
	v.held = true
	switch {
	case len(d.set.Intake) < len(intake.Defaults):
		v.notes = append(v.notes, newCondition(CondEvaluationHeld).with(Values{Why: EvalHeldPerspectives}))
	case d.intakeHeldBySet:
		v.notes = append(v.notes, newCondition(CondEvaluationHeld).with(Values{Why: EvalHeldModelSet}))
	case d.intakeHeld != "":
		v.notes = append(v.notes, newCondition(CondEvaluationHeld).with(Values{Why: EvalHeldOther}).saying(d.intakeHeld))
	case v.unreadable:
		d.exhausted("intake", v.count.Day, v.count.N, int64(d.set.Decl.Budget.DailyIntake), true)
		v.notes = append(v.notes, dayLimit(LimitEvaluations, v.count, *limit)...)
	case v.count.N >= int64(d.set.Decl.Budget.DailyIntake):
		d.exhausted("intake", v.count.Day, v.count.N, int64(d.set.Decl.Budget.DailyIntake), false)
		v.notes = append(v.notes, dayLimit(LimitEvaluations, v.count, *limit)...)
	default:
		v.held = false
	}
	if !d.set.Decl.Intake.OperatorReview {
		// Said while there is something it decides (design §15.5, Q15-7).
		v.notes = append(v.notes, newCondition(CondOperatorReviewOff))
	}
	return v
}

// startIntake starts an evaluation child for the oldest entry that may
// be evaluated now (design §15.2), reporting whether it started one.
func (d *RunbookDispatcher) startIntake(v intakeView, awake time.Duration) bool {
	if v.held || len(v.ids) == 0 {
		return false
	}
	e := d.index[v.ids[0]]
	if e.Intake.Passed {
		// Passed while the review was on, which is off now: evaluated
		// again, not queued on old verdicts (design §15.5, Q15-7).
		ne, err := d.Ledger.Reevaluate(e.ID)
		if err != nil {
			d.refresh()
			return false
		}
		d.index[e.ID], e = ne, ne
	}
	if d.launchIntake(e, awake) {
		c := v.count
		c.N++
		_ = writeDayCount(filepath.Join(d.Dir, intakeTodayFile), "runs", c)
		return true
	}
	// It did not start: not counted, and tried again later rather than
	// at once, so the entries after it are not stuck behind it (pre-
	// release pass 1 of step 3, #6).
	if d.intakeAt == nil {
		d.intakeAt = map[string]time.Duration{}
	}
	d.intakeAt[e.ID] = awake + ledger.IntakeRetry(1)
	d.intakeStartFailed = e.ID
	return false
}

func runbookText(rb runbook.Runbook) intake.RunbookText {
	return intake.RunbookText{Name: rb.Name, Description: rb.Head.Description, Can: rb.Head.Can, Tools: rb.Tools, Criteria: rb.Head.Done.Criteria, Body: rb.Body}
}

// launchIntake starts the evaluation child of one entry.
func (d *RunbookDispatcher) launchIntake(e ledger.Entry, awake time.Duration) bool {
	taking, _ := d.set.Find(e.Runbook)
	disc, _ := d.set.Find(e.Discovery)
	runID := ledger.NewID(d.now())
	ne, err := d.Ledger.BeginEvaluation(e.ID, runID)
	if err != nil {
		d.refresh()
		return false
	}
	d.index[e.ID] = ne
	in := &IntakeSpec{Title: e.Title, Key: e.Key, Source: e.Source, Taking: runbookText(taking), Discovery: runbookText(disc),
		TakingHash: taking.Hash, Try: e.Intake.Tries + 1}
	for _, p := range d.set.Intake {
		in.Perspectives = append(in.Perspectives, IntakeSpecPerspective{Name: p.Name, Persona: p.Persona, Codes: p.Codes, Default: p.Default,
			ModelSet: p.ModelSet, Dests: p.Dests})
	}
	spec := Spec{RunID: runID, Runbook: taking.Name, Kind: KindIntake, Hash: taking.Hash, Project: taking.Project, Config: d.Config,
		ModelSet: taking.ModelSet, Dests: taking.Dests, EntryID: e.ID, Intake: in,
		// What is left of the day: the evaluators have no runbook cap
		// (design §16.2).
		TokenCap: d.tokensLeft(), CapReason: ReasonDailyTokens}
	info := RunInfo{RunID: runID, Runbook: taking.Name, Kind: KindIntake, EntryID: e.ID, Attempt: in.Try, ModelSet: taking.ModelSet, ClearedBy: "confirmed"}
	body, err := d.Ledger.Body(e.ID)
	if err != nil {
		return false
	}
	runDir, err := WriteSpec(d.runsDir(), spec)
	if err != nil {
		return false
	}
	d.recordPending(info)
	proc, err := d.Launch(spec, runDir, body)
	if err != nil {
		return false
	}
	d.cur = &active{day: d.now().Local().Format("2006-01-02"), tokenDay: d.tokens.Day, info: info, spec: spec, runDir: runDir, proc: proc, awake: awake,
		limit: time.Duration(len(in.Perspectives)) * IntakePerPerspective}
	d.recordChildren()
	if d.Events != nil {
		d.Events.RunStart(info)
	}
	return true
}

// finishIntake settles an evaluation child that ended (design §15.2,
// §15.6).
func (d *RunbookDispatcher) finishIntake(a *active, awake time.Duration, info ChildInfo) (string, string) {
	if bounce(info.Stopped) {
		// Not counted: the set is read again, and evaluation is held while
		// that fails (design §15.6, I10).
		d.reloadNow = true
		if info.Perspective != "" {
			d.intakeHeldBySet = true
		} else {
			if d.bounced == nil {
				d.bounced = map[string]string{}
			}
			d.bounced[a.info.Runbook] = bouncedBy(info.Stopped)
		}
		return StatusFailed, info.Stopped
	}
	if info.Stopped == ReasonDailyTokens || info.Stopped == ReasonTokenCap {
		// Stopped by the day's tokens, or given none: not counted; the
		// entry waits at review and is evaluated again (design §16.5).
		return StatusFailed, info.Stopped
	}
	lines, rerr := readIntake(a.runDir)
	if rerr != nil {
		// Unreadable or over its bound: every perspective is no answer
		// (design §15.2, 6; pre-release pass 1 of step 3, #7).
		lines = nil
	}
	if rerr == nil && len(lines) == 0 && a.reason == "" {
		// Ended before calling a model (an unreadable configuration or
		// spec): not counted, and evaluation waits for a reload (I23).
		d.intakeHeld = fmt.Sprintf("an evaluation child ended before calling a model (exit %d; its stderr is in the run's record)", a.proc.ExitCode())
		return StatusFailed, fmt.Sprintf("exit_%d", a.proc.ExitCode())
	}
	if a.reason == ReasonInterrupted || a.reason == ReasonCancelled {
		// Interrupted: stopped by stop or a signal to the worker (pause
		// lets a running child finish); not counted, evaluated again
		// (design §15.6, §17.8). Cancelled: the operator decided or
		// cancelled the entry, so it left review and nothing is
		// evaluated again.
		return StatusFailed, a.reason
	}
	outcome, combined := combine(a.spec, lines)
	for i := range combined {
		combined[i].Code = d.knownCode(combined[i].Perspective, combined[i].Code)
	}
	e := d.index[a.spec.EntryID]
	if outcome == ledger.OutcomeApproved {
		// Approving: the taking runbook as the evaluation began, confirmed
		// and enabled, and the perspectives the set evaluates with now;
		// otherwise evaluated again, uncounted (§15.2; #16).
		rb, ok := d.set.Find(e.Runbook)
		if !ok || rb.Hash != a.spec.Intake.TakingHash || !d.set.IsConfirmed(rb) || rb.Disabled || !d.samePerspectives(a.spec) {
			return StatusFailed, "runbook_changed"
		}
	}
	res := ledger.IntakeResult{RunID: a.spec.RunID, Outcome: outcome, Hash: a.spec.Intake.TakingHash, OperatorReview: d.set.Decl.Intake.OperatorReview}
	for _, l := range combined {
		res.Lines = append(res.Lines, ledger.Decision{Name: "intake/" + l.Perspective, Approved: l.Verdict == string(intake.Approved),
			Reason: l.Reason, Verdict: l.Verdict, Code: l.Code, ModelSet: l.ModelSet, Model: l.Model, Try: a.spec.Intake.Try, RunID: a.spec.RunID,
			Problem: clipProblem(l.Problem)})
	}
	ne, err := d.Ledger.Evaluated(a.spec.EntryID, res)
	if err == nil || errors.Is(err, ledger.ErrDecided) {
		if d.Events != nil {
			for _, l := range combined {
				d.Events.IntakeEvaluation(a.spec.EntryID, e.Runbook, "intake/"+l.Perspective, l.Verdict, l.Code, l.ModelSet, a.spec.Intake.Try)
			}
		}
	}
	if err != nil {
		d.refresh()
		return StatusFailed, "decided"
	}
	switch {
	case ne.State == ledger.Review && ne.Intake.Next.After(d.now()):
		if d.intakeAt == nil {
			d.intakeAt = map[string]time.Duration{}
		}
		d.intakeAt[ne.ID] = awake + ne.Intake.Next.Sub(d.now())
	default:
		delete(d.intakeAt, ne.ID)
	}
	if ne.Terminal() {
		delete(d.index, ne.ID)
	} else {
		d.index[ne.ID] = ne
	}
	d.ledgerEvent(e, ne)
	d.notifyEnd(ne)
	switch {
	case outcome == ledger.OutcomeNoAnswer && a.reason == ReasonAwakeCap:
		// Stopped at its time cap before every answer was in: said in
		// run.end (§15.7; #8). One whose answers were all in by then is
		// what the ledger says it is (pre-release pass 2, #3).
		return StatusFailed, ReasonAwakeCap
	case outcome == ledger.OutcomeNoAnswer:
		return StatusFailed, "evaluator_no_answer"
	}
	return StatusDone, ""
}

// clipProblem bounds a no-answer's reason for the ledger.
func clipProblem(p string) string {
	if r := []rune(p); len(r) > 200 {
		return string(r[:200])
	}
	return p
}

// samePerspectives reports whether the set evaluates with the
// perspectives the spec was given, each on the same set (#16): one added
// or given another set meanwhile is evaluated again.
func (d *RunbookDispatcher) samePerspectives(spec Spec) bool {
	if len(d.set.Intake) != len(spec.Intake.Perspectives) {
		return false
	}
	for i, p := range d.set.Intake {
		q := spec.Intake.Perspectives[i]
		if p.Name != q.Name || p.ModelSet != q.ModelSet || p.Persona != q.Persona {
			return false
		}
	}
	return true
}

// knownCode is a perspective's code as the worker records it: one off the
// perspective's list is unspecified, whatever the child wrote (#15).
func (d *RunbookDispatcher) knownCode(perspective, code string) string {
	switch code {
	case "", intake.CodeNone, intake.CodeLowConfidence, intake.CodeUnspecified:
		return code
	}
	for _, p := range d.set.Intake {
		if p.Name == perspective && slices.Contains(p.Codes, code) {
			return code
		}
	}
	return intake.CodeUnspecified
}

// IntakeWhy says why an entry at review is not evaluated now, "" when
// nothing holds it (for `nagent worker ledger`).
func (d *RunbookDispatcher) IntakeWhy(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.index[id]
	if !ok || d.set == nil {
		return ""
	}
	return d.intakeWhy(e)
}
