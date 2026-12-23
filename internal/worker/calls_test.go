package worker

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
)

func (e *runEvents) TriggerCall(id, rb, source, outcome, reason string, inputs, bytes int) {
	e.mu.Lock()
	e.calls = append(e.calls, [2]int{inputs, bytes})
	e.mu.Unlock()
	e.add("call %s %s %s %s", rb, source, outcome, reason)
}

var _ CallEvents = (*runEvents)(nil)

// extDisc is a discovery that can be called from outside, at most once
// every gap.
func extDisc(name string, gap time.Duration) runbook.Runbook {
	return runbook.Runbook{Name: name, Body: "x", MinInterval: gap,
		Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}, Trigger: runbook.Trigger{External: true}}}
}

func extTask(name string, gap time.Duration) runbook.Runbook {
	rb := rbTask(name, "x")
	rb.MinInterval, rb.Head.Trigger.External = gap, true
	return rb
}

// call writes a call as `nagent worker fire` does.
func (h *harness) call(rb, source string) string {
	h.t.Helper()
	id, err := NewCallID()
	if err != nil {
		h.t.Fatal(err)
	}
	if err := WriteCall(h.dir, id, Call{Runbook: rb, Source: source, At: h.now}); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) take(waking, paused, leaving bool) { h.d.TakeCalls(h.now, waking, paused, leaving) }

func (h *harness) callState(id string) CallState {
	h.t.Helper()
	s, ok, err := ReadCallState(h.dir, id)
	if err != nil || !ok {
		h.t.Fatalf("no state for %s: %v", id, err)
	}
	return s
}

func (h *harness) wantCall(id, status, reason string) CallState {
	h.t.Helper()
	s := h.callState(id)
	if s.Status != status || s.Reason != reason {
		h.t.Fatalf("call %s: %s (%s), want %s (%s)", id, s.Status, s.Reason, status, reason)
	}
	return s
}

// Each row of design §27.5's judgment refuses, holds or fires.
func TestCallJudgments(t *testing.T) {
	for _, tc := range []struct {
		name            string
		runbook         string
		paused, leaving bool
		waking          bool
		setup           func(h *harness)
		status, reason  string
	}{
		{name: "no set", runbook: "find", setup: func(h *harness) { h.d.set = nil }, status: CallRefused, reason: CallNoSet},
		{name: "no runbook", runbook: "nope", status: CallRefused, reason: CallNoRunbook},
		{name: "disabled", runbook: "find", setup: func(h *harness) { h.set.Runbooks[0].Disabled = true }, status: CallRefused, reason: CallDisabled},
		{name: "not external", runbook: "label", status: CallRefused, reason: CallNotExternal},
		{name: "paused", runbook: "find", paused: true, status: CallRefused, reason: CallPaused},
		{name: "breaker", runbook: "find", setup: func(h *harness) { h.d.br.TrippedAt = h.now }, status: CallRefused, reason: CallBreaker},
		{name: "restarting", runbook: "find", leaving: true, status: CallRefused, reason: CallRestarting},
		{name: "unconfirmed", runbook: "find", setup: func(h *harness) { delete(h.set.Confirmed, "find") }, status: CallRefused, reason: ReasonUnconfirmed},
		{name: "runs used", runbook: "find", setup: func(h *harness) {
			_ = writeDayCount(filepath.Join(h.dir, runsTodayFile), "runs", dayCount{Day: h.now.Format("2006-01-02"), N: 50})
		}, status: CallRefused, reason: CallBudget},
		{name: "tokens used", runbook: "find", setup: func(h *harness) {
			_ = writeDayCount(filepath.Join(h.dir, tokensTodayFile), "tokens", dayCount{Day: h.now.Format("2006-01-02"), N: 1000})
		}, status: CallRefused, reason: CallBudget},
		{name: "tokens unreadable", runbook: "find", setup: func(h *harness) {
			_ = os.WriteFile(filepath.Join(h.dir, tokensTodayFile), []byte("{"), 0o600)
		}, status: CallRefused, reason: CallBudget},
		{name: "a task the day cannot hold", runbook: "fix", setup: func(h *harness) {
			_ = writeDayCount(filepath.Join(h.dir, tokensTodayFile), "tokens", dayCount{Day: h.now.Format("2006-01-02"), N: 950})
		}, status: CallRefused, reason: CallBudget},
		{name: "a task that never starts", runbook: "fix", setup: func(h *harness) {
			h.set.Runbooks[2].Head.Budget.TokensPerRun = 5000
		}, status: CallRefused, reason: CallBudget},
		{name: "waking", runbook: "find", waking: true, status: CallHeld, reason: CallWaking},
		{name: "running", runbook: "find", setup: func(h *harness) {
			h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
		}, status: CallHeld, reason: ReasonPreviousRunning},
		{name: "fired", runbook: "find", status: CallFired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"), extTask("fix", time.Minute))
			if tc.setup != nil {
				tc.setup(h)
			}
			id := h.call(tc.runbook, "")
			h.take(tc.waking, tc.paused, tc.leaving)
			h.wantCall(id, tc.status, tc.reason)
			if _, err := os.Lstat(filepath.Join(CallsDir(h.dir), id+".call")); !os.IsNotExist(err) {
				t.Fatal("the call was not taken")
			}
		})
	}
}

// A held call and those folded into it start one run, and follow it to
// its end (design §27.5).
func TestHeldCallsFoldAndStartOnce(t *testing.T) {
	h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	first := h.call("find", "watcher")
	h.take(true, false, false)
	second := h.call("find", "other")
	h.take(true, false, false)
	h.wantCall(first, CallHeld, CallWaking)
	h.wantCall(second, CallFolded, "")
	if held := h.d.HeldCalls(); len(held) != 1 || held[0].String() != "find (waking, 2 call(s))" {
		t.Fatalf("%q", held)
	}
	h.now = h.now.Add(2 * time.Minute)
	h.take(false, false, false)
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatalf("%d runs", len(f.started))
	}
	a, b := h.wantCall(first, CallStarted, ""), h.wantCall(second, CallStarted, "")
	if a.RunID == "" || a.RunID != b.RunID || a.RunID != f.started[0].RunID {
		t.Fatalf("%+v %+v", a, b)
	}
	if !h.ev.has("fired-calls find watcher 2") {
		t.Fatalf("%v", h.ev.lines)
	}
	f.end(t, h, "")
	h.wantCall(first, CallDone, "")
	h.wantCall(second, CallDone, "")
}

// A held call is dropped, with those folded into it, when a refusal
// comes up while it waits (design §27.5).
func TestAHeldCallIsDroppedOnARefusal(t *testing.T) {
	// Every refusal of judgments 1 to 8 drops a held call, not only a
	// pause (design §27.5).
	for _, tc := range []struct {
		name, reason string
		leaving      bool
		setup        func(h *harness)
	}{
		{"breaker", CallBreaker, false, func(h *harness) { h.d.br.TrippedAt = h.now }},
		{"disabled", CallDisabled, false, func(h *harness) { h.set.Runbooks[0].Disabled = true }},
		{"removed", CallNoRunbook, false, func(h *harness) { h.set.Runbooks = h.set.Runbooks[1:] }},
		{"unconfirmed", ReasonUnconfirmed, false, func(h *harness) { delete(h.set.Confirmed, "find") }},
		{"restarting", CallRestarting, true, nil},
		{"budget", CallBudget, false, func(h *harness) {
			_ = writeDayCount(filepath.Join(h.dir, runsTodayFile), "runs", dayCount{Day: h.now.Format("2006-01-02"), N: 50})
		}},
		{"no set", CallNoSet, false, func(h *harness) { h.d.set = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
			id := h.call("find", "")
			h.take(true, false, false)
			h.wantCall(id, CallHeld, CallWaking)
			if tc.setup != nil {
				tc.setup(h)
			}
			h.take(false, false, tc.leaving)
			h.wantCall(id, CallDropped, tc.reason)
			h.step(false, false)
			if len(f.started) != 0 || len(h.d.HeldCalls()) != 0 {
				t.Fatal("a dropped call started")
			}
		})
	}
	h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	first := h.call("find", "")
	h.take(true, false, false)
	second := h.call("find", "")
	h.take(true, false, false)
	h.take(false, true, false)
	h.wantCall(first, CallDropped, CallPaused)
	h.wantCall(second, CallDropped, CallPaused)
	h.take(false, false, false)
	h.step(false, false)
	if len(f.started) != 0 || len(h.d.HeldCalls()) != 0 {
		t.Fatal("a dropped call started")
	}
	if !h.ev.has("call find  dropped paused") {
		t.Fatalf("%v", h.ev.lines)
	}
}

// min_interval counts from the wall time a runbook was last handed to
// Fire — a make-up time fire included, however old its scheduled time —
// across a restart, and never writes schedule.json (design §27.5).
func TestMinIntervalCountsFromTheLastHanding(t *testing.T) {
	h, f := newFakeHarness(t, 50, extDisc("find", 10*time.Minute), rbTask("label", "x"))
	// No fire yet: a call starts at once.
	id := h.call("find", "")
	h.take(false, false, false)
	h.wantCall(id, CallFired, "")
	h.step(false, false)
	f.end(t, h, "")
	// A make-up fire after sleep: scheduled hours ago, handed now.
	h.now = h.now.Add(time.Hour)
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now.Add(-3 * time.Hour), At: h.now})
	h.step(false, false)
	f.end(t, h, "")
	h.now = h.now.Add(time.Minute)
	id = h.call("find", "")
	h.take(false, false, false)
	h.wantCall(id, CallHeld, CallMinInterval)
	// A worker started again keeps counting.
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	h.d.Cleanup()
	h.wantCall(id, CallDropped, CallWorkerRestarted)
	id = h.call("find", "")
	h.take(false, false, false)
	h.wantCall(id, CallHeld, CallMinInterval)
	h.now = h.now.Add(9 * time.Minute)
	h.take(false, false, false)
	h.wantCall(id, CallFired, "")
	if _, err := os.Lstat(filepath.Join(h.dir, scheduleFile)); !os.IsNotExist(err) {
		t.Fatal("schedule.json was written")
	}
}

// A runbook the set no longer has is forgotten from handed.json.
func TestHandedForgetsAGoneRunbook(t *testing.T) {
	h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now, At: h.now})
	h.set = testSet(h.dir, 50, rbTask("label", "x"))
	h.d.Reload()
	b, err := os.ReadFile(filepath.Join(h.dir, handedFile))
	if err != nil || strings.Contains(string(b), "find") {
		t.Fatalf("%s %v", b, err)
	}
}

// Every path a call taken can take ends in an end state (design §27.5).
func TestEveryCallReachesAnEndState(t *testing.T) {
	t.Run("a waiting fire dropped on a pause", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
		id := h.call("find", "")
		h.take(false, false, false)
		h.step(true, false)
		h.wantCall(id, CallDropped, CallPaused)
	})
	t.Run("a waiting fire dropped on the breaker", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
		id := h.call("find", "")
		h.take(false, false, false)
		h.d.br.TrippedAt = h.now
		h.step(false, false)
		h.wantCall(id, CallDropped, CallBreaker)
	})
	t.Run("a waiting fire whose runbook was disabled", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
		id := h.call("find", "")
		h.take(false, false, false)
		h.set.Runbooks[0].Disabled = true
		h.step(false, false)
		h.wantCall(id, CallDropped, CallDisabled)
	})
	t.Run("a waiting fire whose runbook is unconfirmed", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
		id := h.call("find", "")
		h.take(false, false, false)
		delete(h.set.Confirmed, "find")
		h.step(false, false)
		h.wantCall(id, CallDropped, ReasonUnconfirmed)
	})
	t.Run("a child that does not start", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
		id := h.call("find", "")
		h.take(false, false, false)
		f.failNext = true
		h.step(false, false)
		h.wantCall(id, CallFailed, CallStartFailed)
	})
	t.Run("a run stopped as the worker stops", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
		id := h.call("find", "")
		h.take(false, false, false)
		h.step(false, false)
		go func() {
			h.d.mu.Lock()
			c := h.d.cur.proc.(*fakeChild)
			h.d.mu.Unlock()
			close(c.done)
		}()
		h.d.StopAll(time.Second)
		h.wantCall(id, CallStopped, ReasonInterrupted)
	})
	t.Run("a task follows its entry", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, extTask("fix", time.Minute))
		id := h.call("fix", "watcher")
		h.take(false, false, false)
		s := h.wantCall(id, CallFired, "")
		e := h.entry(s.EntryID)
		if e.Source != KindExternal || e.Key != "external:"+id || !e.Timed || e.State != ledger.Queued {
			t.Fatalf("%+v", e)
		}
		h.step(false, false)
		h.take(false, false, false)
		h.wantCall(id, CallStarted, "")
		f.end(t, h, StatusDone)
		h.take(false, false, false)
		h.wantCall(id, CallDone, "")
	})
	t.Run("a task cancelled before it runs", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, extTask("fix", time.Minute))
		id := h.call("fix", "")
		h.take(false, false, false)
		s := h.callState(id)
		if _, err := h.d.Ledger.Cancel(s.EntryID); err != nil {
			t.Fatal(err)
		}
		h.take(false, false, false)
		h.wantCall(id, CallStopped, ledger.ReasonCancelled)
	})
	t.Run("a full ledger", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, extTask("fix", time.Minute))
		many := make([]ledger.New, ledger.MaxUnfinished)
		for i := range many {
			many[i] = ledger.New{Runbook: "fix", Body: fmt.Sprintf("b%d", i), RunbookHash: "h-fix", MaxAttempts: 1, State: ledger.Review}
		}
		if _, _, err := h.d.Ledger.AddMany(many); err != nil {
			t.Fatal(err)
		}
		id := h.call("fix", "")
		h.take(false, false, false)
		h.wantCall(id, CallDropped, "ledger_full")
	})
	t.Run("a ledger that cannot be written", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, extTask("fix", time.Minute))
		_ = os.RemoveAll(h.d.Ledger.Dir)
		_ = os.WriteFile(h.d.Ledger.Dir, nil, 0o600) // the ledger cannot be written
		id := h.call("fix", "")
		h.take(false, false, false)
		h.wantCall(id, CallDropped, "ledger_error")
	})
}

// What a worker leaves unsettled is settled by the next one at its start
// (design §27.5).
func TestCallsAreSettledAtStart(t *testing.T) {
	h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), extDisc("scan", time.Minute), extDisc("look", time.Minute), rbTask("label", "x"))
	fired := h.call("scan", "")
	h.take(false, false, false)
	h.step(false, false)
	f.end(t, h, "")
	// A run started and done, whose worker died before it settled.
	started := h.call("look", "")
	h.take(false, false, false)
	h.step(false, false)
	if len(f.started) != 2 || f.started[1].Runbook != "look" {
		t.Fatalf("%v", f.started)
	}
	held := h.call("find", "")
	h.take(true, false, false)
	if err := WriteResult(filepath.Join(RunsDir(h.dir), f.started[1].RunID), Result{Status: StatusDone}); err != nil {
		t.Fatal(err)
	}
	// Taken, never answered.
	lone := "00000000000000aa"
	if err := writeAtomic(filepath.Join(CallsDir(h.dir), lone+".taken"), []byte(`{"runbook":"find","at":"2026-11-30T10:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	h.d.Cleanup()
	h.wantCall(held, CallDropped, CallWorkerRestarted)
	h.wantCall(fired, CallDone, "") // it ran and ended before the restart
	h.wantCall(started, CallDone, CallWorkerRestarted)
	if s := h.wantCall(lone, CallDropped, CallWorkerRestarted); s.Runbook != "find" {
		t.Fatalf("%+v", s)
	}
}

// A fired discovery that never started is dropped at the next start.
func TestAFiredDiscoveryIsDroppedAtStart(t *testing.T) {
	h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	id := h.call("find", "")
	h.take(false, false, false)
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	h.d.Cleanup()
	h.wantCall(id, CallDropped, CallWorkerRestarted)
}

// A call that has not ended after a day is dropped as lost, and the
// answers of calls that ended are kept a day (design §27.4, §27.5).
func TestPruneCalls(t *testing.T) {
	h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	held := h.call("find", "")
	h.take(true, false, false)
	refused := h.call("nope", "")
	h.take(true, false, false)
	// A call nothing follows any more: its waiting fire went without
	// settling it (a path outside the design).
	gone := h.call("find", "")
	h.d.mu.Lock()
	h.d.calls[gone] = &CallState{ID: gone, Runbook: "find", At: h.now, Status: CallFired}
	h.d.mu.Unlock()
	h.now = h.now.Add(25 * time.Hour)
	h.d.pruneCalls(h.now)
	h.wantCall(gone, CallDropped, CallLost)
	// A held call is followed: its age does not cut it off.
	h.wantCall(held, CallHeld, CallWaking)
	if len(h.d.HeldCalls()) != 1 {
		t.Fatal("the held call was let go")
	}
	if _, ok, _ := ReadCallState(h.dir, refused); ok {
		t.Fatal("an answer a day old was kept")
	}
	h.now = h.now.Add(25 * time.Hour)
	h.d.pruneCalls(h.now)
	if _, ok, _ := ReadCallState(h.dir, gone); ok {
		t.Fatal("the lost call's answer was kept")
	}
}

// A call still followed is never cut off by its age, and an end state is
// final (design §27.5, §27.17): a held call that waits a 24-hour
// min_interval starts, and a run that goes on after its call ended does
// not answer it again.
func TestAFollowedCallIsNotLost(t *testing.T) {
	t.Run("held for a 24-hour min_interval", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, extDisc("find", 24*time.Hour), rbTask("label", "x"))
		h.d.markHanded("find", h.now)
		h.now = h.now.Add(10 * time.Minute)
		id := h.call("find", "")
		h.take(false, false, false)
		h.wantCall(id, CallHeld, CallMinInterval)
		h.now = h.now.Add(24*time.Hour - 5*time.Minute)
		h.take(false, false, false)
		h.step(false, false)
		h.wantCall(id, CallStarted, "")
		h.now = h.now.Add(time.Hour)
		h.d.pruneCalls(h.now)
		h.wantCall(id, CallStarted, "")
		f.end(t, h, StatusDone)
		h.wantCall(id, CallDone, "")
	})
	t.Run("a task waiting for the next day", func(t *testing.T) {
		h, _ := newFakeHarness(t, 50, extTask("fix", time.Minute))
		id := h.call("fix", "")
		h.take(false, false, false)
		h.wantCall(id, CallFired, "")
		h.now = h.now.Add(30 * time.Hour)
		h.d.pruneCalls(h.now)
		h.wantCall(id, CallFired, "")
	})
	t.Run("a discovery waiting for the slot", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
		h.queue("label", "")
		h.step(false, false)
		id := h.call("find", "")
		h.take(false, false, false)
		h.step(false, false)
		h.wantCall(id, CallFired, "")
		h.now = h.now.Add(25 * time.Hour)
		h.d.pruneCalls(h.now)
		h.wantCall(id, CallFired, "")
		f.end(t, h, StatusDone)
		h.wantCall(id, CallStarted, "")
	})
	t.Run("a task whose entry does not read is cut off", func(t *testing.T) {
		// ADR-0007: a call taken always ends; an entry that is there but
		// does not read follows nothing.
		h, _ := newFakeHarness(t, 50, extTask("fix", time.Minute))
		id := h.call("fix", "")
		h.take(false, false, false)
		s := h.wantCall(id, CallFired, "")
		if err := os.WriteFile(filepath.Join(h.d.Ledger.Dir, s.EntryID, "entry.json"), []byte("[]"), 0o600); err != nil {
			t.Fatal(err)
		}
		h.now = h.now.Add(25 * time.Hour)
		h.take(false, false, false)
		h.d.pruneCalls(h.now)
		h.wantCall(id, CallDropped, CallLost)
	})
	t.Run("an end state is final", func(t *testing.T) {
		h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
		id := h.call("find", "")
		h.take(false, false, false)
		h.step(false, false)
		h.d.mu.Lock()
		_ = h.d.setCalls([]string{id}, CallDropped, CallLost, nil)
		h.d.mu.Unlock()
		f.end(t, h, StatusDone)
		h.wantCall(id, CallDropped, CallLost)
	})
}

// A call written more than a minute before it is taken is an old signal,
// refused (design §27.5, judgment 0); one within the minute is judged.
func TestAStaleCallIsRefused(t *testing.T) {
	h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	old, _ := NewCallID()
	if err := WriteCall(h.dir, old, Call{Runbook: "find", At: h.now.Add(-72 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	h.take(false, false, false)
	h.step(false, false)
	h.wantCall(old, CallRefused, CallStale)
	if len(f.started) != 0 {
		t.Fatal("an old call started a run")
	}
	fresh, _ := NewCallID()
	if err := WriteCall(h.dir, fresh, Call{Runbook: "find", At: h.now.Add(-50 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	h.take(false, false, false)
	h.wantCall(fresh, CallFired, "")
}

// The caller's tag is recorded, never handed to the child (design §27.8).
func TestTheTagNeverReachesTheChild(t *testing.T) {
	h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	h.call("find", "tag-watcher.1")
	h.take(false, false, false)
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatal("not started")
	}
	b, err := os.ReadFile(filepath.Join(RunsDir(h.dir), f.started[0].RunID, SpecFile))
	if err != nil {
		t.Fatal(err)
	}
	if spec, _ := json.Marshal(f.started[0]); strings.Contains(string(b), "tag-watcher") || strings.Contains(string(spec), "tag-watcher") {
		t.Fatalf("the tag reached the child: %s", b)
	}
	if !h.ev.has("fired-calls find tag-watcher.1 1") || !h.ev.has("fired external find") {
		t.Fatalf("%v", h.ev.lines)
	}
}

// A file that is not a call — a link, extra fields, a bad tag, too
// large — is refused as unreadable, with no answer written.
func TestCallsThatDoNotRead(t *testing.T) {
	h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	dir := CallsDir(h.dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(h.dir, "elsewhere")
	_ = os.WriteFile(target, []byte(`{"runbook":"find","at":"2026-11-30T10:00:00Z"}`), 0o600)
	_ = os.Symlink(target, filepath.Join(dir, "0000000000000001.call"))
	for id, body := range map[string]string{
		"0000000000000002": `{"runbook":"find","at":"2026-11-30T10:00:00Z","body":"do this"}`,
		"0000000000000003": `{"runbook":"find","source":"Bad Tag","at":"2026-11-30T10:00:00Z"}`,
		"0000000000000004": `{"runbook":"find","at":"2026-11-30T10:00:00Z","x":"` + strings.Repeat("a", 1100) + `"}`,
		"0000000000000005": `{"runbook":"find"}`,
		// Free text in the runbook's place never reaches telemetry.
		"0000000000000006": `{"runbook":"\u001b]0;x\u0007 any text here","at":"2026-11-30T10:00:00Z"}`,
	} {
		_ = os.WriteFile(filepath.Join(dir, id+".call"), []byte(body), 0o600)
	}
	_ = os.WriteFile(filepath.Join(dir, "not-an-id.call"), []byte(`{"runbook":"find","at":"2026-11-30T10:00:00Z"}`), 0o600)
	h.take(false, false, false)
	n := 0
	for _, l := range h.ev.lines {
		if strings.Contains(l, "refused unreadable") {
			n++
		}
	}
	if n != 6 || h.d.Running("find") {
		t.Fatalf("%d unreadable: %v", n, h.ev.lines)
	}
	for _, l := range h.ev.lines {
		if strings.Contains(l, "any text") {
			t.Fatalf("free text reached the events: %q", l)
		}
	}
	for _, id := range []string{"0000000000000001", "0000000000000002", "0000000000000006"} {
		if _, ok, _ := ReadCallState(h.dir, id); ok {
			t.Fatalf("%s was answered", id)
		}
		// Not a call: not kept either, so a restart does not answer it
		// (design §27.4).
		if _, err := os.Lstat(filepath.Join(dir, id+".taken")); err == nil {
			t.Fatalf("%s.taken was kept", id)
		}
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("removing the link removed what it led to")
	}
	// A directory that cannot be removed stays, and is not answered at
	// the next start either.
	full := filepath.Join(dir, "0000000000000007.call")
	if err := os.MkdirAll(filepath.Join(full, "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	h.take(false, false, false)
	h.d.settleCallsAtStart()
	for _, id := range []string{"0000000000000002", "0000000000000007"} {
		if _, ok, _ := ReadCallState(h.dir, id); ok {
			t.Fatalf("%s was answered at the next start", id)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "not-an-id.call")); err != nil {
		t.Fatal("a file not named as a call was taken")
	}
}

// Only one of the caller's withdrawal and the worker's taking succeeds.
func TestWithdrawingACall(t *testing.T) {
	h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	id := h.call("find", "")
	if !WithdrawCall(h.dir, id) {
		t.Fatal("not withdrawn")
	}
	h.take(false, false, false)
	if _, ok, _ := ReadCallState(h.dir, id); ok || h.d.Running("find") {
		t.Fatal("a withdrawn call was taken")
	}
	id = h.call("find", "")
	h.take(false, false, false)
	if WithdrawCall(h.dir, id) {
		t.Fatal("a call taken was withdrawn")
	}
}

// More than MaxPendingCalls waiting: the caller is refused.
func TestTooManyCalls(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < MaxPendingCalls; i++ {
		id, _ := NewCallID()
		if err := WriteCall(dir, id, Call{Runbook: "find", At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	id, _ := NewCallID()
	if err := WriteCall(dir, id, Call{Runbook: "find", At: time.Now()}); err != ErrTooManyCalls {
		t.Fatalf("got %v", err)
	}
}

// A call that comes in the tick the worker notices a sleep is held, not
// started as if awake: it is judged after the scheduler raised the wake
// gate (design §27.5, §27.6).
func TestACallAtWakingIsHeld(t *testing.T) {
	h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	_ = WriteDesired(h.dir, Running, time.Now())
	var mu sync.Mutex
	var offset time.Duration
	jump, id := false, ""
	r := &Runner{Dir: h.dir, Dispatch: h.d, Now: func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		if jump && id == "" {
			// The call lands before this tick's scheduler sees the gap,
			// written on the clock after the sleep.
			id, _ = NewCallID()
			_ = WriteCall(h.dir, id, Call{Runbook: "find", At: time.Now().Add(time.Hour)})
			offset = time.Hour
		}
		return time.Now().Add(offset)
	}}
	runFor(t, r, func(_ chan<- time.Time, sig chan<- os.Signal) {
		waitFor(t, func() bool { _, err := ReadHeartbeat(h.dir); return err == nil })
		mu.Lock()
		jump = true
		mu.Unlock()
		waitFor(t, func() bool {
			mu.Lock()
			defer mu.Unlock()
			if id == "" {
				return false
			}
			_, ok, _ := ReadCallState(h.dir, id)
			return ok
		})
		// The heartbeat says what is held (design §27.9).
		waitFor(t, func() bool {
			hb, _ := ReadHeartbeat(h.dir)
			return len(hb.HeldCalls) == 1 && hb.HeldCalls[0].String() == "find (waking, 1 call(s))"
		})
		sig <- syscall.SIGTERM
	})
	mu.Lock()
	defer mu.Unlock()
	s, _, _ := ReadCallState(h.dir, id)
	if s.Status != CallHeld || s.Reason != CallWaking || len(f.started) != 0 {
		t.Fatalf("%+v, %d started", s, len(f.started))
	}
}

// A dispatcher's held calls are reported in order with their reason.
func TestHeldCallsAreSaid(t *testing.T) {
	h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), extDisc("scan", time.Minute), rbTask("label", "x"))
	h.call("scan", "")
	h.call("find", "")
	h.take(true, false, false)
	if got := joinHeld(h.d.HeldCalls()); got != "find (waking, 1 call(s))|scan (waking, 1 call(s))" {
		t.Fatal(got)
	}
}

// Entries of other kinds, however many, do not hide a call (design
// §27.17): the directory is read whole.
func TestManyEntriesDoNotHideACall(t *testing.T) {
	h, _ := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	dir := CallsDir(h.dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5000; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%016x.state", i+1)), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for i := 0; i < 20; i++ {
		ids = append(ids, h.call("find", ""))
	}
	if n := PendingCalls(h.dir); n != 20 {
		t.Fatalf("%d pending, want 20", n)
	}
	h.take(false, false, false)
	for _, id := range ids {
		if _, ok, _ := ReadCallState(h.dir, id); !ok {
			t.Fatalf("%s was not taken", id)
		}
	}
}

// A call held at a wake starts once, when the Mac has been awake 60 s,
// and a sleep again starts the count again (design §27.6). The scheduler
// gives the gate, as in the worker's tick.
func TestACallHeldAtWakingStartsOnceAfterTheGate(t *testing.T) {
	h, f := newFakeHarness(t, 50, extDisc("find", time.Minute), rbTask("label", "x"))
	s := &Scheduler{Loc: time.UTC, State: &State{}, Dispatch: h.d}
	c := start()
	tick := func() {
		h.now = c.wall
		s.Tick(c.wall, c.mono, false)
		h.take(s.Waking(), false, false)
		h.step(false, false)
	}
	tick()
	c.awake(time.Second)
	tick()
	c.sleep(time.Hour)
	c.awake(time.Second)
	h.now = c.wall
	s.Tick(c.wall, c.mono, false)
	id := h.call("find", "")
	h.take(s.Waking(), false, false)
	h.step(false, false)
	h.wantCall(id, CallHeld, CallWaking)
	for i := 0; i < 70; i++ {
		c.awake(time.Second)
		tick()
		if i == 57 && len(f.started) != 0 {
			t.Fatal("started inside the gate")
		}
	}
	if len(f.started) != 1 {
		t.Fatalf("%d started, want 1", len(f.started))
	}
	h.wantCall(id, CallStarted, "")
	f.end(t, h, StatusDone)
	h.wantCall(id, CallDone, "")

	c.sleep(time.Hour)
	c.awake(time.Second)
	tick()
	again := h.call("find", "")
	h.take(s.Waking(), false, false)
	h.wantCall(again, CallHeld, CallWaking)
	for i := 0; i < 30; i++ {
		c.awake(time.Second)
		tick()
	}
	if len(f.started) != 1 {
		t.Fatal("a sleep did not start the count again")
	}
}

// A time fire only recorded (paused) is not handed on, so it does not
// count for min_interval (design §27.5).
func TestAPausedTimeDoesNotCountForMinInterval(t *testing.T) {
	h, _ := newFakeHarness(t, 50, extDisc("find", 10*time.Minute), rbTask("label", "x"))
	s := &Scheduler{Schedules: []Schedule{{Name: "find", Every: time.Minute, Kind: KindTime}}, Loc: time.UTC, State: &State{}, Dispatch: h.d}
	c := start()
	fired := 0
	for i := 0; i < 180; i++ {
		f, _, _ := s.Tick(c.wall, c.mono, true)
		fired += len(f)
		c.awake(time.Second)
	}
	if fired == 0 {
		t.Fatal("no time came due while paused")
	}
	h.now = c.wall
	h.d.mu.Lock()
	_, handed := h.d.handed["find"]
	h.d.mu.Unlock()
	if handed {
		t.Fatal("a paused time was counted as handed")
	}
	id := h.call("find", "")
	h.take(false, false, false)
	h.wantCall(id, CallFired, "")
}
