package worker

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
)

// Every end of a run, against what the breaker does with it (design
// §16.3).
func TestBreakerVerdicts(t *testing.T) {
	for _, tc := range []struct {
		outcome, reason string
		denials         int
		missing         bool
		want            string
	}{
		{StatusDone, "", 0, false, "reset"},
		{StatusDone, "", 2, false, "count"},
		{StatusFailed, "reported_failed", 0, false, "count"},
		{StatusFailed, ReasonNoResult, 0, false, "count"},
		{StatusFailed, "exit_3", 0, false, "count"},
		{StatusFailed, ReasonAwakeCap, 0, false, "count"},
		{StatusFailed, "max_turns", 0, false, "count"},
		{StatusFailed, ReasonTokenCap, 0, false, "count"},
		{StatusFailed, ReasonUnmetered, 0, false, "count"},
		{StatusFailed, "start_failed", 0, false, "count"},
		{StatusFailed, "start_failed", 0, true, ""},
		{StatusFailed, ReasonCancelled, 0, false, ""},
		{StatusFailed, ReasonInterrupted, 0, false, ""},
		{StatusFailed, ledger.ReasonWorkerRestarted, 0, false, ""},
		{StatusFailed, ReasonModelSetMissing, 0, false, ""},
		{StatusFailed, ReasonModelSetChanged, 0, false, ""},
		{StatusFailed, ReasonMCPChanged, 0, false, ""},
		{StatusFailed, ReasonDailyTokens, 0, false, ""},
		// child.json can be rewritten: a reason not known counts.
		{StatusFailed, "made_up", 0, false, "count"},
	} {
		if got := breakerVerdict(tc.outcome, tc.reason, tc.denials, tc.missing); got != tc.want {
			t.Errorf("%s %s denials %d missing %v: %q, want %q", tc.outcome, tc.reason, tc.denials, tc.missing, got, tc.want)
		}
	}
}

// Each runbook is counted on its own: a discovery that succeeds between
// a task's failures does not keep the task's count from rising, and
// three in a row hold the worker (J1).
func TestTheBreakerTripsOnARunbookBetweenSuccesses(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbDiscovery("find"), rbTask("label", "x"))
	for i := 0; i < 3; i++ {
		h.queue("label", "")
		h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
		h.step(false, false)
		f.end(t, h, "")           // find: done
		f.end(t, h, StatusFailed) // label: reported_failed
	}
	if !h.d.br.Tripped() || h.d.br.TrippedBy != "label" || h.d.br.Runbooks["label"].Count != 3 {
		t.Fatalf("%+v", h.d.br)
	}
	if tripped, change := h.d.BreakerTick(); !tripped || change != "tripped" {
		t.Fatalf("%v %q", tripped, change)
	}
	if _, change := h.d.BreakerTick(); change != "" {
		t.Fatalf("said twice: %q", change)
	}
	// Held: nothing starts, and it is said.
	h.queue("label", "")
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	started := len(f.started)
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if len(f.started) != started || !strings.Contains(notes, "breaker tripped on label") || strings.Contains(notes, "label: failures in a row") {
		t.Fatalf("started %d: %s", len(f.started)-started, notes)
	}
	if !h.ev.has("breaker label 3 tripped") {
		t.Fatalf("%v", h.ev.lines)
	}
}

// A run that ends done with a denial counts; one without resets its own
// runbook only.
func TestDenialsCountAndSuccessResetsItsOwn(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("a", "x"), rbTask("b", "x"))
	end := func(rb string, denials int) {
		h.queue(rb, "")
		h.step(false, false)
		_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[len(f.started)-1].RunID), ChildInfo{PID: 1, Denials: denials})
		f.end(t, h, StatusDone)
	}
	end("a", 1)
	end("a", 2)
	end("b", 0)
	if c := h.d.br.Runbooks["a"]; c == nil || c.Count != 2 || c.Strikes[1].Denials != 2 || c.Strikes[1].Reason != "denied" {
		t.Fatalf("%+v", h.d.br.Runbooks["a"])
	}
	end("a", 0)
	if c := h.d.br.Runbooks["a"]; c.Count != 0 || len(c.Strikes) != 0 {
		t.Fatalf("not reset: %+v", c)
	}
	if !h.ev.has("breaker a 0 success") {
		t.Fatalf("%v", h.ev.lines)
	}
}

// [breaker] consecutive sets the limit.
func TestTheBreakersLimitIsTheSets(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.set.Decl.Breaker.Consecutive = 1
	h.d.Reload()
	h.queue("label", "")
	h.step(false, false)
	f.end(t, h, StatusFailed)
	if !h.d.br.Tripped() {
		t.Fatal("not tripped at 1")
	}
}

// The breaker survives a restart, and resume's request clears it, once
// (design §16.3, J7).
func TestTheBreakerSurvivesARestartAndResumeClearsIt(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	for i := 0; i < 3; i++ {
		h.queue("label", "")
		h.step(false, false)
		f.end(t, h, StatusFailed)
	}
	again := h.dispatcher(h.d.Ledger)
	again.Init()
	if !again.br.Tripped() || again.br.Runbooks["label"].Count != 3 {
		t.Fatalf("%+v", again.br)
	}
	if tripped, change := again.BreakerTick(); !tripped || change != "tripped" {
		t.Fatalf("%v %q", tripped, change)
	}
	if err := RequestBreakerReset(h.dir, h.now); err != nil {
		t.Fatal(err)
	}
	if tripped, change := again.BreakerTick(); tripped || change != "cleared" {
		t.Fatalf("%v %q", tripped, change)
	}
	if b := ReadBreaker(h.dir); b.Tripped() || len(b.Runbooks) != 0 {
		t.Fatalf("not written cleared: %+v", b)
	}
	if _, err := os.Lstat(filepath.Join(h.dir, breakerResetFile)); err == nil {
		t.Fatal("the request was kept")
	}
	if _, change := again.BreakerTick(); change != "" {
		t.Fatalf("cleared twice: %q", change)
	}
}

// A reset with nothing tripped clears the counts without a change.
func TestAResetWithoutATripSaysNothing(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.step(false, false)
	f.end(t, h, StatusFailed)
	_ = RequestBreakerReset(h.dir, h.now)
	if tripped, change := h.d.BreakerTick(); tripped || change != "" {
		t.Fatalf("%v %q", tripped, change)
	}
	if c := h.d.br.Runbooks["label"]; c != nil && c.Count != 0 {
		t.Fatalf("%+v", c)
	}
}

// A record that cannot be read holds the worker (failing closed), says
// so, and resume clears it.
func TestAnUnreadableBreakerHolds(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	for _, body := range []string{"{", `{"runbooks":{"label":{"count":-1}}}`, `{"runbooks":{"label":null}}`} {
		if err := os.WriteFile(filepath.Join(h.dir, breakerFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if b := ReadBreaker(h.dir); !b.Tripped() || !b.Unreadable {
			t.Fatalf("%s: %+v", body, b)
		}
	}
	h.d.Init()
	if tripped, change := h.d.BreakerTick(); !tripped || change != "tripped" {
		t.Fatalf("%v %q", tripped, change)
	}
	h.queue("label", "")
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if len(f.started) != 0 || !strings.Contains(notes, "could not be read") {
		t.Fatalf("started %d: %s", len(f.started), notes)
	}
	_ = RequestBreakerReset(h.dir, h.now)
	if tripped, change := h.d.BreakerTick(); tripped || change != "cleared" {
		t.Fatalf("%v %q", tripped, change)
	}
}

// Short of a trip, each runbook's count is said.
func TestTheBreakerSaysCountsShortOfATrip(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.step(false, false)
	f.end(t, h, StatusFailed)
	if notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions); !strings.Contains(notes, "label: failures in a row 1/3") {
		t.Fatal(notes)
	}
}

// A start that failed while the binary is being swapped is not counted.
func TestAStartFailedWhileTheBinaryIsMissingIsNotCounted(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.d.SetBinaryMissing(true)
	h.queue("label", "")
	f.failNext = true
	h.step(false, false)
	if c := h.d.br.Runbooks["label"]; c != nil && c.Count != 0 {
		t.Fatalf("%+v", c)
	}
	h.d.SetBinaryMissing(false)
	h.queue("label", "")
	f.failNext = true
	h.step(false, false)
	if c := h.d.br.Runbooks["label"]; c == nil || c.Count != 1 {
		t.Fatalf("%+v", c)
	}
}

// A runbook gone from the set loses its count on reload.
func TestAReloadDropsTheCountsOfRunbooksGone(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"), rbTask("other", "x"))
	h.queue("other", "")
	h.step(false, false)
	f.end(t, h, StatusFailed)
	h.set.Runbooks = h.set.Runbooks[:1]
	h.d.Reload()
	if _, ok := h.d.br.Runbooks["other"]; ok {
		t.Fatalf("%+v", h.d.br)
	}
	if _, ok := ReadBreaker(h.dir).Runbooks["other"]; ok {
		t.Fatal("not written")
	}
}

// brSup is a supervisor whose breaker the test scripts.
type brSup struct {
	fakeSup
	mu      sync.Mutex
	tripped bool
	change  string
	paused  []bool
	missing []bool
}

func (b *brSup) BreakerTick() (bool, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.change
	b.change = ""
	return b.tripped, c
}

func (b *brSup) SetBinaryMissing(m bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.missing = append(b.missing, m)
}

func (b *brSup) Step(_ time.Time, _ time.Duration, paused, _ bool) StepView {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.paused = append(b.paused, paused)
	return StepView{}
}

func (b *brSup) set(tripped bool, change string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tripped, b.change, b.paused = tripped, change, nil
}

func (b *brSup) lastPaused() (bool, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.paused) == 0 {
		return false, false
	}
	return b.paused[len(b.paused)-1], true
}

// The runner holds a tripped worker as paused without writing desired,
// and records the trip and its clearing (design §16.3, J7).
func TestTheRunnerHoldsATrippedWorker(t *testing.T) {
	dir := t.TempDir()
	_ = WriteDesired(dir, Running, time.Now())
	sup := &brSup{}
	ev := &recEvents{}
	r := &Runner{Dir: dir, Dispatch: sup, Events: ev}
	runFor(t, r, func(_ chan<- time.Time, _ chan<- os.Signal) {
		sup.set(true, "tripped")
		waitFor(t, func() bool { p, ok := sup.lastPaused(); return ok && p })
		if d := ReadDesired(dir); d.State != Running {
			t.Errorf("desired written: %+v", d)
		}
		sup.set(false, "cleared")
		waitFor(t, func() bool { p, ok := sup.lastPaused(); return ok && !p })
		_ = WriteDesired(dir, Stopped, time.Now())
	})
	got := strings.Join(ev.states, " ")
	if !strings.Contains(got, "running>paused:breaker") || !strings.Contains(got, "paused>running:resume") {
		t.Fatalf("%v", ev.states)
	}
	sup.mu.Lock()
	defer sup.mu.Unlock()
	if len(sup.missing) == 0 {
		t.Fatal("the binary's state was not handed on")
	}
}

// The runner hands on that its binary is missing (design §10.9).
func TestTheRunnerSaysTheBinaryIsMissing(t *testing.T) {
	dir := t.TempDir()
	_ = WriteDesired(dir, Running, time.Now())
	sup := &brSup{}
	r := &Runner{Dir: dir, Dispatch: sup, Binary: filepath.Join(dir, "gone")}
	runFor(t, r, func(_ chan<- time.Time, _ chan<- os.Signal) {
		waitFor(t, func() bool {
			sup.mu.Lock()
			defer sup.mu.Unlock()
			for _, m := range sup.missing {
				if m {
					return true
				}
			}
			return false
		})
		_ = WriteDesired(dir, Stopped, time.Now())
	})
}

// The run whose end trips the breaker is the last to start: the same
// tick starts nothing more, neither a queued task nor an evaluation
// (pre-release pass 1, K1).
func TestNothingStartsOnTheTickTheBreakerTrips(t *testing.T) {
	h, f := intakeHarness(t)
	for i := 0; i < 5; i++ {
		h.queue("label", "")
	}
	h.step(false, false)
	f.end(t, h, StatusFailed)
	f.end(t, h, StatusFailed)
	// An entry that waits for its evaluation when the third ends.
	h.found("find")
	f.end(t, h, StatusFailed)
	if !h.d.br.Tripped() {
		t.Fatalf("not tripped: %+v", h.d.br)
	}
	if len(f.started) != 3 {
		for _, s := range f.started[3:] {
			t.Errorf("started on the tick it tripped: %s %s", s.Kind, s.Runbook)
		}
		t.FailNow()
	}
	h.step(false, false)
	if len(f.started) != 3 {
		t.Fatal("started while tripped")
	}
}

// A worker that starts with the breaker tripped says so at once (K9).
func TestARestartHeldByTheBreakerSaysSo(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.set.Decl.Breaker.Consecutive = 1
	h.d.Reload()
	h.queue("label", "")
	h.step(false, false)
	f.end(t, h, StatusFailed)
	again := h.dispatcher(h.d.Ledger)
	again.Init()
	if tripped, change := again.BreakerTick(); !tripped || change != "tripped" {
		t.Fatalf("%v %q", tripped, change)
	}
}

// A restart held by the breaker, with resume asked while the worker was
// down, starts running and never says it held (pre-release pass 2, L4).
func TestARestartClearedBeforeItSaidSoSaysNothing(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.set.Decl.Breaker.Consecutive = 1
	h.d.Reload()
	h.queue("label", "")
	h.step(false, false)
	f.end(t, h, StatusFailed)
	if err := RequestBreakerReset(h.dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	again := h.dispatcher(h.d.Ledger)
	again.Init()
	if tripped, change := again.BreakerTick(); tripped || change != "" {
		t.Fatalf("%v %q", tripped, change)
	}
	if ReadBreaker(h.dir).Tripped() {
		t.Fatal("still tripped")
	}
}

// The notifier is loaded and started by Init, under the worker's lock
// (K7).
func TestInitStartsTheNotifier(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	n := &Notifier{Dir: h.dir}
	_ = os.WriteFile(filepath.Join(h.dir, notifyFile), []byte(`{"not_sent":4}`), 0o600)
	d := h.dispatcher(h.d.Ledger)
	d.Notifier = n
	d.Init()
	defer n.Stop()
	n.mu.Lock()
	started, notSent := n.done != nil, n.st.NotSent
	n.mu.Unlock()
	if !started || notSent != 4 {
		t.Fatalf("started %v, not sent %d", started, notSent)
	}
}
