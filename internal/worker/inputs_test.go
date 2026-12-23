package worker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
)

func boolPtr(b bool) *bool { return &b }

// withInputs declares issue (an integer, required) and note (a text,
// optional) on a runbook.
func withInputs(rb runbook.Runbook) runbook.Runbook {
	rb.Head.Trigger.Input = []runbook.Input{
		{Name: "issue", Type: runbook.InputInteger, Description: "the issue's number"},
		{Name: "note", Type: runbook.InputText, Description: "what was said", MaxBytes: 4096, Required: boolPtr(false)},
	}
	return rb
}

// optional makes every input of a runbook optional.
func optional(rb runbook.Runbook) runbook.Runbook {
	for i := range rb.Head.Trigger.Input {
		rb.Head.Trigger.Input[i].Required = boolPtr(false)
	}
	return rb
}

func issue(n int) map[string]string { return map[string]string{"issue": fmt.Sprint(n)} }

// callWith writes a call with inputs, as a caller that checks nothing.
func (h *harness) callWith(rb string, in map[string]string) string {
	h.t.Helper()
	id, err := NewCallID()
	if err != nil {
		h.t.Fatal(err)
	}
	if err := WriteCall(h.dir, id, Call{Runbook: rb, At: h.now, Inputs: in}); err != nil {
		h.t.Fatal(err)
	}
	// The next one is later: calls of one instant are in no known order.
	h.now = h.now.Add(time.Microsecond)
	return id
}

// tick is one look of a worker that runs: the calls, then a step.
func (h *harness) tick() {
	h.take(false, false, false)
	h.step(false, false)
}

// restart is a worker that died and one that starts after it.
func (h *harness) restart() {
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	h.d.Cleanup()
}

// issues are the issue numbers the started children were given.
func issues(f *fakeLaunch) string {
	var out []string
	for _, s := range f.started {
		v := "-"
		for _, in := range s.Inputs {
			if in.Name == "issue" && in.Given {
				v = in.Value
			}
		}
		out = append(out, v)
	}
	return strings.Join(out, " ")
}

func (h *harness) wantIssues(f *fakeLaunch, want string) {
	h.t.Helper()
	if got := issues(f); got != want {
		h.t.Fatalf("started with %q, want %q", got, want)
	}
}

func taken(h *harness, id string) bool {
	_, err := os.Lstat(filepath.Join(CallsDir(h.dir), id+".taken"))
	return err == nil
}

// useUp spends the day's runs.
func (h *harness) useUp() {
	_ = writeDayCount(filepath.Join(h.dir, runsTodayFile), "runs", dayCount{Day: h.now.Format("2006-01-02"), N: 50})
}

// breakCalls makes the calls' directory one nothing can be written in,
// and returns what mends it.
func (h *harness) breakCalls() func() {
	h.t.Helper()
	if err := os.Chmod(CallsDir(h.dir), 0o500); err != nil {
		h.t.Fatal(err)
	}
	mend := func() { _ = os.Chmod(CallsDir(h.dir), 0o700) }
	h.t.Cleanup(mend)
	return mend
}

// The worker holds a call to the declaration itself, whatever wrote it
// (design §29.4, §29.6): nothing starts, and the answer names no value.
func TestTheWorkerJudgesTheInputs(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		in           map[string]string
	}{
		{"undeclared", runbook.InputUndeclared, map[string]string{"issue": "1", "secretname": "x"}},
		{"missing", runbook.InputMissing, nil},
		{"not a number", runbook.InputInvalid, map[string]string{"issue": "secretvalue"}},
		{"too large", runbook.InputTooLarge, map[string]string{"issue": "1", "note": strings.Repeat("secretvalue", 1000)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
			id := h.callWith("find", tc.in)
			h.tick()
			h.wantCall(id, CallRefused, tc.reason)
			if len(f.started) != 0 {
				t.Fatal("it started")
			}
			b, _ := os.ReadFile(filepath.Join(CallsDir(h.dir), id+".state"))
			for _, s := range append(h.ev.lines, string(b)) {
				if strings.Contains(s, "secret") {
					t.Fatalf("a name or a value was written: %s", s)
				}
			}
			if taken(h, id) {
				t.Fatal("the inputs were kept after the refusal")
			}
		})
	}
	t.Run("before the budget", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
		h.useUp()
		id := h.callWith("find", nil)
		h.take(false, false, false)
		h.wantCall(id, CallRefused, runbook.InputMissing)
		id = h.callWith("find", issue(1))
		h.take(false, false, false)
		h.wantCall(id, CallRefused, CallBudget)
	})
}

// Calls with other inputs start one run each, in the order they came and
// min_interval apart; the same inputs are one (design §29.6).
func TestCallsWithOtherInputsQueue(t *testing.T) {
	for _, kind := range []string{"discovery", "task"} {
		t.Run(kind, func(t *testing.T) {
			rb := withInputs(extDisc("find", 10*time.Minute))
			if kind == "task" {
				rb = withInputs(extTask("find", 10*time.Minute))
			}
			h, f := newFakeHarness(t, 50, rb, rbTask("label", "x"))
			a := h.callWith("find", issue(1))
			h.tick()
			h.now = h.now.Add(time.Second)
			b := h.callWith("find", issue(2))
			h.tick()
			h.now = h.now.Add(time.Second)
			c, again := h.callWith("find", issue(3)), h.callWith("find", issue(2))
			h.tick()
			h.wantCall(b, CallHeld, ReasonPreviousRunning)
			h.wantCall(c, CallHeld, ReasonPreviousRunning)
			if s := h.wantCall(again, CallFolded, ""); s.Into != b {
				t.Fatalf("folded into %q", s.Into)
			}
			if held := h.d.HeldCalls(); len(held) != 1 || !strings.Contains(held[0].String(), "3 call(s)") {
				t.Fatalf("%q", held)
			}
			h.wantIssues(f, "1")
			f.end(t, h, StatusDone)
			h.tick()
			h.wantIssues(f, "1") // min_interval
			h.now = h.now.Add(10 * time.Minute)
			h.tick()
			h.wantIssues(f, "1 2")
			f.end(t, h, StatusDone)
			h.now = h.now.Add(time.Minute)
			h.tick()
			h.wantIssues(f, "1 2")
			h.now = h.now.Add(10 * time.Minute)
			h.tick()
			h.wantIssues(f, "1 2 3")
			f.end(t, h, StatusDone)
			h.tick()
			for _, id := range []string{a, b, c, again} {
				h.wantCall(id, CallDone, "")
				if taken(h, id) {
					t.Fatal("the inputs were kept after the end")
				}
			}
		})
	}
}

// A run that takes no input says so to its child, and a call without
// inputs is one with nothing given, not the same as one with some.
func TestACallWithoutInputsQueuesApart(t *testing.T) {
	h, f := newFakeHarness(t, 50, optional(withInputs(extDisc("find", time.Minute))), rbTask("label", "x"))
	h.callWith("find", issue(1))
	h.take(true, false, false)
	plain := h.callWith("find", nil)
	same := h.callWith("find", nil)
	h.take(true, false, false)
	h.wantCall(plain, CallHeld, CallWaking)
	h.wantCall(same, CallFolded, "")
	for range 2 {
		h.now = h.now.Add(2 * time.Minute)
		h.tick()
		f.end(t, h, StatusDone)
	}
	h.wantIssues(f, "1 -")
	if in := f.started[1].Inputs; len(in) != 2 || in[0].Given || in[0].Name != "issue" || in[0].Type != runbook.InputInteger || in[0].Description == "" {
		t.Fatalf("%+v", in)
	}
	h.wantCall(plain, CallDone, "")
}

// The 33rd is refused; the same inputs as one that waits are not counted.
func TestTooManyHeldInputs(t *testing.T) {
	h, _ := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
	for i := range MaxHeldInputs {
		h.callWith("find", issue(i))
	}
	h.take(true, false, false)
	over, same := h.callWith("find", issue(MaxHeldInputs)), h.callWith("find", issue(3))
	h.take(true, false, false)
	h.wantCall(over, CallRefused, CallTooManyHeld)
	h.wantCall(same, CallFolded, "")
}

// What passes by itself is waited out by a call with inputs; what the
// operator did drops it, and every one in the queue on the one tick
// (design §29.6).
func TestWhatAHeldCallWithInputsWaitsFor(t *testing.T) {
	for _, tc := range []struct {
		name, drop      string // drop: "" when it waits
		wait            string
		paused, leaving bool
		do, undo        func(h *harness)
	}{
		{name: "no set", wait: CallNoSet, do: func(h *harness) { h.d.set = nil }, undo: func(h *harness) { h.d.set = h.set }},
		{name: "restarting", wait: CallRestarting, leaving: true},
		{name: "budget", wait: CallBudget, do: (*harness).useUp, undo: func(h *harness) { h.now = h.now.Add(24 * time.Hour) }},
		{name: "never starts", drop: CallBudget, do: func(h *harness) { h.set.Runbooks[0].Head.Budget.TokensPerRun = 5000 }},
		{name: "paused", drop: CallPaused, paused: true},
		{name: "paused with no set", drop: CallPaused, paused: true, do: func(h *harness) { h.d.set = nil }},
		{name: "breaker", drop: CallBreaker, do: func(h *harness) { h.d.br.TrippedAt = h.now }},
		{name: "breaker while leaving", drop: CallBreaker, leaving: true, do: func(h *harness) { h.d.br.TrippedAt = h.now }},
		{name: "disabled", drop: CallDisabled, do: func(h *harness) { h.set.Runbooks[0].Disabled = true }},
		{name: "removed", drop: CallNoRunbook, do: func(h *harness) { h.set.Runbooks = h.set.Runbooks[1:] }},
		{name: "not external", drop: CallNotExternal, do: func(h *harness) { h.set.Runbooks[0].Head.Trigger.External = false }},
		{name: "unconfirmed", drop: ReasonUnconfirmed, do: func(h *harness) { delete(h.set.Confirmed, "find") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newFakeHarness(t, 50, withInputs(extTask("find", time.Minute)), rbTask("label", "x"))
			var ids []string
			for i := range 10 {
				ids = append(ids, h.callWith("find", issue(i)))
			}
			h.take(true, false, false)
			if tc.do != nil {
				tc.do(h)
			}
			h.take(false, tc.paused, tc.leaving)
			if tc.drop != "" {
				for _, id := range ids {
					h.wantCall(id, CallDropped, tc.drop)
				}
				if len(h.d.HeldCalls()) != 0 {
					t.Fatal("something is still held")
				}
				return
			}
			if held := h.d.HeldCalls(); len(held) != 1 || !strings.Contains(held[0].String(), "("+tc.wait+", 10 starts waiting, 10 call(s))") {
				t.Fatalf("%q", held)
			}
			h.wantIssues(f, "")
			if tc.undo != nil {
				tc.undo(h)
			}
			h.tick()
			if len(f.started) != 1 {
				t.Fatalf("%d started once it passed", len(f.started))
			}
		})
	}
	t.Run("one without inputs behind it is dropped", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, optional(withInputs(extDisc("find", time.Minute))), rbTask("label", "x"))
		with := h.callWith("find", issue(1))
		h.take(true, false, false)
		plain := h.call("find", "")
		h.take(true, false, false)
		h.useUp()
		h.take(false, false, false)
		h.wantCall(with, CallHeld, CallWaking)
		h.wantCall(plain, CallDropped, CallBudget)
	})
}

// A ledger that takes no entry keeps the queue as it is, and it goes on
// once the ledger does (design §29.6).
func TestAQueueWaitsForTheLedger(t *testing.T) {
	h, f := newFakeHarness(t, 50, withInputs(extTask("fix", time.Minute)))
	dir := h.d.Ledger.Dir
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	a, b := h.callWith("fix", issue(1)), h.callWith("fix", issue(2))
	for range 5 {
		h.take(false, false, false)
		h.now = h.now.Add(time.Second)
	}
	h.wantCall(a, CallHeld, ReasonLedgerError)
	h.wantCall(b, CallHeld, ReasonLedgerError)
	if held := h.d.HeldCalls(); len(held) != 1 || held[0].String() != "fix (ledger_error, 2 starts waiting, 2 call(s))" {
		t.Fatalf("%q", held)
	}
	if h.ev.has("missed fix") {
		t.Fatalf("a call that waits was said to be missed: %v", h.ev.lines)
	}
	_ = os.Chmod(dir, 0o700)
	h.tick()
	if len(f.started) != 1 {
		t.Fatalf("%d started", len(f.started))
	}
	f.end(t, h, StatusDone)
	h.now = h.now.Add(2 * time.Minute)
	h.tick()
	if len(f.started) != 2 {
		t.Fatalf("%d started", len(f.started))
	}
}

// A schedule shorter than min_interval does not put a held call off for
// ever (design §29.6): it starts min_interval after the runbook's last
// start as it was when the call came first.
func TestAShortScheduleDoesNotHoldACallForEver(t *testing.T) {
	for _, in := range []bool{false, true} {
		t.Run(fmt.Sprint("inputs ", in), func(t *testing.T) {
			h, f := newFakeHarness(t, 500, optional(withInputs(extDisc("find", 10*time.Minute))), rbTask("label", "x"))
			fire := func() {
				h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now, At: h.now})
			}
			fire()
			h.step(false, false)
			f.end(t, h, StatusDone)
			h.now = h.now.Add(time.Minute)
			var given map[string]string
			if in {
				given = issue(7)
			}
			id := h.callWith("find", given)
			h.tick()
			h.wantCall(id, CallHeld, CallMinInterval)
			for m := 2; m < 14 && h.callState(id).Status == CallHeld; m++ {
				h.now = h.now.Add(time.Minute)
				if m%5 == 0 {
					fire()
				}
				h.tick()
				if h.d.Busy() {
					f.end(t, h, StatusDone)
				}
			}
			h.wantCall(id, CallDone, "")
		})
	}
}

// The inputs are held to the runbook as it is when they are used, in each
// of the three places they wait (design §29.6, §29.9).
func TestInputsAreCheckedAgainBeforeUse(t *testing.T) {
	// The runbook's issue becomes one of two words, and it is confirmed.
	change := func(h *harness) {
		h.set.Runbooks[0].Head.Trigger.Input[0] = runbook.Input{Name: "issue", Type: runbook.InputChoice, Description: "which", Values: []string{"a", "b"}}
	}
	t.Run("held", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
		a, b := h.callWith("find", issue(1)), h.callWith("find", issue(2))
		h.take(true, false, false)
		change(h)
		ok := h.callWith("find", map[string]string{"issue": "a"})
		h.tick()
		h.wantCall(a, CallDropped, runbook.InputInvalid)
		h.wantCall(b, CallDropped, runbook.InputInvalid)
		h.wantCall(ok, CallStarted, "")
		h.wantIssues(f, "a")
	})
	t.Run("waiting for the slot", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
		id := h.callWith("find", issue(1))
		h.take(false, false, false)
		h.wantCall(id, CallFired, "")
		change(h)
		h.step(false, false)
		h.wantCall(id, CallDropped, runbook.InputInvalid)
		h.wantIssues(f, "")
	})
	t.Run("in the ledger", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, withInputs(extTask("fix", time.Minute)))
		id := h.callWith("fix", issue(1))
		h.take(false, false, false)
		s := h.wantCall(id, CallFired, "")
		change(h)
		h.tick()
		h.take(false, false, false)
		h.wantCall(id, CallStopped, runbook.InputInvalid)
		if e := h.entry(s.EntryID); e.State != ledger.Stopped || e.LastReason != runbook.InputInvalid || e.Attempts != 0 {
			t.Fatalf("%+v", e)
		}
		h.wantIssues(f, "")
	})
	t.Run("in the ledger and unreadable", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, optional(withInputs(extTask("fix", time.Minute))))
		id := h.callWith("fix", issue(1))
		h.take(false, false, false)
		s := h.wantCall(id, CallFired, "")
		if err := os.Remove(filepath.Join(h.d.Ledger.Dir, s.EntryID, "inputs.json")); err != nil {
			t.Fatal(err)
		}
		h.tick()
		h.take(false, false, false)
		h.wantCall(id, CallStopped, ledger.ReasonInputUnreadable)
		h.wantIssues(f, "")
	})
	t.Run("a file that went", func(t *testing.T) {
		rb := extTask("fix", time.Minute)
		rb.Head.Trigger.Input = []runbook.Input{{Name: "log", Type: runbook.InputFile, Description: "the log"}}
		h, f := newFakeHarness(t, 50, rb)
		p := filepath.Join(h.dir, "x.log")
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		id := h.callWith("fix", map[string]string{"log": p})
		h.take(false, false, false)
		h.wantCall(id, CallFired, "")
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		h.tick()
		h.take(false, false, false)
		h.wantCall(id, CallStopped, runbook.InputInvalid)
		if len(f.started) != 0 {
			t.Fatal("it started")
		}
	})
}

// A try again gets the same inputs.
func TestARetryGetsTheSameInputs(t *testing.T) {
	rb := withInputs(extTask("fix", time.Minute))
	rb.Attempts = 2
	h, f := newFakeHarness(t, 50, rb)
	h.callWith("fix", issue(41))
	h.tick()
	f.end(t, h, StatusFailed) // the next try starts on the same tick
	f.end(t, h, StatusFailed)
	h.wantIssues(f, "41 41")
	for id := range h.d.index {
		t.Fatalf("%s still waits", id)
	}
	all, _, _ := h.d.Ledger.List()
	if _, err := h.d.Ledger.Retry(all[0].ID); err != nil {
		t.Fatal(err)
	}
	h.d.Refresh()
	h.step(false, false)
	h.wantIssues(f, "41 41 41")
}

// Each row of design §29.7's table, from what a worker that died left to
// how many runs come of it.
func TestRestartRows(t *testing.T) {
	disc := func() runbook.Runbook { return withInputs(extDisc("find", time.Minute)) }
	task := func() runbook.Runbook { return withInputs(extTask("find", time.Minute)) }
	// finish runs whatever is left to run.
	finish := func(t *testing.T, h *harness, f *fakeLaunch) {
		t.Helper()
		for range 8 {
			h.now = h.now.Add(2 * time.Minute)
			h.tick()
			if h.d.Busy() {
				f.end(t, h, StatusDone)
			}
		}
		h.take(false, false, false)
	}
	remove := func(t *testing.T, h *harness, id, ext string) {
		t.Helper()
		if err := os.Remove(filepath.Join(CallsDir(h.dir), id+ext)); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("held, in the order they came", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, disc(), rbTask("label", "x"))
		var ids []string
		for i := range 3 {
			h.now = h.now.Add(time.Second)
			ids = append(ids, h.callWith("find", issue(i)))
		}
		same := h.callWith("find", issue(2))
		h.take(true, false, false)
		h.restart()
		h.wantCall(ids[0], CallHeld, CallWaking)
		h.wantCall(same, CallFolded, "")
		// The same inputs still fold into the one that waits.
		later := h.callWith("find", issue(1))
		h.take(true, false, false)
		h.wantCall(later, CallFolded, "")
		h.restart()
		finish(t, h, f)
		h.wantIssues(f, "0 1 2")
		for _, id := range append(ids, same, later) {
			h.wantCall(id, CallDone, "")
		}
	})
	t.Run("a discovery handed on, and one folded into it", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, disc(), rbTask("label", "x"))
		a, b := h.callWith("find", issue(1)), h.callWith("find", issue(1))
		h.take(true, false, false)
		h.take(false, false, false)
		h.wantCall(a, CallFired, "")
		h.wantCall(b, CallFired, "")
		h.restart()
		h.wantCall(a, CallHeld, CallRestarting)
		h.wantCall(b, CallFolded, "")
		finish(t, h, f)
		h.wantIssues(f, "1")
		h.wantCall(b, CallDone, "")
	})
	t.Run("a task put in, and the worker died before it said so", func(t *testing.T) {
		for _, left := range []string{"held", "none"} {
			h, f := newFakeHarness(t, 50, task())
			a, b := h.callWith("find", issue(1)), h.callWith("find", issue(1))
			h.take(true, false, false)
			was := map[string][]byte{}
			for _, id := range []string{a, b} {
				was[id], _ = os.ReadFile(filepath.Join(CallsDir(h.dir), id+".state"))
			}
			h.take(false, false, false)
			h.wantCall(a, CallFired, "")
			for id, b := range was {
				_ = os.WriteFile(filepath.Join(CallsDir(h.dir), id+".state"), b, 0o600)
			}
			if left == "none" {
				remove(t, h, a, ".state")
			}
			h.restart()
			finish(t, h, f)
			h.wantIssues(f, "1")
			h.wantCall(a, CallDone, "")
			h.wantCall(b, CallDone, "")
		}
	})
	t.Run("a task whose entry ended while no worker said so", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, task())
		a := h.callWith("find", issue(1))
		h.tick()
		remove(t, h, a, ".state")
		f.end(t, h, StatusDone)
		h.restart()
		finish(t, h, f)
		h.wantIssues(f, "1")
		h.wantCall(a, CallDone, "")
	})
	t.Run("a task running when the worker died is tried again in its entry", func(t *testing.T) {
		rb := task()
		rb.Attempts = 2
		h, f := newFakeHarness(t, 50, rb)
		a := h.callWith("find", issue(1))
		h.tick()
		h.restart()
		finish(t, h, f)
		h.wantIssues(f, "1 1")
		h.wantCall(a, CallDone, "")
		if all, _, _ := h.d.Ledger.List(); len(all) != 1 {
			t.Fatalf("%d entries", len(all))
		}
	})
	t.Run("a discovery started", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, disc(), rbTask("label", "x"))
		a, b := h.callWith("find", issue(1)), h.callWith("find", issue(1))
		h.take(true, false, false)
		h.tick()
		h.wantCall(a, CallStarted, "")
		h.restart()
		h.wantCall(a, CallFailed, CallWorkerRestarted)
		h.wantCall(b, CallFailed, CallWorkerRestarted)
		if !h.ev.has("call find  failed worker_restarted") {
			t.Fatalf("the failure was not recorded: %v", h.ev.lines)
		}
		finish(t, h, f)
		h.wantIssues(f, "1")
	})
	t.Run("recorded as started and never launched", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, disc(), rbTask("label", "x"))
		a := h.callWith("find", issue(1))
		h.take(false, false, false)
		seen := CallState{}
		h.d.Launch = func(Spec, string, string) (ChildProc, error) {
			seen, _, _ = ReadCallState(h.dir, a)
			panic("the worker dies here")
		}
		func() {
			defer func() { _ = recover() }()
			h.step(false, false)
		}()
		if seen.Status != CallStarted || seen.RunID == "" {
			t.Fatalf("at the launch the call said %+v", seen)
		}
		h.restart()
		finish(t, h, f)
		h.wantCall(a, CallFailed, CallWorkerRestarted)
		h.wantIssues(f, "")
	})
	t.Run("taken and not judged", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, disc(), rbTask("label", "x"))
		a := h.callWith("find", issue(1))
		h.d.takeNewCalls()
		h.restart()
		h.now = h.now.Add(2 * time.Second)
		h.tick()
		h.wantCall(a, CallStarted, "")
		h.wantIssues(f, "1")
	})
	t.Run("taken and not judged for long", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, disc(), rbTask("label", "x"))
		a := h.callWith("find", issue(1))
		h.d.takeNewCalls()
		h.now = h.now.Add(2 * time.Minute)
		h.restart()
		finish(t, h, f)
		h.wantCall(a, CallRefused, CallStale)
		h.wantIssues(f, "")
	})
	t.Run("a ledger that may hold its entry and does not say", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, task())
		a := h.callWith("find", issue(1))
		h.take(true, false, false)
		e, err := h.d.Ledger.Add(ledger.New{Runbook: "find", Key: callKey(a), State: ledger.Queued, Timed: true, Inputs: issue(1), MaxAttempts: 1})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(h.d.Ledger.Dir, e.ID, "entry.json"), []byte("[]"), 0o600); err != nil {
			t.Fatal(err)
		}
		h.restart()
		h.wantCall(a, CallFailed, CallWorkerRestarted)
		finish(t, h, f)
		h.wantIssues(f, "")
	})
	t.Run("inputs that do not read any more", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, disc(), rbTask("label", "x"))
		a := h.callWith("find", issue(1))
		h.take(true, false, false)
		_ = os.WriteFile(filepath.Join(CallsDir(h.dir), a+".taken"), []byte("{"), 0o600)
		h.restart()
		h.wantCall(a, CallDropped, CallWorkerRestarted)
		finish(t, h, f)
		h.wantIssues(f, "")
	})
	t.Run("a state that does not read", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, disc(), rbTask("label", "x"))
		a := h.callWith("find", issue(1))
		h.take(true, false, false)
		_ = os.WriteFile(filepath.Join(CallsDir(h.dir), a+".state"), []byte("{"), 0o600)
		h.restart()
		h.wantCall(a, CallFailed, CallWorkerRestarted)
		finish(t, h, f)
		h.wantIssues(f, "")
	})
	t.Run("without inputs it is dropped, as before", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, optional(disc()), rbTask("label", "x"))
		a := h.call("find", "")
		h.take(true, false, false)
		h.restart()
		h.wantCall(a, CallDropped, CallWorkerRestarted)
		finish(t, h, f)
		h.wantIssues(f, "")
	})
	t.Run("a changed runbook", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, disc(), rbTask("label", "x"))
		a := h.callWith("find", issue(1))
		h.take(true, false, false)
		h.set.Runbooks[0].Head.Trigger.Input = nil
		h.restart()
		finish(t, h, f)
		h.wantCall(a, CallDropped, runbook.InputUndeclared)
		h.wantIssues(f, "")
	})
}

// What the operator stopped or paused after a call came does not start
// when the worker comes back, running then or not; a SIGTERM alone loses
// nothing (design §29.7, row 4).
func TestAStopDropsWhatWaits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		log    func(t *testing.T, h *harness)
		status string
	}{
		{"a SIGTERM", func(*testing.T, *harness) {}, CallHeld},
		{"stop and resume", func(t *testing.T, h *harness) {
			h.desired(t, Stopped)
			h.desired(t, Running)
		}, CallDropped},
		{"pause and resume", func(t *testing.T, h *harness) {
			h.desired(t, Paused)
			h.desired(t, Running)
		}, CallDropped},
		{"resume alone", func(t *testing.T, h *harness) { h.desired(t, Running) }, CallHeld},
		{"a history that does not read", func(t *testing.T, h *harness) {
			if err := os.WriteFile(filepath.Join(h.dir, desiredHistoryFile), []byte("garbage\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, CallDropped},
		{"a history that cannot be opened", func(t *testing.T, h *harness) {
			_ = os.Remove(filepath.Join(h.dir, desiredHistoryFile))
			if err := os.Mkdir(filepath.Join(h.dir, desiredHistoryFile), 0o700); err != nil {
				t.Fatal(err)
			}
		}, CallDropped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
			h.desired(t, Paused) // before the call came: no matter
			h.desired(t, Running)
			h.now = h.now.Add(time.Millisecond)
			a, b := h.callWith("find", issue(1)), h.callWith("find", issue(1))
			h.take(true, false, false)
			h.now = h.now.Add(time.Millisecond)
			tc.log(t, h)
			h.restart()
			if s := h.callState(a); s.Status != tc.status {
				t.Fatalf("%+v", s)
			}
			if s := h.callState(b); (s.Status == CallDropped) != (tc.status == CallDropped) {
				t.Fatalf("the folded one: %+v", s)
			}
			if taken(h, a) != (tc.status == CallHeld) {
				t.Fatal("its inputs")
			}
		})
	}
}

func (h *harness) desired(t *testing.T, state string) {
	t.Helper()
	if err := WriteDesired(h.dir, state, h.now); err != nil {
		t.Fatal(err)
	}
}

// A run is not started unless it is on record that it was, and starts
// once it can be (design §29.7).
func TestNothingStartsWithoutTheRecord(t *testing.T) {
	h, f := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
	a := h.callWith("find", issue(1))
	h.take(false, false, false)
	mend := h.breakCalls()
	h.step(false, false)
	h.step(false, false)
	h.wantIssues(f, "")
	if runs := h.d.runsToday(h.now); runs.N != 0 {
		t.Fatalf("%d runs were counted", runs.N)
	}
	mend()
	h.step(false, false)
	h.wantIssues(f, "1")
	h.wantCall(a, CallStarted, "")
}

// An end that could not be written keeps the inputs: the call is not
// ended for the next worker.
func TestAnUnwrittenEndKeepsTheInputs(t *testing.T) {
	h, f := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
	a := h.callWith("find", issue(1))
	h.tick()
	mend := h.breakCalls()
	f.end(t, h, StatusDone)
	mend()
	if !taken(h, a) {
		t.Fatal("the .taken went without an end on disk")
	}
	h.restart()
	h.wantCall(a, CallDone, CallWorkerRestarted)
	if taken(h, a) {
		t.Fatal("the .taken stayed")
	}
}

// Uninstalling ends what waits, taken or not, and an install later starts
// none of it; what is in the ledger stays (design §29.7).
func TestUninstallDropsWhatWaits(t *testing.T) {
	h, f := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), withInputs(extTask("fix", time.Minute)), rbTask("label", "x"))
	entered := h.callWith("fix", issue(9))
	h.take(false, false, false)
	a, b := h.callWith("find", issue(1)), h.callWith("find", issue(1))
	h.take(true, false, false)
	untaken := h.callWith("find", issue(2))
	if n := DropLeftCalls(h.dir, h.d.Ledger, h.ev, func() time.Time { return h.now }); n != 3 {
		t.Fatalf("%d dropped", n)
	}
	for _, id := range []string{a, b, untaken} {
		h.wantCall(id, CallDropped, CallPaused)
		if taken(h, id) {
			t.Fatal("its inputs stayed")
		}
	}
	h.wantCall(entered, CallFired, "")
	h.restart()
	h.tick()
	h.wantIssues(f, "9")
}

// The largest spec a declaration allows is read back (design §29.8).
func TestTheLargestSpecIsRead(t *testing.T) {
	s := Spec{RunID: ledger.NewID(time.Now()), Runbook: "fix", Kind: runbook.KindTask, Body: strings.Repeat("\x01", runbook.MaxRunbookBytes),
		Inputs: []SpecInput{{Name: "note", Type: runbook.InputText, Given: true, Value: strings.Repeat("\x01", runbook.MaxInputBytes)}}}
	runs := RunsDir(t.TempDir())
	dir, err := WriteSpec(runs, s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadSpec(filepath.Join(dir, SpecFile), runs, SpecHash(s))
	if err != nil || len(got.Inputs) != 1 || got.Inputs[0] != s.Inputs[0] {
		t.Fatal(err)
	}
}

// status counts the starts that wait apart from the calls they stand for,
// and what calls with inputs lost in the last day (design §29.10).
func TestWhatWaitsAndWhatWasLostAreSaid(t *testing.T) {
	h, _ := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
	h.callWith("find", issue(1))
	h.callWith("find", issue(1))
	h.callWith("find", issue(2))
	h.take(true, false, false)
	if got := h.d.HeldCalls(); len(got) != 1 || got[0].String() != "find (waking, 2 starts waiting, 3 call(s))" {
		t.Fatalf("%q", got)
	}
	if got := UndoneInputs(h.dir, h.now); len(got) != 0 {
		t.Fatalf("%q", got)
	}
	h.take(false, true, false)
	want := "find dropped paused ×3"
	if got := UndoneInputs(h.dir, h.now); len(got) != 1 || got[0].String() != want {
		t.Fatalf("%q", got)
	}
	if got := UndoneInputs(h.dir, h.now.Add(25*time.Hour)); len(got) != 0 {
		t.Fatalf("a day later: %q", got)
	}
	tc := setup(t, "unregistered")
	tc.c.Dir, tc.c.Now = h.dir, func() time.Time { return h.now }
	if r := tc.c.Status().String(); !strings.Contains(r, "calls with inputs not done in the last 24 hours: "+want) {
		t.Fatal(r)
	}
}

// A pause and a resume between two looks still drop what waited then, in
// the queue and in the slot's line, and nothing called after them (design
// §29.6).
func TestAPauseNotSeenStillDrops(t *testing.T) {
	blink := func(h *harness) {
		h.t.Helper()
		for _, s := range []string{Paused, Running} {
			h.now = h.now.Add(time.Microsecond)
			if err := WriteDesired(h.dir, s, h.now); err != nil {
				h.t.Fatal(err)
			}
		}
		h.now = h.now.Add(time.Microsecond)
	}
	t.Run("held", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
		first := h.callWith("find", issue(1))
		bare := h.call("find", "cron")
		h.take(true, false, false)
		blink(h)
		after := h.callWith("find", issue(1))
		h.tick()
		h.wantCall(first, CallDropped, CallPaused)
		if taken(h, first) {
			t.Fatal("what it carried is still there")
		}
		h.wantCall(after, CallStarted, "")
		h.wantIssues(f, "1")
		_ = bare // without its required input it was refused when it came
	})
	t.Run("handed on and waiting for the slot", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
		h.queue("label", "")
		h.step(false, false)
		id := h.callWith("find", issue(1))
		h.take(false, false, false)
		h.wantCall(id, CallFired, "")
		blink(h)
		f.end(t, h, StatusDone)
		h.tick()
		h.tick()
		h.wantCall(id, CallDropped, CallPaused)
	})
}

// What was lost is counted however it ended; a refusal the caller was
// told of is not (design §29.10).
func TestEveryWayACallIsLostIsCounted(t *testing.T) {
	want := func(h *harness, want string) {
		h.t.Helper()
		if got := JoinUndone(UndoneInputs(h.dir, h.now)); got != want {
			h.t.Fatalf("%q, want %q", got, want)
		}
	}
	t.Run("the runbook changed under a queued task", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, withInputs(extTask("label", time.Minute)), rbTask("other", "x"))
		h.queue("other", "")
		h.step(false, false)
		id := h.callWith("label", issue(1))
		h.tick()
		rb := h.set.Runbooks[0]
		rb.Head.Trigger.Input = []runbook.Input{{Name: "ticket", Type: runbook.InputID, Description: "d"}}
		h.set.Runbooks[0] = rb
		f.end(t, h, StatusDone)
		h.tick()
		h.tick()
		h.wantCall(id, CallStopped, runbook.InputUndeclared)
		want(h, "label stopped input_undeclared ×1")
	})
	t.Run("refused", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), rbTask("label", "x"))
		h.useUp()
		told := h.callWith("find", issue(1))
		h.tick()
		h.wantCall(told, CallRefused, CallBudget)
		want(h, "")
		untold := h.callWith("find", issue(2))
		h.d.takeNewCalls()
		h.restart()
		h.tick()
		h.wantCall(untold, CallRefused, CallBudget)
		want(h, "find refused budget ×1")
	})
}

// Every event a call with inputs makes carries how many there were and how
// large, and never a name or a value (design §29.12).
func TestEventsCarryNoInput(t *testing.T) {
	const mark = "987654321"
	in := map[string]string{"issue": mark}
	h, _ := newFakeHarness(t, 50, withInputs(extDisc("find", time.Minute)), withInputs(extTask("fix", time.Minute)), rbTask("label", "x"))
	h.callWith("find", in)
	h.callWith("fix", in)
	h.callWith("fix", map[string]string{"issue": mark + "x"}) // refused
	h.callWith("find", map[string]string{mark: "1"})          // undeclared
	h.tick()
	h.callWith("find", in)
	h.take(true, false, false)
	h.take(false, true, false) // held, then dropped
	h.ev.mu.Lock()
	defer h.ev.mu.Unlock()
	if len(h.ev.calls) < 6 {
		t.Fatalf("%d calls recorded: %q", len(h.ev.calls), h.ev.lines)
	}
	for _, c := range h.ev.calls {
		if c[0] != 1 || c[1] == 0 {
			t.Errorf("inputs %d, %d bytes", c[0], c[1])
		}
	}
	for _, l := range h.ev.lines {
		if strings.Contains(l, mark) || strings.Contains(l, "issue") {
			t.Errorf("an event carries an input: %q", l)
		}
	}
}
