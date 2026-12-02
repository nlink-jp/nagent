package worker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
)

const marker = "INJECTED-MARKER"

func withNotifier(h *harness) *Notifier {
	n := &Notifier{Dir: h.dir, Now: func() time.Time { return h.now }}
	n.Load()
	h.d.Notifier = n
	return n
}

func pending(n *Notifier) []Notice {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]Notice(nil), n.st.Pending...)
}

func pendingJSON(t *testing.T, n *Notifier) string {
	t.Helper()
	b, err := json.Marshal(pending(n))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func hasNotice(ns []Notice, kind, extra string) bool {
	for _, x := range ns {
		if x.Kind == kind && (extra == "" || x.Budget == extra || x.Reason == extra || x.Runbook == extra) {
			return true
		}
	}
	return false
}

// A trip, a task failed with its tries used up, and the day's limits
// reached are told; a limit once a day (design §16.4, Q16-4).
func TestTheWorkerTellsWhatItStopped(t *testing.T) {
	h, f := newFakeHarness(t, 1, rbTask("label", "x"))
	h.set.Decl.Breaker.Consecutive = 1
	h.d.Reload()
	n := withNotifier(h)
	e := h.queue("label", "")
	h.step(false, false)
	f.end(t, h, StatusFailed)
	got := pending(n)
	if !hasNotice(got, NotifyBreaker, "label") || !hasNotice(got, NotifyFailed, "reported_failed") {
		t.Fatalf("%+v", got)
	}
	for _, x := range got {
		if x.Kind == NotifyFailed && x.ID != e.ID {
			t.Fatalf("%+v", x)
		}
	}
	// Runs: the day's one run is used.
	_ = RequestBreakerReset(h.dir, h.now)
	h.d.BreakerTick()
	h.queue("label", "")
	h.step(false, false)
	h.step(false, false)
	if !hasNotice(pending(n), NotifyBudget, "runs") {
		t.Fatalf("%+v", pending(n))
	}
	before := len(pending(n))
	h.step(false, false)
	if len(pending(n)) != before {
		t.Fatal("a budget told twice in a day")
	}
}

// The day's tokens reached, or their count unreadable, is told.
func TestTheWorkerTellsTheTokensUsed(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	n := withNotifier(h)
	h.setTokens(1000)
	h.step(false, false)
	if !hasNotice(pending(n), NotifyBudget, "tokens") {
		t.Fatalf("%+v", pending(n))
	}
	h2, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	n2 := withNotifier(h2)
	_ = os.WriteFile(filepath.Join(h2.dir, tokensTodayFile), []byte("{"), 0o600)
	h2.step(false, false)
	_ = os.WriteFile(filepath.Join(h2.dir, runsTodayFile), []byte("{"), 0o600)
	h2.now = h2.now.Add(24 * time.Hour)
	h2.step(false, false)
	if !hasNotice(pending(n2), NotifyBudget, "tokens") || !hasNotice(pending(n2), NotifyBudget, "runs") {
		t.Fatalf("%+v", pending(n2))
	}
}

// A rejection at intake, and one for want of answers, are told; so is
// the day's evaluations used up.
func TestTheWorkerTellsTheRejectionsAtIntake(t *testing.T) {
	h, f := intakeHarness(t)
	n := withNotifier(h)
	h.found("find")
	h.step(false, false)
	f.answer(t, h, all("rejected")...)
	if !hasNotice(pending(n), NotifyIntakeRejected, "") {
		t.Fatalf("%+v", pending(n))
	}
	e := h.found("find")
	for i := 0; i < 3; i++ {
		h.awake += time.Hour
		h.step(false, false)
		f.answer(t, h, all("none")...)
	}
	if got := h.entry(e.ID); got.LastReason != ledger.ReasonEvaluatorUnavailable || !hasNotice(pending(n), NotifyEvaluatorUnavailable, "") {
		t.Fatalf("%+v %+v", got, pending(n))
	}
	h.set.Decl.Budget.DailyIntake = 1
	h.d.Reload()
	h.found("find")
	h.step(false, false)
	if !hasNotice(pending(n), NotifyBudget, "intake") {
		t.Fatalf("%+v", pending(n))
	}
	_ = os.WriteFile(filepath.Join(h.dir, intakeTodayFile), []byte("{"), 0o600)
	h.now = h.now.Add(24 * time.Hour)
	h.step(false, false)
	count := 0
	for _, x := range pending(n) {
		if x.Kind == NotifyBudget && x.Budget == "intake" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("an unreadable count of evaluations was not told: %d", count)
	}
}

// No text the worker took in, nor a value whatever can write the state
// directory put there, reaches a notice (J10, J12).
func TestNoInjectedTextReachesANotice(t *testing.T) {
	h, f := intakeHarness(t)
	h.set.Decl.Breaker.Consecutive = 1
	h.d.Reload()
	n := withNotifier(h)
	// A task with the marker in its title and body that fails, its run
	// saying it stopped for the marker.
	e, err := h.d.Ledger.Add(ledger.New{Runbook: "label", Title: marker, Body: marker, Key: "k1", Source: marker,
		RunbookHash: "h-label", MaxAttempts: 1, State: ledger.Review})
	if err != nil {
		t.Fatal(err)
	}
	if e, err = h.d.Ledger.Decide(e.ID, ledger.Decision{Name: "operator", Approved: true}, "h-label"); err != nil {
		t.Fatal(err)
	}
	h.d.Refresh()
	h.step(false, false)
	spec := f.started[len(f.started)-1]
	if spec.EntryID != e.ID {
		t.Fatalf("%+v", spec)
	}
	_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), spec.RunID), ChildInfo{PID: 1, Stopped: marker})
	f.end(t, h, "")
	// An evaluator's reason with the marker.
	_ = RequestBreakerReset(h.dir, h.now)
	h.d.BreakerTick()
	h.found("find")
	h.step(false, false)
	ev := f.started[len(f.started)-1]
	runDir := filepath.Join(RunsDir(h.dir), ev.RunID)
	for _, p := range ev.Intake.Perspectives {
		_ = AppendIntake(runDir, IntakeLine{RunID: ev.RunID, EntryID: ev.EntryID, Perspective: p.Name, Verdict: "rejected", Code: "instruction", Reason: marker, Problem: marker})
	}
	f.end(t, h, "")
	// A runbook and an id not shaped as one.
	h.d.notify(Notice{Kind: NotifyFailed, Runbook: marker, ID: marker, Reason: marker})
	got := pendingJSON(t, n)
	if strings.Contains(got, marker) {
		t.Fatalf("the marker reached a notice: %s", got)
	}
	if !strings.Contains(got, Unspecified) || !hasNotice(pending(n), NotifyIntakeRejected, "") || !hasNotice(pending(n), NotifyFailed, Unspecified) {
		t.Fatalf("%s", got)
	}
	raw, _ := os.ReadFile(filepath.Join(h.dir, notifyFile))
	if strings.Contains(string(raw), marker) {
		t.Fatal("the marker reached notify.json")
	}
	// Nor the breaker's record, nor any event (K5).
	if raw, _ := os.ReadFile(filepath.Join(h.dir, breakerFile)); strings.Contains(string(raw), marker) {
		t.Fatalf("the marker reached breaker.json: %s", raw)
	}
	for _, l := range h.ev.lines {
		if strings.Contains(l, marker) {
			t.Fatalf("the marker reached an event: %s", l)
		}
	}
	if e := h.entry(e.ID); strings.Contains(e.LastReason, marker) {
		t.Fatalf("the marker reached the ledger: %+v", e)
	}
}

// The tick sends what a window held once its hour is up.
func TestTheTickSendsWhatWasHeld(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	n := withNotifier(h)
	h.d.notify(Notice{Kind: NotifyFailed, ID: "20261130T100000Z-00000001"})
	h.d.notify(Notice{Kind: NotifyFailed, ID: "20261130T100000Z-00000002"})
	if len(pending(n)) != 1 {
		t.Fatalf("%+v", pending(n))
	}
	h.now = h.now.Add(time.Hour)
	h.step(false, false)
	if got := pending(n); len(got) != 2 || got[1].Count != 1 {
		t.Fatalf("%+v", got)
	}
}
