package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/runbook"
)

const helperEnv = "NAGENT_WORKER_TEST_HELPER"

// TestMain re-enters the test binary as a worker's child: the real
// process boundary the design's tests ask for (F12).
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) != "" {
		os.Exit(helperChild())
	}
	os.Exit(m.Run())
}

// helperChild plays a child by the runbook body: done, fail, noresult,
// term (ends on SIGTERM), hang (ignores SIGTERM, with a grandchild in a
// group of its own), donehang (reports done, then hangs), report.
func helperChild() int {
	specPath := os.Args[len(os.Args)-1]
	runDir := filepath.Dir(specPath)
	var spec Spec
	b, err := os.ReadFile(specPath)
	if err != nil || json.Unmarshal(b, &spec) != nil {
		return 9
	}
	in, _ := readAllStdin()
	_ = os.WriteFile(filepath.Join(runDir, "seen"), []byte(strconv.Itoa(os.Getpid())+"\n"+in), 0o600)
	grandchild := func() {
		c := exec.Command("/bin/sleep", "60")
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		_ = c.Start()
		t, _ := proctree.Snapshot()
		d, _ := json.Marshal(t.Descendants(os.Getpid()))
		_ = os.WriteFile(filepath.Join(runDir, DescendantsFile), d, 0o600)
	}
	switch spec.Body {
	case "done":
		_ = WriteResult(runDir, Result{Status: StatusDone, Summary: "ok"})
	case "fail":
		return 3
	case "noresult":
	case "term":
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGTERM)
		<-c
	case "hang", "donehang":
		if spec.Body == "donehang" {
			_ = WriteResult(runDir, Result{Status: StatusDone, Summary: "ok"})
		}
		signal.Ignore(syscall.SIGTERM)
		grandchild()
		time.Sleep(time.Hour)
	case "bg":
		// A shell command that puts something in the background and
		// exits at once, recorded the moment it starts, as the real
		// child's shell tool does (C2).
		rec := NewDescendants(runDir)
		c := exec.Command("/bin/sh", "-c", "/bin/sleep 65 & echo $! > "+filepath.Join(runDir, "bgpid"))
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if c.Start() == nil {
			rec.Add(c.Process.Pid)
			_ = c.Wait()
		}
	case "report":
		// One for a runbook outside feeds first, so the check on ingest
		// meets it before the count does.
		bad, _ := json.Marshal(ledger.Submission{Runbook: "other", Key: "x", Body: "b"})
		_ = AppendTask(runDir, bad)
		for i := 1; i <= 3; i++ {
			s, _ := json.Marshal(ledger.Submission{Runbook: "label", Key: fmt.Sprintf("k%d", i), Title: "t", Body: "b"})
			_ = AppendTask(runDir, s)
		}
	}
	return 0
}

func readAllStdin() (string, error) {
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			return b.String(), nil
		}
	}
}

type runEvents struct {
	mu    sync.Mutex
	lines []string
	calls [][2]int // the inputs and their bytes of each trigger.call
}

func (e *runEvents) add(f string, a ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lines = append(e.lines, fmt.Sprintf(f, a...))
}
func (e *runEvents) TriggerFired(f Fire, rb, cause string) {
	e.add("fired %s %s %s %s", f.Kind, rb, cause, f.Outcome)
	if len(f.Calls) > 0 {
		e.add("fired-calls %s %s %d", rb, f.Source, len(f.Calls))
	}
}
func (e *runEvents) TriggerMissed(m Missed) { e.add("missed %s %s", m.Schedule, m.Reason) }
func (e *runEvents) RunStart(r RunInfo) {
	e.add("start %s %s", r.Runbook, r.EntryID)
	e.add("cleared %s %s", r.EntryID, r.ClearedBy)
}
func (e *runEvents) RunEnd(r RunInfo, outcome, reason string, _ time.Duration, missing int) {
	e.add("end %s %s %s", r.Runbook, outcome, reason)
	e.add("tokens %d denials %d", r.Tokens, r.Denials)
}
func (e *runEvents) LedgerState(id, rb, from, to, reason string, attempts int) {
	e.add("ledger %s %s>%s %s", rb, from, to, reason)
}
func (e *runEvents) DiscoveryResult(rb, runID string, rep, acc, dup, drop, disabled int) {
	e.add("discovery %s %d %d %d %d", rb, rep, acc, dup, drop)
	if disabled > 0 {
		e.add("disabled %s %d", rb, disabled)
	}
}
func (e *runEvents) IntakeEvaluation(id, rb, evaluator, verdict, code, set string, try int) {
	e.add("intake %s %s %s %s %d", id, evaluator, verdict, code, try)
}
func (e *runEvents) BudgetUsage(r RunInfo, u Usage, day, daily int64, stopped string) {
	e.add("usage %s %d day %d/%d %s", r.Runbook, u.Tokens, day, daily, stopped)
	e.add("usage-kind %s %q", r.RunID, r.Kind)
}

func (e *runEvents) BudgetExhausted(budget string, used, limit int64, unreadable bool) {
	e.add("exhausted %s %d/%d %v", budget, used, limit, unreadable)
}

func (e *runEvents) BreakerState(rb string, count, limit int, reason string, tripped bool) {
	if tripped {
		e.add("breaker %s %d tripped", rb, count)
		return
	}
	e.add("breaker %s %d %s", rb, count, reason)
}

func (e *runEvents) has(sub string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func testSet(project string, daily int, rbs ...runbook.Runbook) *runbook.Set {
	s := &runbook.Set{}
	s.Decl.Budget.DailyTokens, s.Decl.Budget.DailyRuns = 1000, daily
	for _, r := range rbs {
		r.Project = project
		if r.Hash == "" {
			r.Hash = "h-" + r.Name
		}
		if r.Awake == 0 {
			r.Awake = time.Minute
		}
		if r.Head.Budget.TokensPerRun == 0 {
			// Required of every runbook (design §11.6).
			r.Head.Budget.TokensPerRun = 100
		}
		if r.Attempts == 0 {
			r.Attempts = 1
		}
		if r.MaxTasks == 0 {
			r.MaxTasks = 2
		}
		s.Runbooks = append(s.Runbooks, r)
	}
	// Confirmed as they are, as after a save (design §14.13); a test of an
	// unconfirmed runbook removes its entry.
	s.Confirmed = map[string]runbook.Confirmation{}
	for _, r := range s.Runbooks {
		s.Confirmed[r.Name] = runbook.Confirmation{Fingerprint: r.Hash}
	}
	return s
}

func rbTask(name, body string) runbook.Runbook {
	return runbook.Runbook{Name: name, Body: body, Head: runbook.Head{Kind: runbook.KindTask}}
}

type harness struct {
	t      *testing.T
	dir    string
	d      *RunbookDispatcher
	ev     *runEvents
	set    *runbook.Set
	awake  time.Duration
	now    time.Time
	launch Launcher
}

func newHarness(t *testing.T, set *runbook.Set, launch Launcher) *harness {
	t.Helper()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	led, err := ledger.Open(filepath.Join(dir, "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, dir: dir, ev: &runEvents{}, set: set, now: time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local), launch: launch}
	h.d = h.dispatcher(led)
	h.d.Init()
	// Whatever a failing test leaves running is stopped.
	t.Cleanup(func() {
		if h.d != nil {
			h.d.mu.Lock()
			a := h.d.cur
			h.d.mu.Unlock()
			if a != nil {
				h.d.kill(a)
			}
		}
	})
	return h
}

func (h *harness) dispatcher(led *ledger.Store) *RunbookDispatcher {
	return &RunbookDispatcher{Dir: h.dir, Ledger: led, Events: h.ev, Now: func() time.Time { return h.now },
		Launch: h.launch, Load: func() (*runbook.Set, error) { return h.set, nil }}
}

func (h *harness) step(paused, upgrading bool) {
	h.d.Step(h.now, h.awake, paused, upgrading)
}

func (h *harness) queue(rb, body string) ledger.Entry { return h.queueN(rb, body, 1) }

// queueN queues an entry with attempts tries. A failure with a try left
// goes back to the queue and starts again on the same tick.
func (h *harness) queueN(rb, body string, attempts int) ledger.Entry {
	h.t.Helper()
	// As a discovered task gets there: under review, then approved.
	e, err := h.d.Ledger.Add(ledger.New{Runbook: rb, Body: body, RunbookHash: "h-" + rb, MaxAttempts: attempts, State: ledger.Review})
	if err != nil {
		h.t.Fatal(err)
	}
	hash := "h-" + rb
	if h.set != nil {
		if r, ok := h.set.Find(rb); ok {
			hash = r.Hash
		}
	}
	if e, err = h.d.Ledger.Decide(e.ID, ledger.Decision{Name: "operator", Approved: true}, hash); err != nil {
		h.t.Fatal(err)
	}
	h.d.Refresh()
	return e
}

func (h *harness) entry(id string) ledger.Entry {
	e, err := h.d.Ledger.Get(id)
	if err != nil {
		h.t.Fatal(err)
	}
	return e
}

// helperLauncher starts the test binary as the child.
func helperLauncher(t *testing.T) Launcher {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	l := ExecLauncher{Binary: self, Args: []string{"-test.run=^$"}, Env: []string{helperEnv + "=1"}}
	return l.Launch
}

// runUntilIdle steps until no child runs (real time passes).
func (h *harness) runUntilIdle() {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		h.step(false, false)
		if !h.d.Busy() && h.d.oldestQueuedLocked() == nil {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatal("the dispatcher did not settle in 20 s")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The development plan's criterion: each task runs in a new child
// process, given only its own text, on stdin.
func TestEachTaskRunsInANewProcess(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.launch = helperLauncher(t)
	h.set = testSet(h.dir, 50, rbTask("label", "done"))
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	a := h.queue("label", "TEXT-A")
	b := h.queue("label", "TEXT-B")
	h.runUntilIdle()
	seen := map[string]string{}
	for _, e := range []ledger.Entry{h.entry(a.ID), h.entry(b.ID)} {
		if e.State != ledger.Done || len(e.Runs) != 1 {
			t.Fatalf("%+v", e)
		}
		raw, err := os.ReadFile(filepath.Join(RunsDir(h.dir), e.Runs[0], "seen"))
		if err != nil {
			t.Fatal(err)
		}
		pid, text, _ := strings.Cut(string(raw), "\n")
		seen[pid] = text
	}
	if len(seen) != 2 {
		t.Fatalf("the two tasks ran in one process: %v", seen)
	}
	for pid, text := range seen {
		if pid == strconv.Itoa(os.Getpid()) || (text != "TEXT-A" && text != "TEXT-B") {
			t.Fatalf("pid %s saw %q", pid, text)
		}
	}
}

// A child that ignores SIGTERM past max_awake is killed with what it
// started (F4), and the entry fails as awake_cap.
func TestAwakeCapStopsAChildAndWhatItStarted(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.launch = helperLauncher(t)
	h.set = testSet(h.dir, 50, rbTask("label", "hang"))
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	e := h.queue("label", "")
	h.step(false, false)
	if !h.d.Busy() {
		t.Fatal("nothing started")
	}
	run := h.entry(e.ID).Runs[0]
	var desc []proctree.Proc
	waitFor(t, func() bool { desc = ReadDescendants(filepath.Join(RunsDir(h.dir), run)); return len(desc) > 0 })
	h.awake += 2 * time.Minute
	h.step(false, false) // SIGTERM, ignored
	h.awake += KillGrace + time.Second
	h.step(false, false) // SIGKILL and the descendants
	waitFor(t, func() bool { h.step(false, false); return !h.d.Busy() })
	tab, _ := proctree.Snapshot()
	for _, p := range desc {
		if tab.Alive(p) {
			t.Fatalf("a process the child started survived: %+v", p)
		}
	}
	got := h.entry(e.ID)
	if got.State != ledger.Failed || got.LastReason != ReasonAwakeCap {
		t.Fatalf("%+v", got)
	}
	if !h.ev.has("end label failed awake_cap") {
		t.Fatalf("%v", h.ev.lines)
	}
}

// F3, F9: a new worker stops what a killed one left — the child, its
// caffeinate and its grandchild — and settles the entry by its result.
func TestCleanupAtStartStopsLeftoversAndReadsTheResult(t *testing.T) {
	for _, body := range []string{"hang", "donehang"} {
		t.Run(body, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			self, _ := os.Executable()
			h.launch = ExecLauncher{Binary: self, Args: []string{"-test.run=^$"}, Env: []string{helperEnv + "=1"}}.Launch
			h.set = testSet(h.dir, 50, rbTask("label", body))
			h.d = h.dispatcher(h.d.Ledger)
			h.d.Init()
			e := h.queueN("label", "", 2)
			h.step(false, false)
			run := h.entry(e.ID).Runs[0]
			runDir := filepath.Join(RunsDir(h.dir), run)
			var desc []proctree.Proc
			waitFor(t, func() bool { desc = ReadDescendants(runDir); return len(desc) > 0 })
			child := proctree.Proc{PID: h.d.cur.proc.PID(), Start: h.d.cur.proc.Start()}
			cpid, cstart := h.d.cur.proc.Companion()
			// The worker dies here; a new one starts on the same state.
			next := h.dispatcher(h.d.Ledger)
			next.Cleanup()
			tab, _ := proctree.Snapshot()
			for _, p := range append(desc, child, proctree.Proc{PID: cpid, Start: cstart}) {
				if p.PID > 0 && tab.Alive(p) {
					t.Fatalf("%+v survived the cleanup", p)
				}
			}
			got := h.entry(e.ID)
			want := ledger.Queued // failed with an attempt left
			if body == "donehang" {
				want = ledger.Done // it reported done: not run twice
			}
			if got.State != want {
				t.Fatalf("%+v", got)
			}
		})
	}
}

// stop: SIGTERM, the child ends, the run is interrupted and requeued.
func TestStopAllInterrupts(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.launch = helperLauncher(t)
	h.set = testSet(h.dir, 50, rbTask("label", "term"))
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	e := h.queueN("label", "", 2)
	h.step(false, false)
	waitFor(t, func() bool {
		_, err := os.Stat(filepath.Join(RunsDir(h.dir), h.entry(e.ID).Runs[0], "seen"))
		return err == nil
	})
	time.Sleep(100 * time.Millisecond) // the helper arms its handler after writing
	h.d.StopAll(5 * time.Second)
	got := h.entry(e.ID)
	if h.d.Busy() || got.State != ledger.Queued || got.LastReason != ReasonInterrupted {
		t.Fatalf("%+v", got)
	}
}

// fakeChild is a child that ends when told.
type fakeChild struct {
	pid  int
	done chan struct{}
	code int
	mu   sync.Mutex
	sigs []syscall.Signal
}

func (c *fakeChild) PID() int                    { return c.pid }
func (c *fakeChild) Start() time.Time            { return time.Time{} }
func (c *fakeChild) Done() <-chan struct{}       { return c.done }
func (c *fakeChild) ExitCode() int               { return c.code }
func (c *fakeChild) Companion() (int, time.Time) { return 0, time.Time{} }
func (c *fakeChild) Signal(s syscall.Signal) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sigs = append(c.sigs, s)
}

type fakeLaunch struct {
	failNext bool
	mu       sync.Mutex
	started  []Spec
	children []*fakeChild
}

func (f *fakeLaunch) launch(spec Spec, runDir, stdin string) (ChildProc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext {
		f.failNext = false
		return nil, errors.New("cannot start")
	}
	f.started = append(f.started, spec)
	c := &fakeChild{pid: 100000 + len(f.started), done: make(chan struct{})}
	f.children = append(f.children, c)
	return c, nil
}

// end finishes the last child, reporting status if not "".
func (f *fakeLaunch) end(t *testing.T, h *harness, status string) {
	t.Helper()
	f.mu.Lock()
	c, spec := f.children[len(f.children)-1], f.started[len(f.started)-1]
	f.mu.Unlock()
	if status != "" {
		if err := WriteResult(filepath.Join(RunsDir(h.dir), spec.RunID), Result{Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	close(c.done)
	h.step(false, false)
}

func newFakeHarness(t *testing.T, daily int, rbs ...runbook.Runbook) (*harness, *fakeLaunch) {
	f := &fakeLaunch{}
	h := newHarness(t, nil, f.launch)
	h.set = testSet(h.dir, daily, rbs...)
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	return h, f
}

func TestOneChildAtATimeAndTheDailyRuns(t *testing.T) {
	h, f := newFakeHarness(t, 2, rbTask("label", "x"))
	for i := 0; i < 3; i++ {
		h.queue("label", "")
	}
	h.step(false, false)
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatalf("%d children at once", len(f.started))
	}
	f.end(t, h, StatusDone)
	h.step(false, false)
	f.end(t, h, StatusDone)
	notes := strings.Split(sentences(h.d.Step(h.now, h.awake, false, false).Conditions), "\n")
	if len(f.started) != 2 || !strings.Contains(strings.Join(notes, "\n"), "daily_runs") {
		t.Fatalf("started %d, notes %q", len(f.started), notes)
	}
	// A new day.
	h.now = h.now.Add(24 * time.Hour)
	h.step(false, false)
	if len(f.started) != 3 {
		t.Fatalf("started %d after midnight", len(f.started))
	}
}

func TestOutcomes(t *testing.T) {
	for _, tc := range []struct {
		status, reason, state string
		code                  int
	}{
		{StatusDone, "", ledger.Done, 0},
		{"", ReasonNoResult, ledger.Failed, 0},
		{"", "exit_3", ledger.Failed, 3},
		{StatusFailed, "reported_failed", ledger.Failed, 0},
	} {
		h, f := newFakeHarness(t, 50, rbTask("label", "x"))
		e := h.queue("label", "")
		h.step(false, false)
		f.children[0].code = tc.code
		f.end(t, h, tc.status)
		got := h.entry(e.ID)
		if got.State != tc.state || (tc.reason != "" && got.LastReason != tc.reason) {
			t.Fatalf("%+v: %+v", tc, got)
		}
	}
}

// F15: a waiting fire and a queued entry take turns.
func TestFiresAndTheLedgerTakeTurns(t *testing.T) {
	disc := func(n string) runbook.Runbook {
		return runbook.Runbook{Name: n, Body: "x", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	}
	h, f := newFakeHarness(t, 50, disc("find1"), disc("find2"), rbTask("label", "x"))
	h.queue("label", "")
	h.queue("label", "")
	h.d.Fire(Fire{Schedule: "find1", Kind: KindDiscovery, Scheduled: h.now})
	h.d.Fire(Fire{Schedule: "find2", Kind: KindDiscovery, Scheduled: h.now})
	h.step(false, false)
	// Both fires wait and both entries are queued: the slot alternates.
	f.end(t, h, "")
	f.end(t, h, StatusDone)
	f.end(t, h, "")
	var order []string
	for _, s := range f.started {
		order = append(order, s.Runbook)
	}
	if strings.Join(order, ",") != "find1,label,find2,label" {
		t.Fatalf("order %v", order)
	}
}

// A waiting fire is late when it starts late (F15).
func TestAWaitingFireIsRecordedWhenItStarts(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, _ := newFakeHarness(t, 50, find, rbTask("label", "x"))
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now.Add(-10 * time.Minute)})
	h.step(false, false)
	if !h.ev.has("fired discovery find  late") {
		t.Fatalf("%v", h.ev.lines)
	}
}

// F7: nothing starts while waiting to change versions.
func TestNothingStartsWhileUpgrading(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.step(false, true)
	if len(f.started) != 0 {
		t.Fatal("a child started while waiting to change versions")
	}
}

// Paused: no start, waiting fires dropped as paused, the ledger's
// record written once (F15).
func TestPaused(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, f := newFakeHarness(t, 50, find, rbTask("label", "x"))
	h.queue("label", "")
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	for i := 0; i < 5; i++ {
		h.step(true, false)
	}
	if len(f.started) != 0 || h.d.Running("find") {
		t.Fatal("work started or a fire still waits while paused")
	}
	n := 0
	for _, l := range h.ev.lines {
		if strings.Contains(l, "fired state  ledger paused") {
			n++
		}
	}
	if n != 1 || !h.ev.has("fired discovery find  paused") {
		t.Fatalf("%d ledger records: %v", n, h.ev.lines)
	}
}

// Idle runs once per idle period, only when nothing else is there
// (F11), counted in awake time.
func TestIdle(t *testing.T) {
	tidy := runbook.Runbook{Name: "tidy", Body: "x", Idle: 15 * time.Minute, Head: runbook.Head{Kind: runbook.KindIdle}}
	h, f := newFakeHarness(t, 50, tidy, rbTask("label", "x"))
	h.step(false, false)
	h.awake += 14 * time.Minute
	h.step(false, false)
	if len(f.started) != 0 {
		t.Fatal("idle started early")
	}
	h.awake += 2 * time.Minute
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatal("idle did not start")
	}
	f.end(t, h, StatusDone)
	h.awake += time.Hour
	h.step(false, false)
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatal("idle ran twice in one idle period")
	}
	// Queued work ends the idle period; idle comes back after it.
	h.queue("label", "")
	h.step(false, false)
	f.end(t, h, StatusDone)
	h.step(false, false)
	h.awake += 16 * time.Minute
	h.step(false, false)
	if len(f.started) != 3 || f.started[2].Runbook != "tidy" {
		t.Fatalf("%d started", len(f.started))
	}
}

// F10: a cancel stops a running child, and the entry is stopped.
func TestCancelStopsTheChild(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	e := h.queue("label", "")
	h.step(false, false)
	if _, err := h.d.Ledger.Cancel(e.ID); err != nil {
		t.Fatal(err)
	}
	h.step(false, false)
	if len(f.children[0].sigs) == 0 || f.children[0].sigs[0] != syscall.SIGTERM {
		t.Fatal("the child was not told to stop")
	}
	f.end(t, h, "")
	if got := h.entry(e.ID); got.State != ledger.Stopped {
		t.Fatalf("%+v", got)
	}
}

// F8: a removed runbook fails its waiting entries; a changed one sends an
// approved entry back to review.
func TestRunbookRemovedOrChanged(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"), rbTask("other", "x"))
	gone := h.queue("other", "")
	ap, _ := h.d.Ledger.Add(ledger.New{Runbook: "label", Body: "b", RunbookHash: "h-label", MaxAttempts: 1, State: ledger.Review})
	if _, err := h.d.Ledger.Decide(ap.ID, ledger.Decision{Name: "operator", Approved: true}, "h-label"); err != nil {
		t.Fatal(err)
	}
	h.d.Refresh()
	changed := rbTask("label", "x")
	changed.Hash = "h-label-2"
	h.set = testSet(h.dir, 50, changed)
	h.d.Reload()
	if got := h.entry(gone.ID); got.State != ledger.Failed || got.LastReason != ledger.ReasonRunbookMissing || !got.Terminal() {
		t.Fatalf("%+v", got)
	}
	h.step(false, false)
	if got := h.entry(ap.ID); got.State != ledger.Review || len(f.started) != 0 {
		t.Fatalf("%+v, %d started", got, len(f.started))
	}
}

// A discovery's report is checked again and deduplicated on ingest, once
// (F9, F14).
func TestDiscoveryIngest(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.launch = helperLauncher(t)
	find := runbook.Runbook{Name: "find", Body: "report", MaxTasks: 3, Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h.set = testSet(h.dir, 50, find, rbTask("label", "done"))
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	if _, err := h.d.Ledger.Add(ledger.New{Runbook: "label", Key: "k1", Body: "old", State: ledger.Review}); err != nil {
		t.Fatal(err)
	}
	h.d.Refresh()
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.step(false, false)
	waitFor(t, func() bool { h.step(false, false); return !h.d.Busy() })
	// Four lines: one for a runbook outside feeds, k1 a duplicate, k2
	// accepted, k3 past max_tasks (3).
	if !h.ev.has("discovery find 4 1 1 2") {
		t.Fatalf("%v", h.ev.lines)
	}
	all, _, _ := h.d.Ledger.List()
	if len(all) != 2 {
		t.Fatalf("%d entries", len(all))
	}
	// A second pass over the same run (a restart's cleanup) ingests
	// nothing and reports nothing.
	runs, _ := os.ReadDir(RunsDir(h.dir))
	h.d.ingest(Spec{Runbook: "find", RunID: runs[0].Name(), MaxTasks: 3, Feeds: []string{"label"}}, filepath.Join(RunsDir(h.dir), runs[0].Name()))
	n := 0
	for _, l := range h.ev.lines {
		if strings.HasPrefix(l, "discovery ") {
			n++
		}
	}
	if all, _, _ := h.d.Ledger.List(); len(all) != 2 || n != 1 {
		t.Fatalf("a run was ingested twice: %d entries, %d results", len(all), n)
	}
}

// A timed task becomes a queued entry; its runbook counts as running
// until that entry ends.
func TestATimedTaskIsQueued(t *testing.T) {
	timed := rbTask("report", "x")
	timed.Every = time.Hour
	h, f := newFakeHarness(t, 50, timed)
	h.d.Fire(Fire{Schedule: "report", Kind: KindTime, Scheduled: h.now})
	if !h.d.Running("report") {
		t.Fatal("a queued timed task does not count as running")
	}
	h.step(false, false)
	f.end(t, h, StatusDone)
	if h.d.Running("report") || len(f.started) != 1 {
		t.Fatal("the timed task did not run once")
	}
}

func (d *RunbookDispatcher) oldestQueuedLocked() *ledger.Entry {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.oldestQueuedFitting()
}

type fakeSup struct {
	Recorder
	cleanups int
	inits    int
}

func (f *fakeSup) Init() ([]Schedule, []Condition)                    { return nil, nil }
func (f *fakeSup) Cleanup()                                           { f.cleanups++ }
func (f *fakeSup) Step(time.Time, time.Duration, bool, bool) StepView { return StepView{} }
func (f *fakeSup) Reload() ([]Schedule, []Condition)                  { return nil, nil }
func (f *fakeSup) Refresh()                                           {}

// F3: a worker that starts stopped still cleans up what a killed one
// left, before it ends.
func TestRunnerCleansUpBeforeEndingStopped(t *testing.T) {
	dir := t.TempDir()
	_ = WriteDesired(dir, Stopped, time.Now())
	sup := &fakeSup{}
	if code := (&Runner{Dir: dir, Dispatch: sup}).Run(context.Background()); code != ExitStopped || sup.cleanups != 1 {
		t.Fatalf("code %d, %d cleanups", code, sup.cleanups)
	}
}

// F3: when stop has to kill a worker that would not end, it also stops
// the child that worker had started.
func TestStopKillsTheChildOfAWorkerThatWouldNotEnd(t *testing.T) {
	tc := setup(t, "not responding")
	child := exec.Command("/bin/sleep", "60")
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	rec := []childRecord{{RunID: "20261201T100000Z-00000000", Runbook: "label", Kind: runbook.KindTask,
		PID: child.Process.Pid, Start: proctree.StartOf(child.Process.Pid)}}
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(tc.dir, childrenFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := tc.c.Stop(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = child.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the child of the killed worker is still running")
	}
}

// A1: a tick while the idle runbook runs does not end the idle period,
// so it does not run again in the same one.
func TestIdleDoesNotLoopThroughItsOwnRun(t *testing.T) {
	tidy := runbook.Runbook{Name: "tidy", Body: "x", Idle: 15 * time.Minute, Head: runbook.Head{Kind: runbook.KindIdle}}
	h, f := newFakeHarness(t, 50, tidy)
	h.step(false, false)
	h.awake += 16 * time.Minute
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatal("idle did not start")
	}
	h.step(false, false) // a tick while the idle child runs
	h.step(false, false)
	f.end(t, h, StatusDone)
	h.awake += 16 * time.Minute
	h.step(false, false)
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatalf("idle ran %d times in one idle period", len(f.started))
	}
}

// A4, A8: a discovery run still listed in worker/children is ingested at
// start, checked against the runbook the worker loaded, not spec.json.
func TestCleanupIngestsALeftDiscoveryWithTheLoadedFeeds(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", MaxTasks: 5, Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, _ := newFakeHarness(t, 50, find, rbTask("label", "x"), rbTask("other", "x"))
	runID := "20261130T100000Z-0000abcd"
	runDir, err := WriteSpec(RunsDir(h.dir), Spec{RunID: runID, Runbook: "find", Kind: runbook.KindDiscovery, Feeds: []string{"label", "other"}, MaxTasks: 9})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []ledger.Submission{{Runbook: "label", Key: "a", Body: "b"}, {Runbook: "other", Key: "b", Body: "b"}} {
		line, _ := json.Marshal(s)
		_ = AppendTask(runDir, line)
	}
	recs, _ := json.Marshal([]childRecord{{RunID: runID, Runbook: "find", Kind: runbook.KindDiscovery}})
	if err := os.WriteFile(filepath.Join(h.dir, childrenFile), recs, 0o600); err != nil {
		t.Fatal(err)
	}
	h.dispatcher(h.d.Ledger).Init()
	next := h.dispatcher(h.d.Ledger)
	next.Init()
	next.Cleanup()
	all, _, _ := h.d.Ledger.List()
	if len(all) != 1 || all[0].Runbook != "label" {
		t.Fatalf("ingested %+v (spec.json on disk named other in feeds)", all)
	}
}

// A5: a timed task that cannot start fails for good and does not hold
// its schedule as running.
func TestATimedTaskThatCannotStartDoesNotBlockItsSchedule(t *testing.T) {
	timed := rbTask("report", "x")
	timed.Every = time.Hour
	h := newHarness(t, nil, func(Spec, string, string) (ChildProc, error) { return nil, errors.New("no binary") })
	h.set = testSet(h.dir, 50, timed)
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	h.d.Fire(Fire{Schedule: "report", Kind: KindTime, Scheduled: h.now})
	h.step(false, false)
	if h.d.Running("report") {
		t.Fatal("a failed start still counts as running")
	}
	all, _, _ := h.d.Ledger.List()
	if len(all) != 1 || all[0].State != ledger.Failed || all[0].LastReason != "start_failed" {
		t.Fatalf("%+v", all)
	}
}

// A6: a child the worker started but had not recorded is stopped at
// start, found through the child.json it wrote first.
func TestCleanupStopsAChildNamedOnlyByItsChildFile(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.launch = helperLauncher(t)
	h.set = testSet(h.dir, 50, rbTask("label", "hang"))
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	e := h.queueN("label", "", 2)
	h.step(false, false)
	run := h.entry(e.ID).Runs[0]
	runDir := filepath.Join(RunsDir(h.dir), run)
	child := proctree.Proc{PID: h.d.cur.proc.PID(), Start: h.d.cur.proc.Start()}
	if err := WriteChildInfo(runDir, ChildInfo{PID: child.PID, Start: child.Start}); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(h.dir, childrenFile)) // died before recording it
	next := h.dispatcher(h.d.Ledger)
	next.Init()
	next.Cleanup()
	tab, _ := proctree.Snapshot()
	if tab.Alive(child) {
		t.Fatal("the unrecorded child survived the cleanup")
	}
	if got := h.entry(e.ID); got.LastReason != ledger.ReasonWorkerRestarted {
		t.Fatalf("%+v", got)
	}
}

// A7: a child stopped at max_turns says so, and the run ends with it.
func TestMaxTurnsIsTheReason(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	e := h.queue("label", "")
	h.step(false, false)
	runDir := filepath.Join(RunsDir(h.dir), f.started[0].RunID)
	_ = WriteChildInfo(runDir, ChildInfo{Stopped: "max_turns"})
	f.children[0].code = 1
	f.end(t, h, "")
	if got := h.entry(e.ID); got.LastReason != "max_turns" {
		t.Fatalf("%+v", got)
	}
}

// A9: a ledger that does not list leaves the dispatcher usable.
func TestALedgerThatDoesNotListDoesNotPanic(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "ledger")
	if err := os.WriteFile(bad, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	timed := rbTask("report", "x")
	d := &RunbookDispatcher{Dir: dir, Ledger: &ledger.Store{Dir: bad}, Load: func() (*runbook.Set, error) { return testSet(dir, 5, timed), nil },
		Launch: (&fakeLaunch{}).launch}
	d.Init()
	d.Fire(Fire{Schedule: "report", Kind: KindTime, Scheduled: time.Now()})
	line, _ := json.Marshal(ledger.Submission{Runbook: "report", Key: "k", Body: "b"})
	_ = AppendTask(dir, line)
	d.ingest(Spec{Runbook: "find", MaxTasks: 1, Feeds: []string{"report"}}, dir)
}

// childrenDuringIngest records what worker/children holds when a
// discovery's result is reported, which is inside the ingest.
type childrenDuringIngest struct {
	runEvents
	dir string
	got string
}

func (c *childrenDuringIngest) DiscoveryResult(rb, runID string, rep, acc, dup, drop, _ int) {
	b, _ := os.ReadFile(filepath.Join(c.dir, childrenFile))
	c.got = string(b)
}

// A4: worker/children still names a discovery run while it is ingested,
// so a worker that dies mid-ingest finds it again at start.
func TestTheRunStaysRecordedUntilItIsIngested(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", MaxTasks: 5, Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, f := newFakeHarness(t, 50, find, rbTask("label", "x"))
	ev := &childrenDuringIngest{dir: h.dir}
	h.d.Events = ev
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.step(false, false)
	run := f.started[0].RunID
	f.end(t, h, "")
	if !strings.Contains(ev.got, run) {
		t.Fatalf("worker/children did not name the run during its ingest: %q", ev.got)
	}
}

// A10: a discovery that names its source "time" does not make its task
// runbook's schedule look busy.
func TestADiscoveredSourceCannotPassForATimedEntry(t *testing.T) {
	timed := rbTask("label", "x")
	timed.Every = time.Hour
	h, _ := newFakeHarness(t, 50, timed)
	if _, err := h.d.Ledger.Add(ledger.New{Runbook: "label", Source: "time", Key: "k", Body: "b", State: ledger.Review}); err != nil {
		t.Fatal(err)
	}
	h.d.Refresh()
	if h.d.Running("label") {
		t.Fatal("a discovered entry named time held the schedule")
	}
}

// A13: a cancel asked for before the worker died holds across the
// restart, even when the run reported done.
func TestACancelHoldsAcrossARestart(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	e := h.queueN("label", "", 3)
	h.step(false, false)
	_ = WriteResult(filepath.Join(RunsDir(h.dir), f.started[0].RunID), Result{Status: StatusDone})
	if _, err := h.d.Ledger.Cancel(e.ID); err != nil {
		t.Fatal(err)
	}
	next := h.dispatcher(h.d.Ledger)
	next.Init()
	next.Cleanup()
	if got := h.entry(e.ID); got.State != ledger.Stopped {
		t.Fatalf("%+v", got)
	}
}

// A11: run records go by age, by count and by size, temporaries with
// them; the running child's record stays.
func TestPruneRuns(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.step(false, false) // a running child
	running := f.started[0].RunID
	mk := func(id string, age time.Duration, size int) string {
		dir := filepath.Join(RunsDir(h.dir), id)
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(filepath.Join(dir, StdoutFile), make([]byte, size), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "."+DescendantsFile+".123"), []byte("x"), 0o600)
		when := h.now.Add(-age)
		_ = os.Chtimes(filepath.Join(dir, StdoutFile), when, when)
		return dir
	}
	old := mk("20261001T000000Z-00000001", KeepRuns+time.Hour, 10)
	fresh := mk("20261130T000000Z-00000002", time.Hour, 10)
	h.d.pruneRuns(h.now)
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an old run with a temporary file was kept: %v", err)
	}
	for _, d := range []string{fresh, filepath.Join(RunsDir(h.dir), running)} {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("%s was removed: %v", d, err)
		}
	}
}

// A2, C2: what a run left in the background is stopped when the run
// ends normally.
func TestWhatARunLeftBehindIsStoppedAtItsEnd(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.launch = helperLauncher(t)
	h.set = testSet(h.dir, 50, rbTask("label", "bg"))
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	e := h.queue("label", "")
	h.step(false, false)
	waitFor(t, func() bool { h.step(false, false); return !h.d.Busy() })
	b, err := os.ReadFile(filepath.Join(RunsDir(h.dir), h.entry(e.ID).Runs[0], "bgpid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	waitFor(t, func() bool { return syscall.Kill(pid, 0) != nil })
}

// C1: a child recorded only by run id (the worker died between the
// record and the start) is found through its child.json and stopped.
func TestCleanupStopsAChildRecordedOnlyByRunID(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.launch = helperLauncher(t)
	h.set = testSet(h.dir, 50, runbook.Runbook{Name: "tidy", Body: "hang", Idle: time.Minute, Head: runbook.Head{Kind: runbook.KindIdle}})
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	h.step(false, false)
	h.awake += 2 * time.Minute
	h.step(false, false)
	if !h.d.Busy() {
		t.Fatal("idle did not start")
	}
	a := h.d.cur
	child := proctree.Proc{PID: a.proc.PID(), Start: a.proc.Start()}
	_ = WriteChildInfo(a.runDir, ChildInfo{PID: child.PID, Start: child.Start})
	h.d.recordPending(a.info) // as if the worker died before recording the pid
	next := h.dispatcher(h.d.Ledger)
	next.Init()
	next.Cleanup()
	// Gone a moment after the kill: waited for, which a loaded machine
	// needs (K11).
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if tab, _ := proctree.Snapshot(); !tab.Alive(child) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the child recorded only by run id survived the cleanup")
}

// C4: a task the full ledger refused is not a duplicate later.
func TestARefusedTaskIsNotADuplicateLater(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", MaxTasks: 5, Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, _ := newFakeHarness(t, 50, find, rbTask("label", "x"))
	ingestOne := func(runID string) {
		dir, err := WriteSpec(RunsDir(h.dir), Spec{RunID: runID, Runbook: "find", Kind: runbook.KindDiscovery})
		if err != nil {
			t.Fatal(err)
		}
		line, _ := json.Marshal(ledger.Submission{Runbook: "label", Key: "k1", Body: "b"})
		_ = AppendTask(dir, line)
		h.d.mu.Lock()
		h.d.ingest(Spec{RunID: runID, Runbook: "find", MaxTasks: 5, Feeds: []string{"label"}}, dir)
		h.d.mu.Unlock()
	}
	// The ledger refuses the first: its directory cannot take a new entry.
	if err := os.Chmod(h.d.Ledger.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	ingestOne("20261130T100000Z-0000d001")
	if err := os.Chmod(h.d.Ledger.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ingestOne("20261130T100000Z-0000d002")
	if all, _, _ := h.d.Ledger.List(); len(all) != 1 {
		t.Fatalf("%d entries: the refused task was taken for a duplicate", len(all))
	}
}

// C6: with no runbook set at start, a left discovery waits, and is
// ingested once a set loads.
func TestALeftDiscoveryWaitsForTheSet(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", MaxTasks: 5, Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, _ := newFakeHarness(t, 50, find, rbTask("label", "x"))
	dir, _ := WriteSpec(RunsDir(h.dir), Spec{RunID: "20261130T100000Z-0000e001", Runbook: "find", Kind: runbook.KindDiscovery})
	line, _ := json.Marshal(ledger.Submission{Runbook: "label", Key: "k", Body: "b"})
	_ = AppendTask(dir, line)
	set := h.set
	h.set = nil
	next := h.dispatcher(h.d.Ledger)
	next.Load = func() (*runbook.Set, error) { return nil, errors.New("does not load") }
	next.Init()
	next.Cleanup()
	if all, _, _ := h.d.Ledger.List(); len(all) != 0 {
		t.Fatal("ingested with no set")
	}
	next.Load = func() (*runbook.Set, error) { return set, nil }
	next.Reload()
	if all, _, _ := h.d.Ledger.List(); len(all) != 1 {
		t.Fatalf("%d entries after the set loaded", len(all))
	}
}

// C10: a discovery stopped at max_turns says so.
func TestADiscoveryStoppedAtMaxTurns(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, f := newFakeHarness(t, 50, find, rbTask("label", "x"))
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.step(false, false)
	_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[0].RunID), ChildInfo{Stopped: "max_turns"})
	f.children[0].code = 1
	f.end(t, h, "")
	if !h.ev.has("end find failed max_turns") {
		t.Fatalf("%v", h.ev.lines)
	}
}

// A9: a worker that cannot take the lock does not load the set or touch
// the ledger.
func TestInitRunsOnlyUnderTheLock(t *testing.T) {
	dir := t.TempDir()
	l, _, err := AcquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	sup := &fakeSup{}
	(&Runner{Dir: dir, Dispatch: sup}).Run(context.Background())
	if sup.inits != 0 || sup.cleanups != 0 {
		t.Fatalf("%d inits, %d cleanups without the lock", sup.inits, sup.cleanups)
	}
}

// C1: worker/children names the run before the child is started.
func TestTheRunIsRecordedBeforeTheChildStarts(t *testing.T) {
	h := newHarness(t, nil, nil)
	var seen string
	h.launch = func(spec Spec, runDir, stdin string) (ChildProc, error) {
		b, _ := os.ReadFile(filepath.Join(h.dir, childrenFile))
		seen = string(b)
		return (&fakeLaunch{}).launch(spec, runDir, stdin)
	}
	h.set = testSet(h.dir, 50, rbTask("label", "x"))
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Init()
	e := h.queue("label", "")
	h.step(false, false)
	run := h.entry(e.ID).Runs[0]
	if !strings.Contains(seen, run) {
		t.Fatalf("worker/children at launch: %q", seen)
	}
}

// A queued entry that never passed review — no approval, not timed — is
// sent back to review, not run.
func TestAnUnreviewedQueuedEntryIsNotRun(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	e, err := h.d.Ledger.Add(ledger.New{Runbook: "label", Body: "b", RunbookHash: "h-label", MaxAttempts: 1, State: ledger.Queued})
	if err != nil {
		t.Fatal(err)
	}
	h.d.Refresh()
	h.step(false, false)
	if len(f.started) != 0 {
		t.Fatal("an entry that never passed review ran")
	}
	if got := h.entry(e.ID); got.State != ledger.Review || got.LastReason != ledger.ReasonNotReviewed {
		t.Fatalf("%+v", got)
	}
}

// A disabled runbook stays in the set but nothing starts it: no
// schedule, no fire, no idle start; its queued entries are held — not
// started, not counted as queued work, not sent back to review — and
// return to their handling once it is enabled (design §12.6, G5).
func TestADisabledRunbookIsHeld(t *testing.T) {
	timed := rbTask("report", "x")
	timed.Every, timed.Disabled = time.Hour, true
	idle := runbook.Runbook{Name: "tidy", Body: "x", Idle: time.Minute, Disabled: true, Head: runbook.Head{Kind: runbook.KindIdle}}
	find := runbook.Runbook{Name: "find", Body: "x", Disabled: true, Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	label := rbTask("label", "x")
	label.Disabled = true
	h, f := newFakeHarness(t, 50, timed, idle, find, label)
	if sch, _ := h.d.Init(); len(sch) != 0 {
		t.Fatalf("a disabled runbook was scheduled: %+v", sch)
	}
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.d.Fire(Fire{Schedule: "report", Kind: KindTime, Scheduled: h.now})
	e := h.queue("label", "")
	// The fingerprint changed while it was disabled: still held, not
	// sent back to review.
	other := h.set.Runbooks[3]
	other.Hash = "h-label-2"
	h.set.Runbooks[3] = other
	h.d.Reload()
	h.d.mu.Lock()
	could := h.d.couldStart()
	h.d.mu.Unlock()
	if could {
		t.Fatal("a held entry counts as queued work (idle would never run)")
	}
	for i := 0; i < 4; i++ {
		h.awake += 2 * time.Minute
		h.step(false, false)
	}
	if len(f.started) != 0 {
		t.Fatalf("%d children started from disabled runbooks", len(f.started))
	}
	if all, _, _ := h.d.Ledger.List(); len(all) != 1 {
		t.Fatalf("%d entries: a disabled timed task was queued", len(all))
	}
	if got := h.entry(e.ID); got.State != ledger.Queued {
		t.Fatalf("a held entry moved: %+v", got)
	}
	// Enabled again: its handling returns, and the changed fingerprint
	// sends it back to review (F8).
	other.Disabled = false
	h.set.Runbooks[3] = other
	h.d.Reload()
	h.step(false, false)
	if got := h.entry(e.ID); got.State != ledger.Review || got.LastReason != ledger.ReasonRunbookChanged {
		t.Fatalf("after enabling: %+v", got)
	}
}

// A task a discovery sends to a disabled runbook is dropped without
// entering the ledger, and counted (G5).
func TestIngestDropsTasksForADisabledRunbook(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", MaxTasks: 5, Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label", "fix"}}}
	label := rbTask("label", "x")
	label.Disabled = true
	h, _ := newFakeHarness(t, 50, find, label, rbTask("fix", "x"))
	runDir := filepath.Join(RunsDir(h.dir), "20261201T100000Z-0000aaaa")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{
		`{"runbook":"label","key":"a","title":"t","body":"b"}`,
		`{"runbook":"fix","key":"b","title":"t","body":"b"}`,
		`{"runbook":"label","key":"c","title":"t","body":"b"}`,
	} {
		if err := AppendTask(runDir, []byte(l)); err != nil {
			t.Fatal(err)
		}
	}
	h.d.mu.Lock()
	h.d.ingest(Spec{Runbook: "find", RunID: filepath.Base(runDir), MaxTasks: 5, Feeds: []string{"label", "fix"}}, runDir)
	h.d.mu.Unlock()
	all, _, _ := h.d.Ledger.List()
	if len(all) != 1 || all[0].Runbook != "fix" {
		t.Fatalf("entries %+v", all)
	}
	if !h.ev.has("discovery find 3 1 0 0") || !h.ev.has("disabled find 2") {
		t.Fatalf("%v", h.ev.lines)
	}
}

// A discovery that fired and was waiting for the slot does not start if
// its runbook is disabled before the slot frees.
func TestAWaitingFireOfARunbookDisabledMeanwhileDoesNotStart(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, f := newFakeHarness(t, 50, find, rbTask("label", "x"))
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	find.Disabled = true
	h.set = testSet(h.dir, 50, find, rbTask("label", "x"))
	h.d.Reload()
	h.step(false, false)
	if len(f.started) != 0 {
		t.Fatal("a waiting fire started a runbook disabled meanwhile")
	}
}

// The child is handed what can and tools resolved to, and the shell's
// lane (design §12.2, A.4, G3) — not the head's tools list alone.
func TestSpecCarriesTheResolvedToolsAndLane(t *testing.T) {
	label := rbTask("label", "x")
	label.Head.Can = []string{runbook.CanReadProject, runbook.CanRunReadCommands}
	label.Tools, label.ShellLane = []string{"read_file", "shell_exec"}, runbook.LaneRead
	h, f := newFakeHarness(t, 50, label)
	h.queue("label", "")
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatalf("%d started", len(f.started))
	}
	got := f.started[0]
	if strings.Join(got.Tools, ",") != "read_file,shell_exec" || got.ShellLane != runbook.LaneRead {
		t.Fatalf("spec tools %v lane %q", got.Tools, got.ShellLane)
	}
}

// The heartbeat carries the fingerprint of the set the worker runs and
// why its last reload failed: a writer reads them to tell whether its
// change is in effect (design §12.6, G10).
func TestTheHeartbeatSaysWhichSetRuns(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	h.set.Fingerprint = "fp-1"
	h.d.Reload()
	if fp, e := h.d.SetState(); fp != "fp-1" || e != "" {
		t.Fatalf("%q %q", fp, e)
	}
	h.d.Load = func() (*runbook.Set, error) { return nil, errors.New("label: broken") }
	h.d.Reload()
	if fp, e := h.d.SetState(); fp != "fp-1" || !strings.Contains(e, "label: broken") {
		t.Fatalf("after a failed reload: %q %q", fp, e)
	}
	h.d.Load = func() (*runbook.Set, error) { return h.set, nil }
	h.d.Reload()
	if _, e := h.d.SetState(); e != "" {
		t.Fatalf("a reload that worked kept the error %q", e)
	}
	_ = WriteDesired(h.dir, Running, time.Now())
	code := runFor(t, &Runner{Dir: h.dir, Dispatch: h.d}, func(_ chan<- time.Time, sig chan<- os.Signal) {
		waitFor(t, func() bool {
			hb, _ := ReadHeartbeat(h.dir)
			return hb.SetFingerprint == "fp-1"
		})
		sig <- syscall.SIGTERM
	})
	_ = code
}

// The set is read outside the dispatcher's lock: a load that waits on the
// set's lock does not stop what takes the dispatcher's (pre-release pass
// 1, #2).
func TestReloadReadsOutsideTheDispatchersLock(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	release := make(chan struct{})
	entered := make(chan struct{})
	h.d.Load = func() (*runbook.Set, error) { close(entered); <-release; return h.set, nil }
	done := make(chan struct{})
	go func() { h.d.Reload(); close(done) }()
	<-entered
	got := make(chan struct{})
	go func() { h.d.SetState(); close(got) }()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("the dispatcher's lock was held while the set was read")
	}
	close(release)
	<-done
}

// What the heartbeat says of the runbook set follows the set loaded: a
// start without a set said "not in use", and that stayed after the set
// saved from a session was reloaded (measured on the real machine, step
// 2b).
func TestTheSetsNoticeFollowsAReload(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	set := h.set
	set.Fingerprint = "fp-set"
	h.d = h.dispatcher(h.d.Ledger) // none loaded yet
	h.d.Load = func() (*runbook.Set, error) { return nil, errors.New("no runbook set") }
	_ = WriteDesired(h.dir, Running, time.Now())
	notices := func() string {
		hb, _ := ReadHeartbeat(h.dir)
		return sentences(hb.Conditions)
	}
	runFor(t, &Runner{Dir: h.dir, Dispatch: h.d}, func(_ chan<- time.Time, sig chan<- os.Signal) {
		waitFor(t, func() bool { return strings.Contains(notices(), "not in use, so nothing starts: no runbook set") })
		h.d.Load = func() (*runbook.Set, error) { return set, nil }
		if err := RequestReload(h.dir); err != nil {
			t.Error(err)
		}
		sig <- syscall.SIGUSR1
		waitFor(t, func() bool { fp, _ := h.d.SetState(); return fp == set.Fingerprint })
		waitFor(t, func() bool { return !strings.Contains(notices(), "not in use") })
		sig <- syscall.SIGTERM
	})
}

// A worker that started on a configuration that did not load made its
// telemetry, its notifier and its notice for that start. Once the set is
// read again and the configuration loads (after `nagent migrate`, say),
// it leaves as on an upgrade, for launchd to start it on what is on disk
// now: `nagent worker reload` is all the operator types (design §23.10).
func TestAWorkerStartedWithoutItsConfigRestartsOnceItLoads(t *testing.T) {
	start := func(t *testing.T, loads func() bool) (*harness, *recEvents, *Runner) {
		h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
		h.d = h.dispatcher(h.d.Ledger)
		h.d.Load = func() (*runbook.Set, error) { return nil, errors.New("the configuration does not load") }
		_ = WriteDesired(h.dir, Running, time.Now())
		ev := &recEvents{}
		return h, ev, &Runner{Dir: h.dir, Dispatch: h.d, Events: ev, ConfigLoads: loads, UnderLaunchd: true,
			Fault: "the configuration does not load, so only the local log is written"}
	}
	reload := func(t *testing.T, h *harness, sig chan<- os.Signal) {
		waitFor(t, func() bool { _, err := ReadHeartbeat(h.dir); return err == nil })
		if err := RequestReload(h.dir); err != nil {
			t.Error(err)
		}
		sig <- syscall.SIGUSR1
		waitFor(t, func() bool { _, err := os.Lstat(filepath.Join(h.dir, reloadFile)); return err != nil })
	}
	last := func(ev *recEvents) string { return ev.states[len(ev.states)-1] }

	t.Run("it loads at the reload: the worker restarts", func(t *testing.T) {
		var asked atomic.Int32
		h, ev, r := start(t, func() bool { asked.Add(1); return true })
		code := runFor(t, r, func(_ chan<- time.Time, sig chan<- os.Signal) { reload(t, h, sig) })
		if code != ExitRestart || !strings.HasSuffix(last(ev), ">exited:config") {
			t.Fatalf("code %d events %v", code, ev.states)
		}
		if asked.Load() != 1 {
			t.Errorf("the configuration was read %d times for one reload", asked.Load())
		}
	})
	t.Run("it still does not load: the worker stays", func(t *testing.T) {
		h, ev, r := start(t, func() bool { return false })
		runFor(t, r, func(_ chan<- time.Time, sig chan<- os.Signal) {
			reload(t, h, sig)
			waitFor(t, func() bool {
				hb, _ := ReadHeartbeat(h.dir)
				return strings.Contains(sentences(hb.Conditions), "does not load, so only the local log")
			})
			sig <- syscall.SIGTERM
		})
		if strings.Contains(strings.Join(ev.states, " "), ":config") || !strings.HasSuffix(last(ev), ":signal") {
			t.Fatalf("events %v", ev.states)
		}
	})
	t.Run("a worker whose configuration loaded is not asked", func(t *testing.T) {
		h, ev, r := start(t, nil)
		runFor(t, r, func(_ chan<- time.Time, sig chan<- os.Signal) {
			reload(t, h, sig)
			sig <- syscall.SIGTERM
		})
		if strings.Contains(strings.Join(ev.states, " "), ":config") {
			t.Fatalf("events %v", ev.states)
		}
	})
	// Leaving would end a worker launchd did not start, for good: it
	// stays, says what to do, and is not asked again.
	t.Run("run by hand, it stays and says to run it again", func(t *testing.T) {
		var asked atomic.Int32
		h, ev, r := start(t, func() bool { asked.Add(1); return true })
		r.UnderLaunchd = false
		var out syncBuffer
		r.Out = &out
		runFor(t, r, func(_ chan<- time.Time, sig chan<- os.Signal) {
			reload(t, h, sig)
			waitFor(t, func() bool {
				hb, _ := ReadHeartbeat(h.dir)
				return strings.Contains(sentences(hb.Conditions), "not started by launchd")
			})
			reload(t, h, sig)
			at := time.Now()
			waitFor(t, func() bool { hb, _ := ReadHeartbeat(h.dir); return hb.At.After(at) })
			sig <- syscall.SIGTERM
		})
		if strings.Contains(strings.Join(ev.states, " "), ":config") || !strings.HasSuffix(last(ev), ":signal") {
			t.Fatalf("events %v", ev.states)
		}
		if asked.Load() != 1 {
			t.Errorf("asked %d times; once it is known, it is not asked again", asked.Load())
		}
		if n := strings.Count(out.String(), "not started by launchd"); n != 1 {
			t.Errorf("said %d times on its output:\n%s", n, out.String())
		}
	})
	t.Run("it is read at a reload, not on every tick", func(t *testing.T) {
		var asked atomic.Int32
		h, _, r := start(t, func() bool { asked.Add(1); return true })
		runFor(t, r, func(_ chan<- time.Time, sig chan<- os.Signal) {
			waitFor(t, func() bool { _, err := ReadHeartbeat(h.dir); return err == nil })
			time.Sleep(40 * time.Millisecond) // several ticks
			sig <- syscall.SIGTERM
		})
		if asked.Load() != 0 {
			t.Errorf("read %d times without a reload", asked.Load())
		}
	})
}

// syncBuffer is a buffer a worker's loop writes while a test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (w *syncBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *syncBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

// waitingSup is a Supervisor with a child at work until told otherwise.
// It records what each step was told, and can ask for a read of the set
// on its own, as a worker locked out at its start does.
type waitingSup struct {
	Recorder
	busy, retry atomic.Bool
	fresh       []Schedule
	mu          sync.Mutex
	leaving     []bool
}

func (s *waitingSup) Init() ([]Schedule, []Condition)   { return nil, nil }
func (s *waitingSup) Cleanup()                          {}
func (s *waitingSup) Refresh()                          {}
func (s *waitingSup) Reload() ([]Schedule, []Condition) { return s.fresh, nil }
func (s *waitingSup) Step(_ time.Time, _ time.Duration, _, leaving bool) StepView {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leaving = append(s.leaving, leaving)
	return StepView{}
}
func (s *waitingSup) told() (steps int, last bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.leaving) == 0 {
		return 0, false
	}
	return len(s.leaving), s.leaving[len(s.leaving)-1]
}
func (s *waitingSup) Busy() bool { return s.busy.Load() }
func (s *waitingSup) Names() []string {
	if s.busy.Load() {
		return []string{"task"}
	}
	return nil
}
func (s *waitingSup) StopAll(time.Duration)    {}
func (s *waitingSup) RetryLoad(time.Time) bool { return s.retry.Swap(false) }

// Leaving for a configuration that loads now is the upgrade's wait
// (design §10.9, §23.10): the heartbeat says so, the step is told that
// nothing new starts, the schedules are not evaluated, and the worker
// ends only when the running child has.
func TestLeavingForTheConfigurationWaitsForRunningWork(t *testing.T) {
	dir := t.TempDir()
	_ = WriteDesired(dir, Running, time.Now())
	sup := &waitingSup{fresh: []Schedule{{Name: "added", Every: time.Hour}}}
	sup.busy.Store(true)
	ev := &recEvents{}
	r := &Runner{Dir: dir, Dispatch: sup, Events: ev, UnderLaunchd: true, ConfigLoads: func() bool { return true }}
	notice := func() string {
		hb, _ := ReadHeartbeat(dir)
		return sentences(hb.Conditions)
	}
	code := runFor(t, r, func(_ chan<- time.Time, sig chan<- os.Signal) {
		waitFor(t, func() bool { _, err := ReadHeartbeat(dir); return err == nil })
		if _, leaving := sup.told(); leaving {
			t.Error("the step was told the worker is leaving before any reload")
		}
		if err := RequestReload(dir); err != nil {
			t.Error(err)
		}
		sig <- syscall.SIGUSR1
		waitFor(t, func() bool {
			return strings.Contains(notice(), "the configuration loads now; the worker restarts on it once running work ends")
		})
		// Still there several ticks later, with its child.
		n, _ := sup.told()
		waitFor(t, func() bool { m, _ := sup.told(); return m >= n+3 })
		if _, leaving := sup.told(); !leaving {
			t.Error("the step was not told that nothing new starts")
		}
		if hb, _ := ReadHeartbeat(dir); len(hb.Children) != 1 {
			t.Errorf("children in the heartbeat: %v", hb.Children)
		}
		// A schedule is first counted when the scheduler evaluates it;
		// the one the reload brought has not been.
		if st, err := LoadState(filepath.Join(dir, scheduleFile)); err == nil {
			if _, evaluated := st.Schedules["added"]; evaluated {
				t.Error("the schedules were evaluated while the worker was leaving")
			}
		}
		sup.busy.Store(false)
	})
	if code != ExitRestart || !strings.HasSuffix(ev.states[len(ev.states)-1], ">exited:config") {
		t.Fatalf("code %d events %v", code, ev.states)
	}
}

// A set read again without a reload being asked for — the retry of a
// worker locked out at its start — asks about the configuration too.
func TestTheRetriedLoadAsksAboutTheConfigurationToo(t *testing.T) {
	dir := t.TempDir()
	_ = WriteDesired(dir, Running, time.Now())
	sup := &waitingSup{}
	ev := &recEvents{}
	loads := atomic.Bool{}
	r := &Runner{Dir: dir, Dispatch: sup, Events: ev, UnderLaunchd: true, ConfigLoads: loads.Load}
	code := runFor(t, r, func(_ chan<- time.Time, _ chan<- os.Signal) {
		waitFor(t, func() bool { _, err := ReadHeartbeat(dir); return err == nil })
		sup.retry.Store(true) // read again; it does not load yet
		waitFor(t, func() bool { return !sup.retry.Load() })
		loads.Store(true)
		sup.retry.Store(true)
	})
	if code != ExitRestart || !strings.HasSuffix(ev.states[len(ev.states)-1], ">exited:config") {
		t.Fatalf("code %d events %v", code, ev.states)
	}
}

// What comes after the start — a telemetry destination that went off —
// is in the heartbeat from the tick it is known.
func TestMoreNoticesReachTheHeartbeat(t *testing.T) {
	dir := t.TempDir()
	_ = WriteDesired(dir, Running, time.Now())
	var late atomic.Value
	r := &Runner{Dir: dir, MoreNotices: func() []string {
		if s, ok := late.Load().(string); ok {
			return []string{s}
		}
		return nil
	}}
	runFor(t, r, func(_ chan<- time.Time, sig chan<- os.Signal) {
		waitFor(t, func() bool { _, err := ReadHeartbeat(dir); return err == nil })
		if hb, _ := ReadHeartbeat(dir); len(hb.Conditions) != 0 || hb.Conditions == nil {
			t.Errorf("notices before anything was said: %v", hb.Conditions)
		}
		late.Store("telemetry: Cloud Logging is off")
		waitFor(t, func() bool {
			hb, _ := ReadHeartbeat(dir)
			return strings.Contains(sentences(hb.Conditions), "Cloud Logging is off")
		})
		sig <- syscall.SIGTERM
	})
}

// A worker whose set could not be read at start because its lock was
// held, with no set to keep, reads it again on its own (pre-release pass
// 2, #2); any other failure waits for a reload.
func TestALockedOutStartIsRetried(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	set := h.set
	set.Fingerprint = "fp-set"
	h.d = h.dispatcher(h.d.Ledger)
	h.d.Load = func() (*runbook.Set, error) { return nil, runbook.ErrLocked }
	h.d.Reload()
	now := time.Now()
	// Spaced from the try that just waited, not the start of time
	// (pre-release pass 3, #1).
	if h.d.RetryLoad(now) {
		t.Fatal("retried right after the try that waited")
	}
	if !h.d.RetryLoad(now.Add(retryLoadEvery+time.Second)) || h.d.RetryLoad(now.Add(retryLoadEvery+2*time.Second)) {
		t.Fatal("not retried, or retried before its spacing")
	}
	other, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	other.d = other.dispatcher(other.d.Ledger)
	other.d.Load = func() (*runbook.Set, error) { return nil, errors.New("invalid") }
	other.d.Reload()
	if other.d.RetryLoad(now) {
		t.Fatal("a set with faults was retried on its own")
	}
	// Through the runner: the start's load is locked out, the next one
	// reads the set, with no reload asked for.
	saved := retryLoadEvery
	retryLoadEvery = 50 * time.Millisecond
	t.Cleanup(func() { retryLoadEvery = saved })
	h.d = h.dispatcher(h.d.Ledger)
	calls := 0
	h.d.Load = func() (*runbook.Set, error) {
		calls++
		if calls == 1 {
			return nil, runbook.ErrLocked
		}
		return set, nil
	}
	_ = WriteDesired(h.dir, Running, time.Now())
	runFor(t, &Runner{Dir: h.dir, Dispatch: h.d}, func(_ chan<- time.Time, sig chan<- os.Signal) {
		waitFor(t, func() bool { fp, _ := h.d.SetState(); return fp == "fp-set" })
		sig <- syscall.SIGTERM
	})
	if h.d.RetryLoad(now.Add(time.Hour)) {
		t.Fatal("retried with a set loaded")
	}
}

// A child that found its model set changed or gone did not start the
// work: the attempt is not counted, the entry goes back to review with
// that reason, nothing else starts on that set, and the set is reloaded
// (design §14.6, D1, decision Q14-4).
func TestModelSetChangedSendsTheWorkBack(t *testing.T) {
	for _, reason := range []string{ReasonModelSetChanged, ReasonModelSetMissing, ReasonMCPChanged} {
		rb := rbTask("label", "x")
		rb.ModelSet = "local"
		rb.Dests = []runbook.UseDest{{Use: "main", Dest: "openai origin=http://localhost:1234"}}
		timed := rbTask("report", "x")
		timed.Every = time.Hour
		h, f := newFakeHarness(t, 50, rb, timed)
		first := h.queue("label", "")
		second := h.queue("label", "")
		h.step(false, false)
		e, other := first, second
		if len(f.started) == 1 && f.started[0].EntryID == second.ID {
			e, other = second, first
		}
		if len(f.started) != 1 || f.started[0].ModelSet != "local" || len(f.started[0].Dests) != 1 || f.started[0].Dests[0].Dest != rb.Dests[0].Dest {
			t.Fatalf("%+v", f.started)
		}
		if !h.ev.has("start label") {
			t.Fatal(h.ev.lines)
		}
		runDir := filepath.Join(RunsDir(h.dir), f.started[0].RunID)
		if err := WriteChildInfo(runDir, ChildInfo{PID: 1, Stopped: reason}); err != nil {
			t.Fatal(err)
		}
		f.children[0].code = 1
		f.end(t, h, "")
		got := h.entry(e.ID)
		if got.State != ledger.Review || got.LastReason != reason || got.Attempts != 0 || got.ApprovedHash != "" {
			t.Fatalf("%s: %+v", reason, got)
		}
		if !h.ev.has("ledger label running>review "+reason) || !h.ev.has("end label failed "+reason) {
			t.Fatalf("%v", h.ev.lines)
		}
		if len(f.started) != 1 || h.entry(other.ID).State != ledger.Queued {
			t.Fatal("another entry started on the set that sent the run back")
		}
		if !h.d.RetryLoad(h.now) || h.d.RetryLoad(h.now) {
			t.Fatal("the set is not reloaded exactly once")
		}
		h.d.Reload()
		h.step(false, false)
		if len(f.started) != 2 {
			t.Fatal("nothing started after the reload")
		}
		f.end(t, h, StatusDone)

		// A timed fire, with nothing approved behind it, is stopped with the
		// reason: its runbook is unconfirmed after the reload (§14.13.2,
		// amending §14.6).
		h.d.Fire(Fire{Schedule: "report", Kind: KindTime, Scheduled: h.now})
		h.step(false, false)
		spec := f.started[len(f.started)-1]
		if spec.Runbook != "report" {
			t.Fatalf("%+v", spec)
		}
		_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), spec.RunID), ChildInfo{PID: 1, Stopped: reason})
		f.end(t, h, "")
		all, _, _ := h.d.Ledger.List()
		found := false
		for _, x := range all {
			if x.Runbook == "report" {
				found = x.State == ledger.Stopped && x.LastReason == reason
			}
		}
		if !found {
			t.Fatalf("%s: the timed entry: %+v", reason, all)
		}
	}
}

// Any other stop is an attempt as before.
func TestOtherStopsStillCount(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	e := h.queue("label", "")
	h.step(false, false)
	_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[0].RunID), ChildInfo{PID: 1, Stopped: "max_turns"})
	f.end(t, h, "")
	if got := h.entry(e.ID); got.State != ledger.Failed || got.Attempts != 1 || h.d.RetryLoad(h.now) {
		t.Fatalf("%+v", got)
	}
}

// The child's environment holds none of the runtime's own variables and
// nothing that changes where its Vertex client sends (design §14.3, D2).
func TestExecEnv(t *testing.T) {
	got := strings.Join(ExecEnv([]string{"PATH=/bin", "NAGENT_MODEL=m", "NAGENT_API_KEY=k", "GOOGLE_CLOUD_PROJECT=p", "GOOGLE_CLOUD_LOCATION=l",
		"GOOGLE_VERTEX_BASE_URL=http://x", "GOOGLE_APPLICATION_CREDENTIALS=/c", "HOME=/h"}), " ")
	if got != "PATH=/bin GOOGLE_APPLICATION_CREDENTIALS=/c HOME=/h" {
		t.Fatalf("%q", got)
	}
}

// The launcher gives the child ExecEnv's environment.
func TestExecLauncherEnv(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "shell-project")
	t.Setenv("GOOGLE_VERTEX_BASE_URL", "http://elsewhere")
	runs := filepath.Join(t.TempDir(), "runs")
	spec := Spec{RunID: "20261130T100000Z-0000cc01", Runbook: "x", Kind: runbook.KindTask, Project: t.TempDir()}
	runDir, err := WriteSpec(runs, spec)
	if err != nil {
		t.Fatal(err)
	}
	l := ExecLauncher{Binary: "/bin/sh", Args: []string{"-c", "env", "sh"}, NoCaffeinate: true}
	c, err := l.Launch(spec, runDir, "")
	if err != nil {
		t.Fatal(err)
	}
	<-c.Done()
	out, _ := os.ReadFile(filepath.Join(runDir, StdoutFile))
	if !strings.Contains(string(out), "PATH=") || strings.Contains(string(out), "GOOGLE_CLOUD_PROJECT") || strings.Contains(string(out), "GOOGLE_VERTEX_BASE_URL") {
		t.Fatalf("%s", out)
	}
}

// A run that bounced does not use up the day's runs, and while the set
// does not reload its runbook is held rather than started to bounce at
// every fire; a reload that succeeds lets it run (first pre-release pass
// of addendum B, L1).
func TestABouncedRunbookIsHeldUntilTheSetReloads(t *testing.T) {
	rb := rbTask("label", "x")
	h, f := newFakeHarness(t, 50, rb)
	h.set.Fingerprint = "set-1"
	h.d.Reload()
	first := h.queue("label", "")
	h.step(false, false)
	if c := h.d.runsToday(h.now); c.N != 1 {
		t.Fatalf("runs %d", c.N)
	}
	_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[0].RunID), ChildInfo{PID: 1, Stopped: ReasonModelSetMissing})
	f.end(t, h, "")
	if c := h.d.runsToday(h.now); c.N != 0 {
		t.Fatalf("the bounced run was counted: %d", c.N)
	}
	// The reload fails: the set in use stays, and so does the hold.
	h.d.Load = func() (*runbook.Set, error) { return nil, errors.New("set invalid") }
	if !h.d.RetryLoad(h.now) {
		t.Fatal("no reload asked for")
	}
	h.d.Reload()
	second := h.queue("label", "")
	notes := strings.Split(sentences(h.d.Step(h.now, h.awake, false, false).Conditions), "\n")
	if len(f.started) != 1 || !strings.Contains(strings.Join(notes, "\n"), "the runbook label is held") {
		t.Fatalf("started %d, notes %q", len(f.started), notes)
	}
	if h.d.couldStart() {
		t.Fatal("a held runbook's entry counts as work to start")
	}
	h.d.Fire(Fire{Schedule: "label", Kind: KindTime, Scheduled: h.now})
	if !h.ev.has("missed label " + ReasonModelSetHeld) {
		t.Fatalf("%v", h.ev.lines)
	}
	if got := h.entry(first.ID); got.State != ledger.Review {
		t.Fatalf("%+v", got)
	}
	// A reload that succeeds ends the hold.
	h.set = testSet(h.dir, 50, rb)
	h.set.Fingerprint = "set-2"
	h.d.Load = func() (*runbook.Set, error) { return h.set, nil }
	h.d.Reload()
	h.step(false, false)
	if len(f.started) != 2 || f.started[1].EntryID != second.ID {
		t.Fatalf("%+v", f.started)
	}
}

// A worker that dies after its child stopped on a moved model set, and
// before settling the run, settles it at start as finish would have:
// back to review, the attempt not counted (first pre-release pass of
// addendum B, L3).
func TestCleanupSendsABouncedRunBack(t *testing.T) {
	for _, reason := range []string{ReasonModelSetChanged, ReasonModelSetMissing, ReasonMCPChanged} {
		h, f := newFakeHarness(t, 50, rbTask("label", "x"))
		e := h.queueN("label", "", 1)
		h.step(false, false)
		// No PID: nothing on this machine is taken for the fake child.
		_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[0].RunID), ChildInfo{Stopped: reason})
		if err := os.Remove(filepath.Join(h.dir, childrenFile)); err != nil {
			t.Fatal(err)
		}
		next := h.dispatcher(h.d.Ledger)
		next.Cleanup()
		got := h.entry(e.ID)
		if got.State != ledger.Review || got.Attempts != 0 || got.LastReason != reason {
			t.Fatalf("%s: %+v", reason, got)
		}
	}
}

// unconfirm drops the confirmations of the named runbooks.
func (h *harness) unconfirm(names ...string) {
	for _, n := range names {
		delete(h.set.Confirmed, n)
	}
	h.d.Reload()
}

// A run no ledger approval stands behind starts only on a confirmed
// runbook; a ledger task approved against the current fingerprint runs
// anyway (design §14.13.2).
func TestUnconfirmedRunbooksAreHeld(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	tidy := runbook.Runbook{Name: "tidy", Body: "x", Idle: time.Minute, Head: runbook.Head{Kind: runbook.KindIdle}}
	report := rbTask("report", "x")
	report.Every = time.Hour
	h, f := newFakeHarness(t, 50, find, tidy, report, rbTask("label", "x"))
	h.unconfirm("find", "tidy", "report", "label")
	if h.d.HeldReason("find") != ReasonUnconfirmed || h.d.HeldReason("report") != ReasonUnconfirmed {
		t.Fatal("not held")
	}
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.d.Fire(Fire{Schedule: "report", Kind: KindTime, Scheduled: h.now})
	if !h.ev.has("missed find "+ReasonUnconfirmed) || !h.ev.has("missed report "+ReasonUnconfirmed) {
		t.Fatalf("%v", h.ev.lines)
	}
	if all, _, _ := h.d.Ledger.List(); len(all) != 0 {
		t.Fatalf("a held timed fire made an entry: %+v", all)
	}
	// Idle: the period passes, nothing starts, no event.
	for i := 0; i < 3; i++ {
		h.awake += time.Minute
		h.step(false, false)
	}
	if len(f.started) != 0 {
		t.Fatalf("%+v", f.started)
	}
	// A ledger task approved against the current fingerprint runs.
	e := h.queue("label", "")
	h.step(false, false)
	if len(f.started) != 1 || f.started[0].EntryID != e.ID || !h.ev.has("start label "+e.ID) {
		t.Fatalf("%+v", f.started)
	}
	f.end(t, h, StatusDone)
	// Confirmed, the discovery starts.
	h.set.Confirmed["find"] = runbook.Confirmation{Fingerprint: "h-find"}
	h.d.Reload()
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.step(false, false)
	if len(f.started) != 2 || f.started[1].Runbook != "find" {
		t.Fatalf("%+v", f.started)
	}
}

// A timed entry queued again after the load that stopped the unconfirmed
// ones — by the cleanup's worker_restarted, or the operator's retry — is
// held by the start's own check, not run (§14.13.8, pre-release pass 2,
// #2: nothing held this before).
func TestATimedEntryBackFromACleanupIsHeld(t *testing.T) {
	report := rbTask("report", "x")
	report.Every = time.Hour
	h, f := newFakeHarness(t, 50, report)
	h.unconfirm("report")
	e, err := h.d.Ledger.Add(ledger.New{Runbook: "report", Body: "x", RunbookHash: "h-report", MaxAttempts: 1, State: ledger.Queued, Timed: true})
	if err != nil {
		t.Fatal(err)
	}
	h.d.Refresh() // as the run loop reads the ledger again
	h.step(false, false)
	if len(f.started) != 0 {
		t.Fatalf("%+v", f.started)
	}
	if got := h.entry(e.ID); got.State != ledger.Stopped || got.LastReason != ReasonUnconfirmed {
		t.Fatalf("%+v", got)
	}
}

// The real dispatcher, not only the scheduler tests' stand-in, answers
// the scheduler's question: a held runbook's fire is missed as
// unconfirmed (design §14.13.2, V6; pre-release pass 2, #3).
func TestTheSchedulerAsksTheDispatcherWhyHeld(t *testing.T) {
	report := rbTask("report", "x")
	report.Every = time.Minute
	h, _ := newFakeHarness(t, 50, report)
	h.unconfirm("report")
	s := &Scheduler{Schedules: []Schedule{{Name: "report", Every: time.Minute}}, Loc: time.UTC, State: &State{}, Dispatch: h.d}
	c := start()
	s.Tick(c.wall, c.mono, false)
	c.awake(time.Minute)
	_, m, _ := s.Tick(c.wall, c.mono, false)
	if len(m) != 1 || m[0].Reason != ReasonUnconfirmed {
		t.Fatalf("%+v", m)
	}
}

// A discovery fire that waited from before a reload that left its
// runbook unconfirmed does not start; a queued timed entry is stopped,
// and confirming later does not run it (§14.13.2, V7).
func TestUnconfirmedAfterAReload(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	report := rbTask("report", "x")
	report.Every = time.Hour
	h, f := newFakeHarness(t, 50, find, report, rbTask("label", "x"))
	// Something runs, so the fire waits and the entry stays queued.
	busy := h.queue("label", "")
	h.step(false, false)
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.d.Fire(Fire{Schedule: "report", Kind: KindTime, Scheduled: h.now})
	var timed ledger.Entry
	all, _, _ := h.d.Ledger.List()
	for _, x := range all {
		if x.Runbook == "report" {
			timed = x
		}
	}
	if timed.State != ledger.Queued {
		t.Fatalf("%+v", all)
	}
	h.unconfirm("find", "report")
	if got := h.entry(timed.ID); got.State != ledger.Stopped || got.LastReason != ReasonUnconfirmed {
		t.Fatalf("%+v", got)
	}
	f.end(t, h, StatusDone)
	_ = busy
	h.step(false, false)
	if len(f.started) != 1 || !h.ev.has("missed find "+ReasonUnconfirmed) {
		t.Fatalf("started %d: %v", len(f.started), h.ev.lines)
	}
	h.set.Confirmed["report"] = runbook.Confirmation{Fingerprint: "h-report"}
	h.d.Reload()
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatal("a stopped timed entry ran after confirming")
	}
}

// What let a run start is recorded, and the spec carries the MCP
// definitions' hashes (design §14.13.3, §14.13.6).
func TestRunStartSaysWhatClearedIt(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", MCPDefs: map[string]string{"gh": "abc"}, Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, f := newFakeHarness(t, 50, find, rbTask("label", "x"))
	var infos []RunInfo
	h.d.Events = &infoEvents{runEvents: h.ev, infos: &infos}
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.step(false, false)
	f.end(t, h, StatusDone)
	h.queue("label", "")
	h.step(false, false)
	if len(infos) != 2 || infos[0].ClearedBy != "confirmed" || infos[1].ClearedBy != "ledger" || f.started[0].MCPDefs["gh"] != "abc" {
		t.Fatalf("%+v %+v", infos, f.started[0].MCPDefs)
	}
}

type infoEvents struct {
	*runEvents
	infos *[]RunInfo
}

func (e *infoEvents) RunStart(r RunInfo) { *e.infos = append(*e.infos, r); e.runEvents.RunStart(r) }

// A bounced timed entry settled at start is stopped, as finish would
// (§14.13.2).
func TestCleanupStopsABouncedTimedEntry(t *testing.T) {
	report := rbTask("report", "x")
	report.Every = time.Hour
	h, f := newFakeHarness(t, 50, report)
	h.d.Fire(Fire{Schedule: "report", Kind: KindTime, Scheduled: h.now})
	h.step(false, false)
	_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[0].RunID), ChildInfo{Stopped: ReasonMCPChanged})
	if err := os.Remove(filepath.Join(h.dir, childrenFile)); err != nil {
		t.Fatal(err)
	}
	h.dispatcher(h.d.Ledger).Cleanup()
	all, _, _ := h.d.Ledger.List()
	if len(all) != 1 || all[0].State != ledger.Stopped || all[0].LastReason != ReasonMCPChanged {
		t.Fatalf("%+v", all)
	}
}

// A timed entry approved after a review runs by its approval though its
// runbook is unconfirmed; a disabled runbook is said disabled, not held
// (§14.13.2, §14.13.6).
func TestApprovedTimedEntryAndDisabledRunbook(t *testing.T) {
	report := rbTask("report", "x")
	report.Every = time.Hour
	off := rbTask("off", "x")
	off.Every = time.Hour
	off.Disabled = true
	h, f := newFakeHarness(t, 50, report, off)
	e, err := h.d.Ledger.Add(ledger.New{Runbook: "report", Source: "time", Key: "time:x", RunbookHash: "h-report", MaxAttempts: 1, State: ledger.Review, Timed: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.d.Ledger.Decide(e.ID, ledger.Decision{Name: "operator", Approved: true}, "h-report"); err != nil {
		t.Fatal(err)
	}
	h.d.Refresh()
	h.unconfirm("report", "off")
	h.step(false, false)
	if len(f.started) != 1 || f.started[0].EntryID != e.ID {
		t.Fatalf("%+v", f.started)
	}
	if h.d.HeldReason("off") != "" {
		t.Fatal("a disabled runbook was said held")
	}
}

// The heartbeat names the runbooks the worker holds until confirmed, a
// task runbook only the ledger starts as one whose tasks cannot be
// approved (pre-release pass 2, #7), and a note on .confirmed (§14.13.6).
func TestHeartbeatNamesUnconfirmedRunbooks(t *testing.T) {
	find := runbook.Runbook{Name: "find", Body: "x", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	h, _ := newFakeHarness(t, 50, find, rbTask("label", "x"))
	h.set.ConfirmedNote = ".confirmed does not read"
	h.unconfirm("find", "label")
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if !strings.Contains(notes, "the runbook find is held until confirmed") || strings.Contains(notes, "runbook label is held") ||
		!strings.Contains(notes, "the runbook label is unconfirmed, so its tasks cannot be approved") || strings.Contains(notes, "runbook find is unconfirmed, so") ||
		!strings.Contains(notes, ".confirmed does not read") {
		t.Fatalf("%s", notes)
	}
}
