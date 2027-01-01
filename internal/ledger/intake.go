package ledger

import (
	"errors"
	"fmt"
	"time"
)

// Reason codes of the evaluation at intake (design §15.7).
const (
	ReasonIntakeApproved       = "intake_approved"
	ReasonIntakeRejected       = "intake_rejected"
	ReasonEvaluatorUnavailable = "evaluator_unavailable"
	ReasonOverruled            = "overruled"
)

// Who approved an entry (design §15.7, I19).
const (
	ApprovedByOperator = "operator"
	ApprovedByIntake   = "intake"
)

// MaxIntakeTries is how many evaluations without every answer in an entry
// gets before it is rejected evaluator_unavailable (design §15.6, Q15-4).
const MaxIntakeTries = 3

// IntakeRetry is the wait before the n-th retry (n from 1): 5 minutes,
// then 30 (values inferred; design §15.6).
func IntakeRetry(n int) time.Duration {
	if n <= 1 {
		return 5 * time.Minute
	}
	return 30 * time.Minute
}

// IntakeState is where an entry's evaluation stands.
type IntakeState struct {
	// Tries counts the evaluations that ended without every answer in.
	Tries int `json:"tries,omitempty"`
	// Next is the earliest the next evaluation may start, as wall-clock
	// time; the worker counts the wait again in awake time while it runs
	// (design §15.6, I11).
	Next time.Time `json:"next,omitempty"`
	// Passed is every evaluator approving an entry that waits for the
	// operator's review (design §15.5).
	Passed bool `json:"passed,omitempty"`
	// RunID is the evaluation under way, set when it begins: a result is
	// taken only for the review it began in. Moving to review clears it,
	// so a result that arrives after the entry left review and came back
	// moves nothing (commit security review of 7925d93).
	RunID string `json:"run_id,omitempty"`
}

// Outcome is an evaluation's result, as the worker combines it.
type Outcome int

const (
	// OutcomeApproved: every perspective approved.
	OutcomeApproved Outcome = iota
	// OutcomeRejected: one rejected.
	OutcomeRejected
	// OutcomeNoAnswer: none rejected, and one did not answer.
	OutcomeNoAnswer
)

// IntakeResult is what Evaluated needs.
type IntakeResult struct {
	// RunID is the evaluation's, as BeginEvaluation recorded it.
	RunID   string
	Outcome Outcome
	// Lines are the evaluation record's lines, one per perspective.
	Lines []Decision
	// Hash is the taking runbook's fingerprint, checked by the caller
	// right before (design §15.2).
	Hash string
	// OperatorReview keeps an approved entry at review for the operator.
	OperatorReview bool
}

// ErrDecided is returned by Evaluated when the entry left review while
// it was evaluated (the operator approved or cancelled it): the lines are
// recorded and nothing moves (design §15.5).
var ErrDecided = errors.New("the entry was decided while it was evaluated")

// BeginEvaluation records that an evaluation runs for a review entry
// (design §15.2): its result is taken only while this review stands.
func (s *Store) BeginEvaluation(id, runID string) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	e, err := s.read(id)
	if err != nil {
		return Entry{}, err
	}
	if e.State != Review || e.ApprovedBy != "" {
		return e, fmt.Errorf("%w: %s is %s", ErrState, id, e.State)
	}
	e.Intake.RunID = runID
	return e, s.write(e)
}

// Evaluated records an evaluation and moves the entry by its outcome,
// under one lock (design §15.2, §15.6). A result whose run is not the
// one BeginEvaluation recorded for this review is recorded and moves
// nothing (ErrDecided).
func (s *Store) Evaluated(id string, r IntakeResult) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	e, err := s.read(id)
	if err != nil {
		return Entry{}, err
	}
	now := s.now()
	for _, d := range r.Lines {
		d.At = now
		if err := s.appendEval(id, d); err != nil {
			return e, err
		}
	}
	if len(r.Lines) > 0 {
		e.Eval = "eval.jsonl"
	}
	if e.State != Review || e.ApprovedBy != "" || r.RunID == "" || e.Intake.RunID != r.RunID {
		if len(r.Lines) > 0 {
			if err := s.write(e); err != nil {
				return e, err
			}
		}
		return e, ErrDecided
	}
	e.Intake.RunID = ""
	switch r.Outcome {
	case OutcomeApproved:
		if r.OperatorReview {
			e.Intake.Passed, e.Intake.Next = true, time.Time{}
			break
		}
		e.ApprovedHash, e.ApprovedBy = r.Hash, ApprovedByIntake
		e.Intake.Next = time.Time{}
		s.transition(&e, Queued, ReasonIntakeApproved)
	case OutcomeRejected:
		s.transition(&e, Rejected, ReasonIntakeRejected)
	case OutcomeNoAnswer:
		e.Intake.Tries++
		if e.Intake.Tries >= MaxIntakeTries {
			s.transition(&e, Rejected, ReasonEvaluatorUnavailable)
			break
		}
		e.Intake.Next = now.Add(IntakeRetry(e.Intake.Tries))
	}
	return e, s.write(e)
}

// Reevaluate clears an evaluation that passed while the operator's review
// was on, so that it is evaluated again once the review is off (design
// §15.5, Q15-7).
func (s *Store) Reevaluate(id string) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	e, err := s.read(id)
	if err != nil {
		return Entry{}, err
	}
	if e.State != Review || !e.Intake.Passed {
		return e, fmt.Errorf("%w: %s did not pass an evaluation", ErrState, id)
	}
	e.Intake = IntakeState{}
	return e, s.write(e)
}

// Overrule moves an entry the evaluators rejected to the queue: the
// operator's way to overturn a false positive (design §15.5, I6, I20).
// An entry the operator rejected is refused.
func (s *Store) Overrule(id string, d Decision, hash string) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	all, err := s.list()
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	found, unfinished := false, 0
	for _, x := range all {
		if !x.Terminal() {
			unfinished++
		}
		if x.ID == id {
			e, found = x, true
		}
	}
	if !found {
		if e, err = s.read(id); err != nil {
			return Entry{}, err
		}
	}
	if e.State != Rejected || (e.LastReason != ReasonIntakeRejected && e.LastReason != ReasonEvaluatorUnavailable) {
		return e, fmt.Errorf("%w: %s was not rejected by the evaluators", ErrState, id)
	}
	if unfinished >= unfinishedCap {
		return e, ErrFull
	}
	d.At = s.now()
	if err := s.appendEval(id, d); err != nil {
		return e, err
	}
	e.Eval = "eval.jsonl"
	e.ApprovedHash, e.ApprovedBy = hash, ApprovedByOperator
	e.Finished = time.Time{}
	s.transition(&e, Queued, ReasonOverruled)
	return e, s.write(e)
}
