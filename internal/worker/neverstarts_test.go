package worker

import (
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/ledger"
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
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if !strings.Contains(notes, "the runbook big's tasks never start: its tokens_per_run (2000) is more than the set's daily_tokens (1000)") ||
		strings.Contains(notes, "label's tasks never start") || countKind(pending(n), NotifyNeverStarts) != 0 {
		t.Fatalf("%s\n%+v", notes, pending(n))
	}
	e := h.queue("big", "")
	h.queue("label", "")
	h.setTokens(950)
	notes = sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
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
	if notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions); strings.Contains(notes, "never start") {
		t.Fatalf("%s", notes)
	}
}

// Only queued tasks are counted, the first by id is named, and each
// runbook is told on its own; a new version of a runbook is told again,
// and so is one set right and then wrong again (design §17.9).
func TestNeverStartsIsToldForEachRunbookAndVersion(t *testing.T) {
	a := rbTask("a", "x")
	a.Head.Budget.TokensPerRun = 2000
	b := rbTask("b", "x")
	b.Head.Budget.TokensPerRun = 3000
	h, f := newFakeHarness(t, 50, a, b)
	n := withNotifier(h)
	// An entry under review is not queued, so it is not counted.
	if _, err := h.d.Ledger.Add(ledger.New{Runbook: "a", RunbookHash: "h-a", MaxAttempts: 1, State: ledger.Review}); err != nil {
		t.Fatal(err)
	}
	e1, e2 := h.queue("a", "1"), h.queue("a", "2")
	h.queue("b", "")
	first, last := e1.ID, e2.ID
	if last < first {
		first, last = last, first
	}
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if !strings.Contains(notes, "the runbook a's tasks never start: its tokens_per_run (2000) is more than the set's daily_tokens (1000)") ||
		!strings.Contains(notes, "a's tasks never start: its tokens_per_run (2000) is more than the set's daily_tokens (1000) — lower its tokens_per_run, or raise daily_tokens (/runbook budget, or [budget] in set.toml); 2 task(s) are queued for it (the first is "+first+")") ||
		!strings.Contains(notes, "the runbook b's tasks never start: its tokens_per_run (3000)") || len(f.started) != 0 {
		t.Fatalf("started %d: %s", len(f.started), notes)
	}
	told := func() (a, b int) {
		for _, x := range pending(n) {
			if x.Kind != NotifyNeverStarts {
				continue
			}
			switch x.Runbook {
			case "a":
				if x.ID != first {
					t.Fatalf("named %s, not the first %s (the last is %s)", x.ID, first, last)
				}
				a++
			case "b":
				b++
			}
		}
		return a, b
	}
	if ta, tb := told(); ta != 1 || tb != 1 {
		t.Fatalf("told a %d, b %d", ta, tb)
	}
	// Each runbook keeps its own record: neither is told again.
	h.step(true, false)
	h.step(true, false)
	if ta, tb := told(); ta != 1 || tb != 1 {
		t.Fatalf("told a %d, b %d on later ticks", ta, tb)
	}
	// Set right (paused, so nothing starts), then wrong again with the
	// same values: told again, though the key is what it was.
	h.set.Decl.Budget.DailyTokens = 5000
	h.d.Reload()
	h.step(true, false)
	if ta, tb := told(); ta != 1 || tb != 1 {
		t.Fatalf("told a %d, b %d while it was right", ta, tb)
	}
	h.set.Decl.Budget.DailyTokens = 1000
	h.d.Reload()
	h.step(true, false)
	if ta, tb := told(); ta != 2 || tb != 2 {
		t.Fatalf("told a %d, b %d after it went wrong again", ta, tb)
	}
	// A new version of a runbook that still never starts: told again,
	// for that runbook alone.
	h.set.Runbooks[0].Hash = "h-a2"
	h.d.Reload()
	h.step(true, false)
	if ta, tb := told(); ta != 3 || tb != 2 {
		t.Fatalf("told a %d, b %d after a changed", ta, tb)
	}
}

// The record outlives a runbook's queued tasks while it still never
// starts, so a task queued later is not told again; and its forgetting
// is saved, so a restart between being set right and set wrong again
// does not bring the old record back (design §17.9).
func TestNeverStartsRecordIsKeptAndForgottenOnDisk(t *testing.T) {
	big := rbTask("big", "x")
	big.Head.Budget.TokensPerRun = 2000
	h, _ := newFakeHarness(t, 50, big)
	n := withNotifier(h)
	e := h.queue("big", "1")
	h.step(true, false)
	if c := countKind(pending(n), NotifyNeverStarts); c != 1 {
		t.Fatalf("told %d times", c)
	}
	// Nothing queued for it for a tick, then a new task: not told again.
	if _, err := h.d.Ledger.Cancel(e.ID); err != nil {
		t.Fatal(err)
	}
	h.d.Refresh()
	h.step(true, false)
	h.queue("big", "2")
	h.step(true, false)
	if c := countKind(pending(n), NotifyNeverStarts); c != 1 {
		t.Fatalf("told %d times after a new task was queued", c)
	}
	// Set right, a restart, then set wrong again: told again.
	h.set.Decl.Budget.DailyTokens = 5000
	h.d.Reload()
	h.step(true, false)
	n = withNotifier(h)
	h.set.Decl.Budget.DailyTokens = 1000
	h.d.Reload()
	h.step(true, false)
	if c := countKind(pending(n), NotifyNeverStarts); c != 2 {
		t.Fatalf("told %d times after a restart and set wrong again", c)
	}
}
