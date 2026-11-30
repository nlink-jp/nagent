package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
}

func (e *runEvents) add(f string, a ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lines = append(e.lines, fmt.Sprintf(f, a...))
}
func (e *runEvents) TriggerFired(f Fire, rb, cause string) {
	e.add("fired %s %s %s %s", f.Kind, rb, cause, f.Outcome)
}
func (e *runEvents) RunStart(r RunInfo) { e.add("start %s %s", r.Runbook, r.EntryID) }
func (e *runEvents) RunEnd(r RunInfo, outcome, reason string, _ time.Duration, missing int) {
	e.add("end %s %s %s", r.Runbook, outcome, reason)
}
func (e *runEvents) LedgerState(id, rb, from, to, reason string, attempts int) {
	e.add("ledger %s %s>%s %s", rb, from, to, reason)
}
func (e *runEvents) DiscoveryResult(rb, runID string, rep, acc, dup, drop int) {
	e.add("discovery %s %d %d %d %d", rb, rep, acc, dup, drop)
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
		if r.Attempts == 0 {
			r.Attempts = 1
		}
		if r.MaxTasks == 0 {
			r.MaxTasks = 2
		}
		s.Runbooks = append(s.Runbooks, r)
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
	e, err := h.d.Ledger.Add(ledger.New{Runbook: rb, Body: body, RunbookHash: "h-" + rb, MaxAttempts: attempts, State: ledger.Queued})
	if err != nil {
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
	mu       sync.Mutex
	started  []Spec
	children []*fakeChild
}

func (f *fakeLaunch) launch(spec Spec, runDir, stdin string) (ChildProc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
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
	notes := h.d.Step(h.now, h.awake, false, false)
	if len(f.started) != 2 || len(notes) == 0 || !strings.Contains(notes[0], "daily_runs") {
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
	return d.oldestQueued()
}

type fakeSup struct {
	Recorder
	cleanups int
}

func (f *fakeSup) Cleanup()                                           { f.cleanups++ }
func (f *fakeSup) Step(time.Time, time.Duration, bool, bool) []string { return nil }
func (f *fakeSup) Reload() ([]Schedule, []string)                     { return nil, nil }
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
