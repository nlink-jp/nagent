package ledger

import (
	"errors"
	"testing"
	"time"
)

// evaluate begins an evaluation of id and records its result.
func evaluate(t *testing.T, s *Store, id string, r IntakeResult) (Entry, error) {
	t.Helper()
	r.RunID = "run-" + id
	if _, err := s.BeginEvaluation(id, r.RunID); err != nil {
		return Entry{}, err
	}
	return s.Evaluated(id, r)
}

func lines(verdicts ...string) []Decision {
	var out []Decision
	for i, v := range verdicts {
		out = append(out, Decision{Name: "intake/p" + string(rune('a'+i)), Verdict: v, Code: "none", Try: 1, RunID: "r"})
	}
	return out
}

// An evaluation's outcome moves the entry, its lines recorded (design
// §15.2, §15.6).
func TestEvaluated(t *testing.T) {
	s, c := newStore(t)
	// Approved: to the queue, approved by intake, bound to the hash.
	e := add(t, s, Review, 1)
	got, err := evaluate(t, s, e.ID, IntakeResult{Outcome: OutcomeApproved, Lines: lines("approved", "approved"), Hash: "h2"})
	if err != nil || got.State != Queued || got.ApprovedBy != ApprovedByIntake || got.ApprovedHash != "h2" || got.LastReason != ReasonIntakeApproved {
		t.Fatalf("%v %+v", err, got)
	}
	if ev, _ := s.Evaluations(e.ID); len(ev) != 2 || ev[0].Verdict != "approved" || ev[0].At.IsZero() {
		t.Fatalf("%+v", ev)
	}
	// Approved with the operator's review: stays, passed.
	e = add(t, s, Review, 1)
	got, err = evaluate(t, s, e.ID, IntakeResult{Outcome: OutcomeApproved, Hash: "h2", OperatorReview: true})
	if err != nil || got.State != Review || !got.Intake.Passed || got.ApprovedBy != "" {
		t.Fatalf("%v %+v", err, got)
	}
	// The operator approves it then.
	if got, err = s.Decide(e.ID, Decision{Name: "operator", Approved: true}, "h2"); err != nil || got.ApprovedBy != ApprovedByOperator {
		t.Fatalf("%v %+v", err, got)
	}
	// Rejected.
	e = add(t, s, Review, 1)
	if got, err = evaluate(t, s, e.ID, IntakeResult{Outcome: OutcomeRejected, Lines: lines("approved", "rejected")}); err != nil || got.State != Rejected || got.LastReason != ReasonIntakeRejected {
		t.Fatalf("%v %+v", err, got)
	}
	// No answer: tried again after 5, then 30 minutes; the third is a
	// rejection.
	e = add(t, s, Review, 1)
	got, _ = evaluate(t, s, e.ID, IntakeResult{Outcome: OutcomeNoAnswer})
	if got.State != Review || got.Intake.Tries != 1 || !got.Intake.Next.Equal(c.t.Add(5*time.Minute)) {
		t.Fatalf("%+v", got)
	}
	got, _ = evaluate(t, s, e.ID, IntakeResult{Outcome: OutcomeNoAnswer})
	if got.State != Review || got.Intake.Tries != 2 || !got.Intake.Next.Equal(c.t.Add(30*time.Minute)) {
		t.Fatalf("%+v", got)
	}
	got, _ = evaluate(t, s, e.ID, IntakeResult{Outcome: OutcomeNoAnswer})
	if got.State != Rejected || got.LastReason != ReasonEvaluatorUnavailable {
		t.Fatalf("%+v", got)
	}
}

// An entry the operator decided while it was evaluated keeps the
// operator's decision; the lines are still recorded (design §15.5).
func TestEvaluatedAfterTheOperator(t *testing.T) {
	s, _ := newStore(t)
	e := add(t, s, Review, 1)
	if _, err := s.BeginEvaluation(e.ID, "r1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(e.ID, Decision{Name: "operator", Approved: true}, "h1"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Evaluated(e.ID, IntakeResult{RunID: "r1", Outcome: OutcomeRejected, Lines: lines("rejected")})
	if !errors.Is(err, ErrDecided) || got.State != Queued || got.ApprovedBy != ApprovedByOperator {
		t.Fatalf("%v %+v", err, got)
	}
	if ev, _ := s.Evaluations(e.ID); len(ev) != 2 {
		t.Fatalf("%+v", ev)
	}
	// Cancelled while evaluated: it stays stopped.
	c := add(t, s, Review, 1)
	if _, err := s.BeginEvaluation(c.ID, "r2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cancel(c.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Evaluated(c.ID, IntakeResult{RunID: "r2", Outcome: OutcomeRejected}); !errors.Is(err, ErrDecided) || got.State != Stopped {
		t.Fatalf("%v %+v", err, got)
	}
}

// Back to review is a new review: the approval and the evaluation start
// over (design §15.2).
func TestBackToReviewClearsTheApproval(t *testing.T) {
	s, _ := newStore(t)
	e := add(t, s, Review, 2)
	if _, err := evaluate(t, s, e.ID, IntakeResult{Outcome: OutcomeApproved, Hash: "h1"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Move(e.ID, []string{Queued}, Review, ReasonRunbookChanged, nil)
	if err != nil || got.ApprovedBy != "" || got.ApprovedHash != "" || got.Intake != (IntakeState{}) {
		t.Fatalf("%v %+v", err, got)
	}
	// It can be evaluated again.
	if got, err = evaluate(t, s, e.ID, IntakeResult{Outcome: OutcomeApproved, Hash: "h3"}); err != nil || got.State != Queued || got.ApprovedHash != "h3" {
		t.Fatalf("%v %+v", err, got)
	}
}

// Only the evaluators' rejection is overturned, into the queue, within
// the cap (design §15.5, I6).
func TestOverrule(t *testing.T) {
	s, _ := newStore(t)
	byIntake := add(t, s, Review, 1)
	if _, err := evaluate(t, s, byIntake.ID, IntakeResult{Outcome: OutcomeRejected}); err != nil {
		t.Fatal(err)
	}
	unavailable := add(t, s, Review, 1)
	for i := 0; i < MaxIntakeTries; i++ {
		if _, err := evaluate(t, s, unavailable.ID, IntakeResult{Outcome: OutcomeNoAnswer}); err != nil {
			t.Fatal(err)
		}
	}
	byOperator := add(t, s, Review, 1)
	if _, err := s.Decide(byOperator.ID, Decision{Name: "operator"}, ""); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Overrule(byOperator.ID, Decision{Name: "operator", Approved: true}, "h1"); !errors.Is(err, ErrState) || got.State != Rejected {
		t.Fatalf("the operator's rejection was overturned: %v %+v", err, got)
	}
	queued := add(t, s, Queued, 1)
	if _, err := s.Overrule(queued.ID, Decision{Name: "operator", Approved: true}, "h1"); !errors.Is(err, ErrState) {
		t.Fatalf("%v", err)
	}
	for _, id := range []string{byIntake.ID, unavailable.ID} {
		got, err := s.Overrule(id, Decision{Name: "operator", Approved: true, Reason: "a false positive"}, "h9")
		if err != nil || got.State != Queued || got.ApprovedBy != ApprovedByOperator || got.ApprovedHash != "h9" || got.LastReason != ReasonOverruled || !got.Finished.IsZero() {
			t.Fatalf("%v %+v", err, got)
		}
	}
	// The cap counts it as unfinished.
	defer func(n int) { unfinishedCap = n }(unfinishedCap)
	again := add(t, s, Review, 1)
	if _, err := evaluate(t, s, again.ID, IntakeResult{Outcome: OutcomeRejected}); err != nil {
		t.Fatal(err)
	}
	list, _, _ := s.List()
	n := 0
	for _, e := range list {
		if !e.Terminal() {
			n++
		}
	}
	unfinishedCap = n
	if _, err := s.Overrule(again.ID, Decision{Name: "operator", Approved: true}, "h1"); !errors.Is(err, ErrFull) {
		t.Fatalf("%v", err)
	}
}

// An evaluation that passed under the operator's review is cleared to be
// evaluated again (design §15.5, Q15-7).
func TestReevaluate(t *testing.T) {
	s, _ := newStore(t)
	e := add(t, s, Review, 1)
	if _, err := s.Reevaluate(e.ID); !errors.Is(err, ErrState) {
		t.Fatalf("%v", err)
	}
	if _, err := evaluate(t, s, e.ID, IntakeResult{Outcome: OutcomeApproved, OperatorReview: true}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Reevaluate(e.ID); err != nil || got.Intake.Passed || got.State != Review {
		t.Fatalf("%v %+v", err, got)
	}
}

// The discovery runbook is kept on the entry (design §15.2, I5).
func TestAddKeepsTheDiscovery(t *testing.T) {
	s, _ := newStore(t)
	e, err := s.Add(New{Runbook: "label", Body: "x", State: Review, Discovery: "find", DiscoveryHash: "hd"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(e.ID); got.Discovery != "find" || got.DiscoveryHash != "hd" {
		t.Fatalf("%+v", got)
	}
}

// A result is taken only for the review its evaluation began in: one
// that arrives after the entry left review and came back, or with
// another run, moves nothing (commit security review of 7925d93).
func TestEvaluatedOnlyForItsReview(t *testing.T) {
	s, _ := newStore(t)
	e := add(t, s, Review, 2)
	if _, err := s.BeginEvaluation(e.ID, "old"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(e.ID, Decision{Name: "operator", Approved: true}, "h1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(e.ID, []string{Queued}, Review, ReasonRunbookChanged, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Evaluated(e.ID, IntakeResult{RunID: "old", Outcome: OutcomeApproved, Hash: "h1"}); !errors.Is(err, ErrDecided) || got.State != Review {
		t.Fatalf("a stale result moved it: %v %+v", err, got)
	}
	if _, err := s.BeginEvaluation(e.ID, "new"); err != nil {
		t.Fatal(err)
	}
	for _, run := range []string{"", "other"} {
		if got, err := s.Evaluated(e.ID, IntakeResult{RunID: run, Outcome: OutcomeApproved, Hash: "h2"}); !errors.Is(err, ErrDecided) || got.State != Review {
			t.Fatalf("%q: %v %+v", run, err, got)
		}
	}
	if got, err := s.Evaluated(e.ID, IntakeResult{RunID: "new", Outcome: OutcomeApproved, Hash: "h2"}); err != nil || got.State != Queued || got.Intake.RunID != "" {
		t.Fatalf("%v %+v", err, got)
	}
	// A result for an entry no evaluation began on moves nothing.
	fresh := add(t, s, Review, 1)
	if got, err := s.Evaluated(fresh.ID, IntakeResult{Outcome: OutcomeApproved, Hash: "h2"}); !errors.Is(err, ErrDecided) || got.State != Review {
		t.Fatalf("%v %+v", err, got)
	}
	// BeginEvaluation refuses an entry not at review.
	if _, err := s.BeginEvaluation(e.ID, "late"); !errors.Is(err, ErrState) {
		t.Fatalf("%v", err)
	}
}
