package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeWorker answers calls as the worker would, on the caller's sleeps:
// script[i] is what it does at the i-th sleep. A live worker beats on
// every sleep unless it is silent.
type fakeWorker struct {
	t      *testing.T
	tc     *tableCase
	sleeps int
	silent bool
	script map[int]func(fw *fakeWorker)
	id     string
}

func newFakeWorker(t *testing.T, row string) *fakeWorker {
	fw := &fakeWorker{t: t, tc: setup(t, row), script: map[int]func(*fakeWorker){}}
	if row == "by hand" {
		// A worker run by hand beats as the lock's holder.
		fw.beat()
	}
	prev := fw.tc.c.Sleep
	fw.tc.c.Sleep = func(d time.Duration) {
		prev(d)
		fw.sleeps++
		if !fw.silent && (fw.tc.l.svc.PID > 0 || row == "by hand") {
			fw.beat()
		}
		if f := fw.script[fw.sleeps]; f != nil {
			f(fw)
		}
	}
	return fw
}

// beat writes the running worker's heartbeat at the caller's clock.
func (fw *fakeWorker) beat() {
	hb := Heartbeat{PID: fw.tc.l.svc.PID, At: fw.tc.c.Now(), Version: "v0.2.0", Desired: Running}
	if hb.PID == 0 {
		h, _ := Held(fw.tc.dir)
		hb.PID, hb.Start = h.PID, h.Start
	}
	_ = WriteHeartbeat(fw.tc.dir, hb)
}

// take takes the call waiting, as the worker's rename does.
func (fw *fakeWorker) take() {
	fw.t.Helper()
	dir := CallsDir(fw.tc.dir)
	for _, n := range callNames(fw.tc.dir, ".call") {
		if id, ok := strings.CutSuffix(n, ".call"); ok {
			if err := os.Rename(filepath.Join(dir, n), filepath.Join(dir, id+".taken")); err != nil {
				fw.t.Fatal(err)
			}
			fw.id = id
			return
		}
	}
	fw.t.Fatal("no call to take")
}

func (fw *fakeWorker) answer(status, reason string) {
	fw.t.Helper()
	if fw.id == "" {
		fw.take()
	}
	b := `{"id":"` + fw.id + `","runbook":"find","status":"` + status + `","reason":"` + reason + `","run_id":"r1"}`
	if err := writeAtomic(filepath.Join(CallsDir(fw.tc.dir), fw.id+".state"), []byte(b), 0o600); err != nil {
		fw.t.Fatal(err)
	}
}

func (fw *fakeWorker) at(sleep int, f func(*fakeWorker)) *fakeWorker {
	fw.script[sleep] = f
	return fw
}

func (fw *fakeWorker) fire(req FireRequest) FireResult {
	fw.t.Helper()
	if req.Runbook == "" {
		req.Runbook = "find"
	}
	r, err := fw.tc.c.Fire(req)
	if err != nil {
		fw.t.Fatal(err)
	}
	return r
}

// Without --wait: the answer decides the exit code (design §27.7).
func TestFireAnswers(t *testing.T) {
	for _, tc := range []struct {
		status, reason string
		code           int
	}{
		{CallFired, "", FireOK},
		{CallHeld, CallWaking, FireOK},
		{CallFolded, "", FireOK},
		{CallRefused, CallNotExternal, FireRefused},
		{CallDropped, CallNoSet, FireStopped},
	} {
		fw := newFakeWorker(t, "running")
		fw.at(1, func(fw *fakeWorker) { fw.answer(tc.status, tc.reason) })
		r := fw.fire(FireRequest{Source: "watcher"})
		if r.Code != tc.code || r.ID != fw.id || !strings.Contains(r.Line, tc.status) || !strings.HasPrefix(r.Line, "call "+fw.id+" find: ") {
			t.Errorf("%s: %+v", tc.status, r)
		}
		if !fw.tc.called("kill SIGUSR1") {
			t.Error("the worker was not signalled")
		}
		c, err := readCallFile(filepath.Join(CallsDir(fw.tc.dir), fw.id+".taken"))
		if err != nil || c.Runbook != "find" || c.Source != "watcher" || c.At.IsZero() {
			t.Errorf("the call written: %+v %v", c, err)
		}
	}
}

// With --wait the call is followed to its end (design §27.7).
func TestFireWaits(t *testing.T) {
	for _, tc := range []struct {
		status string
		code   int
	}{
		{CallDone, FireOK},
		{CallFailed, FireFailed},
		{CallStopped, FireStopped},
		{CallDropped, FireStopped},
	} {
		fw := newFakeWorker(t, "running")
		fw.at(1, func(fw *fakeWorker) { fw.answer(CallHeld, CallWaking) })
		fw.at(10, func(fw *fakeWorker) { fw.answer(CallStarted, "") })
		fw.at(100, func(fw *fakeWorker) { fw.answer(tc.status, "") })
		r := fw.fire(FireRequest{Wait: true})
		if r.Code != tc.code || r.State.Status != tc.status || !strings.Contains(r.Line, "run r1") {
			t.Errorf("%s: %+v", tc.status, r)
		}
	}
}

func TestFireWaitsUpToTheTimeout(t *testing.T) {
	fw := newFakeWorker(t, "running")
	fw.at(1, func(fw *fakeWorker) { fw.answer(CallStarted, "") })
	r := fw.fire(FireRequest{Wait: true, Timeout: time.Minute})
	if r.Code != FireNoAnswer || !strings.Contains(r.Line, "still not ended after 1m0s") {
		t.Fatalf("%+v", r)
	}
}

// A worker that stops responding while the caller waits ends the wait
// after 30 s (design §27.7).
func TestFireStopsWaitingForAWorkerThatStopsResponding(t *testing.T) {
	fw := newFakeWorker(t, "running")
	fw.at(1, func(fw *fakeWorker) { fw.answer(CallStarted, ""); fw.silent = true })
	r := fw.fire(FireRequest{Wait: true})
	if r.Code != FireNoAnswer || !strings.Contains(r.Line, "stopped responding") {
		t.Fatalf("%+v", r)
	}
	// Heartbeat 10 s stale, then 30 s unresponsive, checked every 5 s.
	if fw.sleeps > 4+60 {
		t.Fatalf("waited %d polls", fw.sleeps)
	}
}

// No answer in 5 s: the call is taken back if the worker had not taken
// it; one it took and did not answer ends with 6 (design §27.4, step 7).
func TestFireWithoutAnAnswer(t *testing.T) {
	fw := newFakeWorker(t, "running")
	r := fw.fire(FireRequest{})
	if r.Code != FireRefused || !strings.Contains(r.Line, "taken back") || PendingCalls(fw.tc.dir) != 0 {
		t.Fatalf("%+v", r)
	}
	fw = newFakeWorker(t, "running")
	fw.at(1, func(fw *fakeWorker) { fw.take() })
	r = fw.fire(FireRequest{})
	if r.Code != FireNoAnswer || !strings.Contains(r.Line, "did not answer") {
		t.Fatalf("%+v", r)
	}
	// Taken just as the caller gave up: the answer is still read.
	fw = newFakeWorker(t, "running")
	fw.at(20, func(fw *fakeWorker) { fw.take() })
	fw.at(21, func(fw *fakeWorker) { fw.answer(CallFired, "") })
	if r = fw.fire(FireRequest{}); r.Code != FireOK {
		t.Fatalf("%+v", r)
	}
}

// No worker to take the call: nothing is written (design §27.4, step 3).
func TestFireWithNoWorker(t *testing.T) {
	for _, row := range []string{"unregistered", "stopped", "not responding", "restart wait"} {
		fw := newFakeWorker(t, row)
		r := fw.fire(FireRequest{})
		if r.Code != FireRefused || !strings.HasPrefix(r.Line, "not called: ") || PendingCalls(fw.tc.dir) != 0 || r.ID != "" {
			t.Errorf("%s: %+v", row, r)
		}
	}
	// One just starting, and one run by hand, take calls.
	for _, row := range []string{"starting", "by hand"} {
		fw := newFakeWorker(t, row)
		fw.at(1, func(fw *fakeWorker) { fw.answer(CallFired, "") })
		if r := fw.fire(FireRequest{}); r.Code != FireOK {
			t.Errorf("%s: %+v", row, r)
		}
	}
}

func TestFireWithTooManyCalls(t *testing.T) {
	fw := newFakeWorker(t, "running")
	for i := 0; i < MaxPendingCalls; i++ {
		id, _ := NewCallID()
		_ = WriteCall(fw.tc.dir, id, Call{Runbook: "find", At: time.Now()})
	}
	r := fw.fire(FireRequest{})
	if r.Code != FireRefused || !strings.Contains(r.Line, CallTooMany) {
		t.Fatalf("%+v", r)
	}
}

// status names the calls the worker holds, from its heartbeat (design
// §27.9).
func TestStatusNamesHeldCalls(t *testing.T) {
	tc := setup(t, "running")
	if err := WriteHeartbeat(tc.dir, Heartbeat{PID: 4242, At: tc.now, Version: "v0.2.0", Desired: Running,
		HeldCalls: []HeldCall{{Runbook: "find", Reason: CallWaking, Starts: 1, Calls: 2}}}); err != nil {
		t.Fatal(err)
	}
	if r := tc.c.Status().String(); !strings.Contains(r, "held: find (waking, 2 call(s))") {
		t.Fatal(r)
	}
}
