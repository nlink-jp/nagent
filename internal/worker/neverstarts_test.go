package worker

import (
	"strings"
	"testing"
)

func countKind(ns []Notice, kind string) int {
	c := 0
	for _, x := range ns {
		if x.Kind == kind {
			c++
		}
	}
	return c
}

// A task runbook whose tokens_per_run is more than the day's tokens is
// said in the notices, its tasks are not said to wait for the next day,
// and a queued one is notified once for each version of the runbook and
// the day's tokens, across a restart (design §17.9).
func TestATaskThatNeverStartsIsTold(t *testing.T) {
	big := rbTask("big", "x")
	big.Head.Budget.TokensPerRun = 2000
	h, f := newFakeHarness(t, 50, big, rbTask("label", "x"))
	n := withNotifier(h)
	notes := strings.Join(h.d.Step(h.now, h.awake, false, false), "\n")
	if !strings.Contains(notes, "the runbook big's tasks never start: its tokens_per_run (2000) is more than the set's daily_tokens (1000)") ||
		strings.Contains(notes, "label's tasks never start") || countKind(pending(n), NotifyNeverStarts) != 0 {
		t.Fatalf("%s\n%+v", notes, pending(n))
	}
	e := h.queue("big", "")
	h.queue("label", "")
	h.setTokens(950)
	notes = strings.Join(h.d.Step(h.now, h.awake, false, false), "\n")
	if len(f.started) != 0 || !strings.Contains(notes, "1 task(s) are queued for it (the first is "+e.ID+")") ||
		!strings.Contains(notes, "1 queued task(s) wait for the next day") {
		t.Fatalf("started %d: %s", len(f.started), notes)
	}
	got := pending(n)
	if countKind(got, NotifyNeverStarts) != 1 || !hasNotice(got, NotifyNeverStarts, "big") {
		t.Fatalf("%+v", got)
	}
	for _, x := range got {
		if x.Kind == NotifyNeverStarts && x.ID != e.ID {
			t.Fatalf("%+v", x)
		}
	}
	// Told once: not again on the next tick, nor after a restart.
	h.step(false, false)
	n = withNotifier(h)
	h.step(false, false)
	if c := countKind(pending(n), NotifyNeverStarts); c != 1 {
		t.Fatalf("told %d times", c)
	}
	// A new day's tokens that still fall short is told again.
	h.set.Decl.Budget.DailyTokens = 1500
	h.d.Reload()
	h.step(false, false)
	if c := countKind(pending(n), NotifyNeverStarts); c != 2 {
		t.Fatalf("told %d times after daily_tokens changed", c)
	}
	// Raised enough, it is no longer said.
	h.set.Decl.Budget.DailyTokens = 2000
	h.d.Reload()
	if notes := strings.Join(h.d.Step(h.now, h.awake, false, false), "\n"); strings.Contains(notes, "never start") {
		t.Fatalf("%s", notes)
	}
}
