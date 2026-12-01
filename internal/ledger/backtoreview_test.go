package ledger

import (
	"errors"
	"testing"
)

// A run that did not start the work because its model set changed or is
// gone sends its entry back to review without counting the attempt, and
// drops the approval (design §14.6, decision Q14-4).
func TestBackToReview(t *testing.T) {
	s, _ := newStore(t)
	e, _ := s.Add(New{Runbook: "label", Key: "k", Body: "b", RunbookHash: "h1", MaxAttempts: 1, State: Review})
	e, _ = s.Decide(e.ID, Decision{Name: "operator", Approved: true}, "h1")
	e, err := s.Start(e.ID, "r1")
	if err != nil || e.Attempts != 1 {
		t.Fatalf("%+v %v", e, err)
	}
	e, err = s.BackToReview(e.ID, ReasonModelSetChanged)
	if err != nil || e.State != Review || e.Attempts != 0 || e.ApprovedHash != "" || e.LastReason != ReasonModelSetChanged || e.Terminal() {
		t.Fatalf("%+v %v", e, err)
	}
	if h := e.History[len(e.History)-1]; h.From != Running || h.To != Review || h.Reason != ReasonModelSetChanged {
		t.Fatalf("%+v", h)
	}
	if len(e.Runs) != 1 {
		t.Fatalf("the run was forgotten: %v", e.Runs)
	}
	if _, err := s.BackToReview(e.ID, ReasonModelSetChanged); !errors.Is(err, ErrState) {
		t.Fatalf("an entry not running went back: %v", err)
	}

	// A cancel asked for wins.
	c := add(t, s, Queued, 3)
	_, _ = s.Start(c.ID, "r2")
	_, _ = s.Cancel(c.ID)
	if c, err = s.BackToReview(c.ID, ReasonModelSetMissing); err != nil || c.State != Stopped {
		t.Fatalf("%+v %v", c, err)
	}
	// A timed entry goes back too, its attempt not counted.
	tm := add(t, s, Queued, 1)
	_, _ = s.Start(tm.ID, "r3")
	if tm, err = s.BackToReview(tm.ID, ReasonModelSetMissing); err != nil || tm.State != Review || tm.Attempts != 0 {
		t.Fatalf("%+v %v", tm, err)
	}
}
