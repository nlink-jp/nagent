package worker

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// sentences are what status prints of the conditions.
func sentences(cs []Condition) string {
	var out []string
	for _, c := range cs {
		if t := c.Text(); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

func joinHeld(hs []HeldCall) string {
	var out []string
	for _, h := range hs {
		out = append(out, h.String())
	}
	return strings.Join(out, "|")
}

// The /worker screen and status show the calls held by the running worker
// only, those of a worker from before HeldCall too (design §27.9, §31.4).
func TestHeldLinesAreTheRunningWorkers(t *testing.T) {
	hb := Heartbeat{HeldCalls: []HeldCall{{Runbook: "find", Reason: CallWaking, Starts: 1, Calls: 2}}}
	if got := strings.Join((View{Current: true, Heartbeat: hb}).HeldLines(), "; "); got != "find (waking, 2 call(s))" {
		t.Fatal(got)
	}
	if got := (View{Current: true, Heartbeat: Heartbeat{OldHeldCalls: []string{"fix (paused, 1 call(s))"}}}).HeldLines(); len(got) != 1 {
		t.Fatal(got)
	}
	if got := (View{Heartbeat: hb}).HeldLines(); got != nil {
		t.Fatalf("an earlier worker's: %q", got)
	}
}

func condOf(cs []Condition, code string) *Condition {
	for i := range cs {
		if cs[i].Code == code {
			return &cs[i]
		}
	}
	return nil
}

// Every code has a known level, and a sentence unless status says it on a
// line of its own.
func TestEveryConditionHasALevelAndASentence(t *testing.T) {
	elsewhere := map[string]bool{CondNoRunbooks: true, CondInputsUndone: true}
	subject := map[string][]string{CondLimitReached: {LimitTokens, LimitRuns, LimitEvaluations}, CondCountUnreadable: {LimitTokens, LimitRuns, LimitEvaluations}}
	for _, code := range ConditionCodes() {
		names := subject[code]
		if names == nil {
			names = []string{"label"}
		}
		for _, n := range names {
			c := newCondition(code).on(SubjectRunbook, n).saying("why")
			if c.Level != LevelProblem && c.Level != LevelWaiting && c.Level != LevelInfo {
				t.Errorf("%s: level %q", code, c.Level)
			}
			got := c.Text()
			if elsewhere[code] != (got == "") {
				t.Errorf("%s: %q", code, got)
			}
			if got == code+" "+n+" why" {
				t.Errorf("%s has no sentence of its own", code)
			}
		}
	}
	// One of a newer worker is still said.
	if got := (Condition{Code: "from_later", Detail: "x"}).Text(); got != "from_later x" {
		t.Fatal(got)
	}
}

func TestSinceIsKeptWhileAConditionHolds(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	at := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	unconf := newCondition(CondRunbookUnconfirmed).on(SubjectRunbook, "a")
	missing := newCondition(CondBinaryMissing)
	s := newSinceTracker(nil)
	s.tick(at(0), []Condition{unconf, missing}, true)
	got := s.tick(at(1), []Condition{unconf, missing}, true)
	if !got[0].Since.Equal(at(0)) || !got[1].Since.Equal(at(0)) {
		t.Fatalf("%+v", got)
	}
	// A tick that did not judge the set: its conditions stay, the rest is
	// judged as ever.
	got = s.tick(at(2), nil, false)
	if len(got) != 1 || got[0].Code != CondRunbookUnconfirmed || !got[0].Since.Equal(at(0)) {
		t.Fatalf("%+v", got)
	}
	// Gone, then back: a new time.
	s.tick(at(3), nil, true)
	got = s.tick(at(4), []Condition{unconf}, true)
	if !got[0].Since.Equal(at(4)) {
		t.Fatalf("%+v", got)
	}
	// The next worker takes each group over on the first tick it judges.
	n := newSinceTracker([]Condition{{Code: CondBinaryMissing, Since: at(1)}, got[0]})
	if got := n.tick(at(9), []Condition{missing}, false); len(got) != 1 || !got[0].Since.Equal(at(1)) {
		t.Fatalf("%+v", got)
	}
	if got := n.tick(at(10), []Condition{unconf}, true); !got[0].Since.Equal(at(4)) {
		t.Fatalf("%+v", got)
	}
	n.tick(at(11), nil, true)
	if got := n.tick(at(12), []Condition{unconf, missing}, true); !got[0].Since.Equal(at(12)) || !got[1].Since.Equal(at(12)) {
		t.Fatalf("taken over twice: %+v", got)
	}
}

func TestConditionsAreBounded(t *testing.T) {
	var in []Condition
	for range maxConditions + 5 {
		in = append(in, newCondition(CondTelemetry).saying(strings.Repeat("é", 2000)))
	}
	out, cut := boundConditions(in)
	if !cut || len(out) != maxConditions || len(out[0].Detail) > ShortDetail+3 || !strings.HasSuffix(out[0].Detail, "é…") {
		t.Fatalf("%v %d %d", cut, len(out), len(out[0].Detail))
	}
	// One long error is whole: status prints it.
	if out, cut := boundConditions(in[:1]); cut || out[0].Detail != in[0].Detail {
		t.Fatalf("%v %d", cut, len(out[0].Detail))
	}
}

// A limit is told while the worker is paused too, and a count that could
// not be read stays unknown all day, not only on the tick that found it
// (design §31.4).
func TestTheDaysConditionsWhilePausedAndAfterAnUnreadableCount(t *testing.T) {
	h, _ := newFakeHarness(t, 1, rbTask("label", "x"))
	if err := writeDayCount(filepath.Join(h.dir, runsTodayFile), "runs", dayCount{Day: h.now.Format("2006-01-02"), N: 1}); err != nil {
		t.Fatal(err)
	}
	c := condOf(h.d.Step(h.now, h.awake, true, false).Conditions, CondLimitReached)
	if c == nil || c.Subject.Name != LimitRuns || val(c.Values.Used) != 1 || val(c.Values.Max) != 1 {
		t.Fatalf("%+v", c)
	}
	if err := os.WriteFile(filepath.Join(h.dir, runsTodayFile), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		cs := h.d.Step(h.now, h.awake, false, false).Conditions
		if c := condOf(cs, CondCountUnreadable); c == nil || c.Subject.Name != LimitRuns || condOf(cs, CondLimitReached) != nil {
			t.Fatalf("tick %d: %+v", i, cs)
		}
	}
	if _, runs, _ := ReadDayCounts(h.dir, h.now); !runs.Unreadable {
		t.Fatalf("a made-up count is given as the day's: %+v", runs)
	}
	h.now = h.now.Add(24 * time.Hour)
	if cs := h.d.Step(h.now, h.awake, true, false).Conditions; condOf(cs, CondCountUnreadable) != nil || condOf(cs, CondLimitReached) != nil {
		t.Fatalf("the next day: %+v", cs)
	}
}

// Another process's change is counted on the next tick without a signal,
// and an entry says whom it waits for (design §31.4, §31.6).
func TestTheLedgerIsCountedWhenItsMarkMoves(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	h.step(true, false)
	other, err := ledger.Open(filepath.Join(h.dir, "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Add(ledger.New{Runbook: "label", Body: "b", RunbookHash: "h-label", MaxAttempts: 1, State: ledger.Review}); err != nil {
		t.Fatal(err)
	}
	h.step(true, false)
	lc, n, lim := h.d.View(h.now)
	mark, _ := other.Mark()
	if lc == nil || lc.Counts[ledger.Review] != 1 || lc.WaitingFor[WaitsForOperator] != 1 || lc.Counted != mark || mark == "" || *n != 1 || lim.Runs != 50 {
		t.Fatalf("%+v %v %+v mark %q", lc, n, lim, mark)
	}
	// An entry the worker itself just moved is in neither count until the
	// ledger is read again: both are of one moment.
	for id, e := range h.d.index {
		e.State = ledger.Queued
		h.d.index[id] = e
	}
	if lc, _, _ := h.d.View(h.now); lc.Counts[ledger.Review] != 1 || lc.WaitingFor[WaitsForOperator] != 1 {
		t.Fatalf("the counts are of two moments: %+v", lc)
	}
}

// No set yet is not a broken one (design §31.3).
func TestNoRunbookSetIsNotAProblem(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	for err, code := range map[error]string{ErrNoRunbookSet: CondNoRunbookSet, errors.New("bad"): CondSetNotInUse} {
		d := h.dispatcher(h.d.Ledger)
		d.Load = func() (*runbook.Set, error) { return nil, err }
		_, conds := d.Init()
		v := d.Step(h.now, h.awake, false, false)
		if len(conds) != 0 || v.SetJudged || condOf(v.Conditions, code) == nil {
			t.Fatalf("%v: %+v %+v", err, conds, v)
		}
	}
}

type dayRec struct {
	recEvents
	mu   sync.Mutex
	days []string
}

func (d *dayRec) WorkerDay(date string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.days = append(d.days, date)
}

// The worker says each local day it wrote on, at its start and when the
// day changes (design §31.9).
func TestTheWorkerMarksEachDay(t *testing.T) {
	dir := t.TempDir()
	_ = WriteDesired(dir, Running, time.Now())
	var add atomic.Int64
	ev := &dayRec{}
	days := func() string {
		ev.mu.Lock()
		defer ev.mu.Unlock()
		return strings.Join(ev.days, " ")
	}
	start := time.Date(2026, 12, 20, 23, 0, 0, 0, time.Local)
	r := &Runner{Dir: dir, Events: ev, Now: func() time.Time { return start.Add(time.Duration(add.Load())) }}
	runFor(t, r, func(_ chan<- time.Time, sig chan<- os.Signal) {
		waitFor(t, func() bool { _, err := ReadHeartbeat(dir); return err == nil })
		if got := days(); got != "2026-12-20" {
			t.Errorf("%q", got)
		}
		add.Store(int64(2 * time.Hour))
		waitFor(t, func() bool { return days() == "2026-12-20 2026-12-21" })
		sig <- syscall.SIGTERM
	})
}
