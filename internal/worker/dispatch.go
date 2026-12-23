package worker

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// ErrNoRunbookSet is what Load's error is (errors.Is) when there is no
// runbook set yet, rather than one that does not load: a machine where the
// worker was installed first is not broken (design §31.3).
var ErrNoRunbookSet = errors.New("no runbook set")

// StepView is what one tick found.
type StepView struct {
	Conditions []Condition
	// SetJudged says the conditions of the runbook set were judged on this
	// tick: when not, the last ones still stand (design §31.4).
	SetJudged bool
}

// Supervisor is a Dispatcher that also runs on the worker's tick
// (design §11): the cleanup at start, one step per tick, and a reload.
type Supervisor interface {
	// Init loads the runbook set and the ledger and returns the timed
	// runbooks' schedules. It runs after the worker holds its lock: a
	// second worker that cannot run must not write the ledger (A9).
	Init() ([]Schedule, []Condition)
	// Cleanup stops what a previous worker left running and settles its
	// runs. It runs before the worker reads desired, so a worker that
	// starts stopped cleans up too (F3).
	Cleanup()
	// Step runs once per tick and returns the conditions that hold.
	Step(now time.Time, awake time.Duration, paused, upgrading bool) StepView
	// Reload reads the runbook set again and returns its schedules.
	Reload() ([]Schedule, []Condition)
	// Refresh rereads the ledger (an operator changed it).
	Refresh()
}

// LoadRetrier is a Supervisor whose set could not be read for a reason
// that passes — the set's lock held past its wait — with no set to keep:
// the worker asks it again on its own (pre-release pass 2, #2).
type LoadRetrier interface {
	RetryLoad(now time.Time) bool
}

// retryLoadEvery spaces the retries; a test shortens it.
var retryLoadEvery = 30 * time.Second

// SetReporter is a Supervisor that says which runbook set it runs, for
// the heartbeat (design §12.6, G10).
type SetReporter interface {
	SetState() (fingerprint, reloadError string)
}

// RunEvents is what the dispatcher reports (design §11.13).
type RunEvents interface {
	TriggerFired(f Fire, runbook, cause string)
	TriggerMissed(m Missed)
	RunStart(r RunInfo)
	RunEnd(r RunInfo, outcome, reason string, awake time.Duration, missing int)
	LedgerState(id, runbook, from, to, reason string, attempts int)
	DiscoveryResult(runbook, runID string, reported, accepted, duplicate, dropped, disabled int)
	// IntakeEvaluation is one perspective's verdict at intake (design
	// §15.7): never the reason.
	IntakeEvaluation(entryID, runbook, evaluator, verdict, code, modelSet string, try int)
}

// RunInfo names one child run.
type RunInfo struct {
	RunID   string
	Runbook string
	Kind    string
	EntryID string
	Attempt int
	// ModelSet is the set the child runs on (design §14.9).
	ModelSet string
	// Tokens and Denials are what the run spent and how many of its
	// calls were denied, for run.end (design §16.7).
	Tokens  int64
	Denials int
	// ClearedBy is what let the run start: "ledger", an approval, or
	// "confirmed", the operator's confirmation (design §14.13.6).
	ClearedBy string
}

// bounces are the reasons a child stops before doing the work: not an
// attempt, a ledger task back to review, the set reloaded (design §14.6,
// §14.13.3).
// bouncedBy says which of the two a bounce found changed.
func bouncedBy(reason string) string {
	if reason == ReasonMCPChanged {
		return HeldMCP
	}
	return HeldModelSet
}

func bounce(reason string) bool {
	return reason == ReasonModelSetChanged || reason == ReasonModelSetMissing || reason == ReasonMCPChanged
}

// ChildProc is a started child.
type ChildProc interface {
	PID() int
	Start() time.Time
	Done() <-chan struct{}
	ExitCode() int
	// Signal signals the child's process group.
	Signal(sig syscall.Signal)
	// Companion is the caffeinate started with it, if any.
	Companion() (pid int, start time.Time)
}

// Launcher starts a child for a run.
type Launcher func(spec Spec, runDir, stdin string) (ChildProc, error)

// Reasons a run ends with (design §11.5, §11.7).
const (
	ReasonAwakeCap    = "awake_cap"
	ReasonNoResult    = "no_result"
	ReasonInterrupted = "interrupted"
	ReasonCancelled   = "cancelled"
	// The child stopped before calling any backend: its model set is
	// gone or changed since the set was loaded (design §14.6).
	ReasonModelSetMissing = ledger.ReasonModelSetMissing
	ReasonModelSetChanged = ledger.ReasonModelSetChanged
	// ReasonModelSetHeld is a fire missed because its runbook is held
	// after its model set moved and the set did not reload.
	ReasonModelSetHeld = "model_set_held"
	// ReasonMCPChanged: the child found a named MCP server's definition
	// changed since the set was loaded (design §14.13.3).
	ReasonMCPChanged = "mcp_changed"
	// ReasonUnconfirmed: the runbook's fingerprint is not the one the
	// operator last confirmed, and no ledger approval stands behind the
	// run (design §14.13.2).
	ReasonUnconfirmed = "unconfirmed"
	// The child stopped at its token cap (design §16.2): the runbook's
	// tokens_per_run, or what was left of the day.
	ReasonTokenCap    = "token_cap"
	ReasonDailyTokens = "daily_tokens"
	// ReasonUnmetered: a destination outside this machine answered
	// without saying what it spent (Q16-6).
	ReasonUnmetered = "unmetered"
	// The ledger took no entry: it is full, or could not be written.
	ReasonLedgerFull  = "ledger_full"
	ReasonLedgerError = "ledger_error"
)

// Bounds of the dispatcher (design §11.5, §11.9).
const (
	KillGrace     = 10 * time.Second
	KeepRuns      = 30 * 24 * time.Hour
	MaxRuns       = 2000
	MaxRunsBytes  = 1 << 30
	runsTodayFile = "runs-today.json"
	reloadFile    = "reload"
)

// RequestReload writes the reload request the worker reads on SIGUSR1
// (F13).
func RequestReload(workerDir string) error {
	return writeAtomic(filepath.Join(workerDir, reloadFile), []byte("reload\n"), 0o600)
}

// takeReload reports and removes a reload request.
func takeReload(workerDir string) bool {
	p := filepath.Join(workerDir, reloadFile)
	if _, err := os.Lstat(p); err != nil {
		return false
	}
	_ = os.Remove(p)
	return true
}

// childRecord is one line of worker/children.json.
type childRecord struct {
	RunID     string    `json:"run_id"`
	Runbook   string    `json:"runbook"`
	Kind      string    `json:"kind"`
	EntryID   string    `json:"entry_id,omitempty"`
	PID       int       `json:"pid"`
	Start     time.Time `json:"start"`
	CaffPID   int       `json:"caffeinate_pid,omitempty"`
	CaffStart time.Time `json:"caffeinate_start,omitempty"`
}

type active struct {
	// day is the local day it started, whose run count it took, and
	// tokenDay the day whose tokens it is counted on (design §16.2).
	day      string
	tokenDay string
	info     RunInfo
	spec     Spec
	runDir   string
	proc     ChildProc
	awake    time.Duration // when it started, in awake time
	limit    time.Duration
	termAt   time.Duration
	reason   string
	feeds    []string
	maxTask  int
	// calls are the calls from outside the run answers (design §27.5).
	calls []string
}

// RunbookDispatcher starts the runbook set's children, one at a time
// (design §11.5), and keeps the ledger moving.
type RunbookDispatcher struct {
	Dir    string
	Ledger *ledger.Store
	Launch Launcher
	Events RunEvents
	// Load reads the runbook set. Config names the configuration file
	// for the children; the worker leaves it empty (cmd/worker.go), which
	// a child reads as the default one.
	Load   func() (*runbook.Set, error)
	Config string
	Now    func() time.Time

	mu     sync.Mutex
	set    *runbook.Set
	setErr string
	// noSet: there is no set to load, rather than one that does not.
	noSet bool
	// reloadErr is why the last load failed, "" after one that did not
	// (G10).
	reloadErr string
	// lockedOut: no set loaded because its lock was held (RetryLoad).
	lockedOut bool
	lastRetry time.Time
	// reloadNow: a child found its model set changed or gone; the set is
	// read again before anything else starts (design §14.6, D1).
	reloadNow bool
	// bounced holds a runbook whose child found its model set changed or
	// gone: while the set in use stays — its reload failed — the runbook
	// is held, as a disabled one is, rather than started to stop again at
	// every fire (first pre-release pass of addendum B, L1). A reload that
	// succeeds clears it.
	// Its value says what was found changed: HeldModelSet or HeldMCP.
	bounced map[string]string
	// intakeHeldBySet holds evaluation at intake after a child stopped on
	// a perspective's own set, until a reload succeeds; intakeHeld after
	// one ended before calling a model (design §15.6, I10, I23).
	intakeHeldBySet bool
	intakeHeld      string
	// intakeStartFailed names the entry whose evaluation child did not
	// start on the last try, for the heartbeat (#6).
	intakeStartFailed string
	// intakeAt is, per entry tried again, the awake time its next
	// evaluation may start; across a restart the entry's wall-clock
	// Next is read instead (I11).
	intakeAt  map[string]time.Duration
	cur       *active
	waiting   []Fire
	ledgerNow bool // whose turn the slot is: ledger after a fire
	index     map[string]ledger.Entry
	keys      map[string]bool
	idleFrom  time.Duration
	idleDone  map[string]bool
	idleOn    bool
	pausedRec bool
	lastAwake time.Duration
	pruned    time.Time
	// tokens is the day's tokens as this tick read them (design §16.2),
	// and unknownUsage the runs since the worker started whose usage
	// could not be read.
	tokens       dayCount
	unknownUsage int
	// mark is the ledger's mark as refresh last read it, counts, reviews
	// and unread what it listed then, and listErr why it could not (design
	// §31.4). reviews are the entries at review: whom they wait for is
	// counted from the same list as counts, not from index, which moves on
	// before the next refresh.
	mark    string
	counts  map[string]int
	reviews []ledger.Entry
	unread  int
	listErr string
	// br is the breaker as last read or written (design §16.3), and
	// breakerChange what changed since the runner last asked; binMissing
	// says the worker's binary is being swapped (§10.9).
	br            BreakerState
	breakerChange string
	binMissing    bool
	// Notifier tells the operator what was stopped and what may be
	// overturned (design §16.4); nil tells nothing.
	Notifier *Notifier
	// exhaustedOn is, per day's limit, the day it was last said reached
	// (design §16.7).
	exhaustedOn map[string]string
	// slots are the held calls from outside, a queue per runbook; calls the
	// calls not yet at an end state; handed when each runbook was last
	// handed to Fire (design §27.5).
	slots map[string][]*callSlot
	// retaken are the calls with inputs the last worker took and did not
	// answer: judged as new on the first tick (design §29.7).
	retaken []takenCall
	calls   map[string]*CallState
	handed  map[string]time.Time
}

func (d *RunbookDispatcher) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *RunbookDispatcher) runsDir() string { return RunsDir(d.Dir) }

// Init loads the set and the ledger; it returns the schedules of the
// timed runbooks.
func (d *RunbookDispatcher) Init() ([]Schedule, []Condition) {
	set, err := d.Load()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refresh()
	d.slots, d.calls = map[string][]*callSlot{}, map[string]*CallState{}
	d.loadHanded()
	d.br = ReadBreaker(d.Dir)
	if d.br.Tripped() {
		// Held from before the restart, or by a record that cannot be
		// read: said in worker.state at once (pre-release pass 1, K9).
		d.breakerChange = "tripped"
	}
	if d.Notifier != nil {
		// Under the worker's lock, as everything the worker writes
		// (pre-release pass 1, K7).
		d.Notifier.Load()
		d.Notifier.Start()
	}
	return d.reload(set, err)
}

// Reload implements Supervisor. The set is read outside the dispatcher's
// lock: reading waits on the set's own lock, which another process may
// hold (pre-release pass 1, #2).
func (d *RunbookDispatcher) Reload() ([]Schedule, []Condition) {
	set, err := d.Load()
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reload(set, err)
}

func (d *RunbookDispatcher) reload(set *runbook.Set, err error) ([]Schedule, []Condition) {
	if err != nil {
		d.reloadErr = err.Error()
		d.lockedOut = d.set == nil && errors.Is(err, runbook.ErrLocked)
		if d.lockedOut {
			// From the try that just waited: a retry right after it would
			// wait again before the first heartbeat (pre-release pass 3, #1).
			d.lastRetry = time.Now()
		}
		if d.set == nil {
			// Step says it on every tick.
			d.setErr, d.noSet = err.Error(), errors.Is(err, ErrNoRunbookSet)
			return nil, nil
		}
		// The set in use stays (design §11.2).
		return schedulesOf(d.set), []Condition{newCondition(CondReloadFailed).saying(err.Error())}
	}
	d.set, d.setErr, d.reloadErr, d.lockedOut = set, "", "", false
	d.pruneBreaker(set)
	d.pruneHanded(set)
	d.bounced = nil
	d.intakeHeldBySet, d.intakeHeld = false, ""
	d.settleMissing()
	d.stopUnconfirmed()
	d.ingestLeft()
	return schedulesOf(set), nil
}

func schedulesOf(set *runbook.Set) []Schedule {
	if set == nil {
		return nil
	}
	var out []Schedule
	for _, r := range set.Runbooks {
		if !r.Timed() || r.Disabled {
			// A disabled runbook is not scheduled (design §12.6, G5).
			continue
		}
		sc := Schedule{Name: r.Name, Every: r.Every, NoCatchUp: !r.CatchUp, Kind: KindTime}
		if r.Head.Kind == runbook.KindDiscovery {
			sc.Kind = KindDiscovery
		}
		if r.Head.Trigger.Cron != "" {
			c, err := ParseCron(r.Head.Trigger.Cron)
			if err != nil {
				continue
			}
			sc.Cron = &c
		}
		out = append(out, sc)
	}
	return out
}

// RetryLoad implements LoadRetrier: true when a child found its model
// set changed or gone, and when no set is loaded because the lock was
// held, at most once per retryLoadEvery.
func (d *RunbookDispatcher) RetryLoad(now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reloadNow {
		d.reloadNow = false
		return true
	}
	if !d.lockedOut || now.Sub(d.lastRetry) < retryLoadEvery {
		return false
	}
	d.lastRetry = now
	return true
}

// SetState implements SetReporter.
func (d *RunbookDispatcher) SetState() (string, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fp := ""
	if d.set != nil {
		fp = d.set.Fingerprint
	}
	return fp, d.reloadErr
}

// Refresh implements Supervisor.
func (d *RunbookDispatcher) Refresh() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refresh()
}

func (d *RunbookDispatcher) refresh() {
	// Never nil: a ledger that does not list leaves them empty, and Fire
	// and ingest write to them (A9).
	if d.index == nil {
		d.index, d.keys = map[string]ledger.Entry{}, map[string]bool{}
	}
	// The mark first: a change made while the list is read shows as a
	// mark that moved, and is read on the next tick.
	mark, _ := d.Ledger.Mark()
	all, bad, err := d.Ledger.List()
	if err != nil {
		d.listErr = err.Error()
		return
	}
	d.mark, d.listErr, d.unread = mark, "", bad
	d.counts, d.reviews = CountStates(all), nil
	d.index = map[string]ledger.Entry{}
	d.keys = map[string]bool{}
	for _, e := range all {
		if e.Key != "" {
			d.keys[e.Runbook+"\x00"+e.Key] = true
		}
		if !e.Terminal() {
			d.index[e.ID] = e
		}
		if e.State == ledger.Review {
			d.reviews = append(d.reviews, e)
		}
	}
}

// settleMissing fails the waiting entries of a runbook the set no longer
// has (F8).
func (d *RunbookDispatcher) settleMissing() {
	if d.set == nil {
		return
	}
	for id, e := range d.index {
		if _, ok := d.set.Find(e.Runbook); ok || (e.State != ledger.Review && e.State != ledger.Queued) {
			continue
		}
		if ne, err := d.Ledger.Move(id, []string{ledger.Review, ledger.Queued}, ledger.Failed, ledger.ReasonRunbookMissing, func(x *ledger.Entry) { x.MaxAttempts = x.Attempts }); err == nil {
			d.ledgerEvent(e, ne)
			delete(d.index, id)
		}
	}
}

func (d *RunbookDispatcher) ledgerEvent(before, after ledger.Entry) {
	if d.Events == nil {
		return
	}
	// A failure that went back to the queue is two moves; report both.
	if n := len(after.History); n >= 2 && after.History[n-1].From == ledger.Failed && before.State != ledger.Failed {
		h := after.History[n-2]
		d.Events.LedgerState(after.ID, after.Runbook, h.From, h.To, h.Reason, after.Attempts)
	}
	last := after.History[len(after.History)-1]
	d.Events.LedgerState(after.ID, after.Runbook, last.From, last.To, last.Reason, after.Attempts)
}

// Running implements Dispatcher: the runbook's previous fire is still
// at work, or waiting for the slot.
func (d *RunbookDispatcher) Running(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.running(name)
}

func (d *RunbookDispatcher) running(name string) bool {
	if d.cur != nil && d.cur.info.Runbook == name {
		return true
	}
	for _, f := range d.waiting {
		if f.Schedule == name {
			return true
		}
	}
	for _, e := range d.index {
		if e.Runbook == name && e.Timed && !e.Terminal() {
			return true
		}
	}
	return false
}

// Fire implements Dispatcher: a discovery waits for the slot; a timed
// task becomes a queued ledger entry (design §11.10).
func (d *RunbookDispatcher) Fire(f Fire) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fire(f)
}

// fire is Fire under the lock. A fire of calls from outside settles them
// on every path that does not hand them on (design §27.5), but one: when
// the ledger takes no entry, a fire with inputs is left to its caller, who
// is told why and keeps it held (design §29.6).
func (d *RunbookDispatcher) fire(f Fire) string {
	if d.set == nil {
		d.endCalls(f.Calls, CallDropped, CallNoSet)
		return ""
	}
	rb, ok := d.set.Find(f.Schedule)
	if !ok || rb.Disabled {
		why := CallNoRunbook
		if ok {
			why = CallDisabled
		}
		d.endCalls(f.Calls, CallDropped, why)
		return ""
	}
	if why := d.heldReason(rb); why != "" {
		d.missed(f, why)
		d.endCalls(f.Calls, CallDropped, why)
		return ""
	}
	if rb.Head.Kind == runbook.KindDiscovery {
		d.waiting = append(d.waiting, f)
		d.markHanded(rb.Name, f.At)
		if len(f.Calls) > 0 {
			_ = d.setCalls(f.Calls, CallFired, "", func(s *CallState) { s.Kind = rb.Head.Kind })
		}
		return ""
	}
	source, key := "time", "time:"+f.Scheduled.UTC().Format(time.RFC3339)
	if f.Kind == KindExternal && len(f.Calls) > 0 {
		source, key = KindExternal, callKey(f.Calls[0])
	}
	e, err := d.Ledger.Add(ledger.New{Runbook: rb.Name, Source: source, Key: key,
		RunbookHash: rb.Hash, MaxAttempts: rb.Attempts, State: ledger.Queued, Timed: true, Inputs: f.Inputs})
	if err != nil {
		// Not dropped in silence (step 1's rule; A5).
		reason := ReasonLedgerError
		if errors.Is(err, ledger.ErrFull) {
			reason = ReasonLedgerFull
		}
		if len(f.Inputs) > 0 {
			return reason
		}
		d.missed(f, reason)
		d.endCalls(f.Calls, CallDropped, reason)
		return ""
	}
	d.index[e.ID] = e
	d.markHanded(rb.Name, f.At)
	if len(f.Calls) > 0 {
		_ = d.setCalls(f.Calls, CallFired, "", func(s *CallState) { s.Kind, s.EntryID = rb.Head.Kind, e.ID })
	}
	if d.Events != nil {
		d.Events.TriggerFired(f, rb.Name, "")
		d.Events.LedgerState(e.ID, e.Runbook, "", e.State, source, 0)
	}
	return ""
}

// missed records a fire that does not start.
func (d *RunbookDispatcher) missed(f Fire, why string) {
	if d.Events != nil {
		d.Events.TriggerMissed(Missed{Schedule: f.Schedule, Kind: f.Kind, Count: 1, From: f.Scheduled, To: f.Scheduled, Reason: why})
	}
}

// Busy implements Children.
func (d *RunbookDispatcher) Busy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cur != nil
}

// Names implements Children.
func (d *RunbookDispatcher) Names() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur == nil {
		return nil
	}
	s := d.cur.info.Runbook + " (" + d.cur.info.Kind
	if d.cur.info.EntryID != "" {
		s += ", " + d.cur.info.EntryID
	}
	s += fmt.Sprintf(", up to %s awake)", d.cur.limit)
	return []string{s}
}

// StopAll implements Children: SIGTERM, then SIGKILL after wait, and the
// run ends as interrupted (design §11.5).
func (d *RunbookDispatcher) StopAll(wait time.Duration) {
	d.mu.Lock()
	cur := d.cur
	d.mu.Unlock()
	if cur == nil {
		return
	}
	cur.proc.Signal(syscall.SIGTERM)
	select {
	case <-cur.proc.Done():
	case <-time.After(wait):
		d.kill(cur)
		<-cur.proc.Done()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if cur.reason == "" {
		cur.reason = ReasonInterrupted
	}
	d.finish(cur, d.lastAwake)
}

func (d *RunbookDispatcher) kill(a *active) {
	a.proc.Signal(syscall.SIGKILL)
	proctree.Kill(ReadDescendants(a.runDir), syscall.SIGKILL)
}

// Cleanup implements Supervisor (F3, F9).
func (d *RunbookDispatcher) Cleanup() {
	d.mu.Lock()
	defer d.mu.Unlock()
	var recs []childRecord
	if b, err := readNoFollow(filepath.Join(d.Dir, childrenFile), maxRecordBytes); err == nil {
		_ = json.Unmarshal(b, &recs)
	}
	for _, r := range recs {
		d.stopLeftover(r)
	}
	_ = os.Remove(filepath.Join(d.Dir, childrenFile))
	d.refresh()
	for id, e := range d.index {
		if e.State != ledger.Running {
			continue
		}
		runID := ""
		if len(e.Runs) > 0 && ledger.ValidID(e.Runs[len(e.Runs)-1]) {
			runID = e.Runs[len(e.Runs)-1]
		}
		done, setGone := false, ""
		if runID != "" {
			runDir := filepath.Join(d.runsDir(), runID)
			// A child the worker started but had not recorded yet (it died
			// in between) names itself in child.json (A6).
			info, err := ReadChildInfo(runDir)
			if err == nil && info.PID > 0 {
				d.stopLeftover(childRecord{RunID: runID, PID: info.PID, Start: info.Start})
			}
			if bounce(info.Stopped) {
				setGone = info.Stopped
			}
			if res, ok, _ := ReadResult(runDir); ok {
				done = res.Status == StatusDone
			}
		}
		if setGone != "" {
			// It stopped before doing the work, as finish would have
			// settled it had the worker lived (first pre-release pass of
			// addendum B, L3).
			if ne, err := d.sendBack(e, setGone); err == nil {
				d.ledgerEvent(e, ne)
			}
			continue
		}
		reason := ledger.ReasonWorkerRestarted
		if done {
			reason = ""
		}
		if ne, err := d.Ledger.Finish(id, done, reason); err == nil {
			d.ledgerEvent(e, ne)
			d.notifyEnd(ne)
		}
	}
	d.ingestLeft()
	d.countLeft()
	d.refresh()
	d.settleCallsAtStart()
}

// ingestLeft ingests every discovery run that reported tasks and was not
// ingested — a worker died first (F9) — with the feeds and max_tasks of
// the runbook the worker loaded, not those of the file on disk (A8,
// F14). With no set loaded it waits for one (C6); a run whose runbook is
// gone is closed with everything dropped.
func (d *RunbookDispatcher) ingestLeft() {
	if d.set == nil {
		return
	}
	f, err := os.Open(d.runsDir())
	if err != nil {
		return
	}
	names, _ := f.Readdirnames(MaxRuns * 2)
	_ = f.Close()
	sort.Strings(names)
	for _, id := range names {
		if !ledger.ValidID(id) || (d.cur != nil && d.cur.info.RunID == id) {
			continue
		}
		runDir := filepath.Join(d.runsDir(), id)
		if _, err := os.Lstat(filepath.Join(runDir, TasksFile)); err != nil {
			continue
		}
		if _, err := os.Lstat(filepath.Join(runDir, IngestedFile)); err == nil {
			continue
		}
		spec, err := ReadSpec(filepath.Join(runDir, SpecFile), d.runsDir(), "")
		if err != nil {
			continue
		}
		rb, ok := d.set.Find(spec.Runbook)
		if !ok || rb.Head.Kind != runbook.KindDiscovery {
			spec.Feeds, spec.MaxTasks = nil, 0 // everything dropped
		} else {
			spec.Feeds, spec.MaxTasks = rb.Head.Feeds, rb.MaxTasks
		}
		d.ingest(spec, runDir)
	}
}

// StopLeftovers stops the children a worker recorded, with what they
// started, each only if its start time is the one recorded. The ledger
// is settled by the next worker's cleanup (F3).
func StopLeftovers(workerDir string) {
	var recs []childRecord
	if b, err := readNoFollow(filepath.Join(workerDir, childrenFile), maxRecordBytes); err == nil {
		_ = json.Unmarshal(b, &recs)
	}
	d := &RunbookDispatcher{Dir: workerDir}
	for _, r := range recs {
		d.stopLeftover(r)
	}
}

// stopLeftover stops a child, its caffeinate and its descendants, each
// only if its start time is the one recorded (design §11.5).
func (d *RunbookDispatcher) stopLeftover(r childRecord) {
	if !ledger.ValidID(r.RunID) {
		r.RunID = "" // never a path from an id that is not one (A8)
	}
	if r.PID == 0 && r.RunID != "" {
		// Recorded before it started (C1): the child names itself.
		if info, err := ReadChildInfo(filepath.Join(d.runsDir(), r.RunID)); err == nil {
			r.PID, r.Start = info.PID, info.Start
		}
	}
	t, err := proctree.Snapshot()
	if err != nil {
		return
	}
	var procs []proctree.Proc
	if p := (proctree.Proc{PID: r.PID, PGID: r.PID, Start: r.Start}); t.Alive(p) {
		procs = append(procs, p)
		procs = append(procs, t.Descendants(r.PID)...)
	}
	if r.RunID != "" {
		procs = append(procs, ReadDescendants(filepath.Join(d.runsDir(), r.RunID))...)
	}
	if r.CaffPID > 0 {
		procs = append(procs, proctree.Proc{PID: r.CaffPID, PGID: r.CaffPID, Start: r.CaffStart})
	}
	proctree.Kill(procs, syscall.SIGTERM)
	deadline := time.Now().Add(KillGrace)
	for time.Now().Before(deadline) {
		t, _ := proctree.Snapshot()
		alive := false
		for _, p := range procs {
			alive = alive || t.Alive(p)
		}
		if !alive {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	proctree.Kill(procs, syscall.SIGKILL)
}

// Step implements Supervisor.
func (d *RunbookDispatcher) Step(now time.Time, awake time.Duration, paused, upgrading bool) StepView {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastAwake = awake
	// Every change moves the ledger's mark, one by another process too:
	// a signal that did not arrive costs a tick, not the day (§31.4).
	if m, _ := d.Ledger.Mark(); m != d.mark || d.listErr != "" {
		d.refresh()
	}
	notes := d.breakerNotes()
	if d.listErr != "" {
		notes = append(notes, newCondition(CondLedgerUnreadable).saying(d.listErr))
	}
	if d.Notifier != nil {
		d.Notifier.Flush()
		notes = append(notes, d.Notifier.Notes()...)
	}
	if d.cur != nil {
		d.watch(awake)
	}
	// A tripped breaker holds as paused here too, whoever drives the
	// dispatcher (design §16.3) — read after watch, whose run's end may
	// have tripped it on this very tick (pre-release pass 1, K1).
	paused = paused || d.br.Tripped()
	if d.reloadNow {
		// Nothing starts on the set that sent the run back, and nothing is
		// judged against it.
		return StepView{Conditions: notes}
	}
	if now.Sub(d.pruned) > time.Hour {
		d.pruned = now
		_, _ = d.Ledger.Prune()
		d.pruneRuns(now)
		d.pruneCalls(now)
	}
	if d.set == nil {
		code := CondSetNotInUse
		if d.noSet {
			code = CondNoRunbookSet
		}
		return StepView{Conditions: append(notes, newCondition(code).saying(d.setErr))}
	}
	if len(d.set.Runbooks) == 0 {
		notes = append(notes, newCondition(CondNoRunbooks))
	}
	// Said whatever else holds the day (design §17.9).
	notes = append(notes, d.neverStarting()...)
	for _, name := range sortedNames(d.bounced) {
		notes = append(notes, newCondition(CondRunbookHeld).on(SubjectRunbook, name).with(Values{Why: d.bounced[name]}))
	}
	// The runbooks it holds until the operator confirms them (§14.13.6).
	// A task without a schedule is not held, but its tasks cannot be
	// approved: it is named too, so the heartbeat and the count agree
	// (pre-release pass 2, #7).
	for _, rb := range d.set.Runbooks {
		if rb.Disabled || d.setHeld(rb.Name) || d.set.IsConfirmed(rb) {
			continue
		}
		blocks := BlocksRuns
		if !rb.RunsUnapproved() {
			blocks = BlocksApprovals
		}
		why, changed := d.set.WhyUnconfirmed(rb)
		notes = append(notes, newCondition(CondRunbookUnconfirmed).on(SubjectRunbook, rb.Name).with(Values{Blocks: blocks, Why: why, Changed: changed}))
	}
	if d.set.ConfirmedNote != "" {
		notes = append(notes, newCondition(CondConfirmationsUnread).saying(d.set.ConfirmedNote))
	}
	// Where the evaluation at intake stands, every tick (#2).
	iv := d.intakeView(now, awake)
	notes = append(notes, iv.notes...)
	if id := d.intakeStartFailed; id != "" {
		// Said while it still holds: the entry still waits for an
		// evaluation that nothing else holds (pre-release pass 2, #2).
		if e, ok := d.index[id]; ok && e.State == ledger.Review && e.ApprovedBy == "" && !iv.held {
			notes = append(notes, newCondition(CondEvaluationNotStarted).on(SubjectEntry, id))
		} else {
			d.intakeStartFailed = ""
		}
	}
	// The day's counts, read and not written: said whether or not the slot
	// is free (design §31.4).
	notes = append(notes, d.dayConditions(now)...)
	view := StepView{Conditions: notes, SetJudged: true}
	if paused {
		d.dropWaiting()
		d.idleOn = false
		if !d.pausedRec && d.couldStart() && d.Events != nil {
			d.Events.TriggerFired(Fire{Schedule: "ledger", Kind: KindState, At: now, Outcome: OutcomePaused}, "", "ledger")
		}
		d.pausedRec = d.couldStart()
		return view
	}
	d.pausedRec = false
	if upgrading || d.cur != nil {
		// The idle period ends when other work runs, not when the idle
		// runbook itself does (A1): its own run would restart the count
		// and loop it all day.
		if upgrading || d.cur.info.Kind != runbook.KindIdle {
			d.idleOn = false
		}
		return view
	}
	// Nothing starts on a day whose tokens are used up (design §16.2).
	d.tokens = d.tokensToday(now)
	if d.tokens.Unreadable {
		// Taken as used up, and written so: the next day counts afresh
		// (J15).
		d.tokens.N, d.tokens.Unreadable, d.tokens.Taken = d.set.Decl.Budget.DailyTokens, false, true
		_ = writeDayCount(filepath.Join(d.Dir, tokensTodayFile), "tokens", d.tokens)
		d.exhausted("tokens", d.tokens.Day, d.tokens.N, d.set.Decl.Budget.DailyTokens, true)
		return view
	}
	if d.tokens.N >= d.set.Decl.Budget.DailyTokens {
		d.exhausted("tokens", d.tokens.Day, d.tokens.N, d.set.Decl.Budget.DailyTokens, false)
		return view
	}
	// The slot goes to an evaluation first: it is short, and counted
	// apart from the runs (design §15.2, Q15-5, Q15-6).
	if d.startIntake(iv, awake) {
		d.intakeStartFailed = ""
		d.idleOn = false
		return view
	}
	runs := d.runsToday(now)
	if runs.Unreadable {
		// Taken as the day's limit reached, and written so: the next day
		// counts afresh (§16.2, J15).
		runs.N, runs.Unreadable, runs.Taken = int64(d.set.Decl.Budget.DailyRuns), false, true
		_ = writeDayCount(filepath.Join(d.Dir, runsTodayFile), "runs", runs)
		d.exhausted("runs", runs.Day, runs.N, int64(d.set.Decl.Budget.DailyRuns), true)
		return view
	}
	if runs.N >= int64(d.set.Decl.Budget.DailyRuns) {
		d.exhausted("runs", runs.Day, runs.N, int64(d.set.Decl.Budget.DailyRuns), false)
		return view
	}
	if d.startNext(now, awake) {
		runs.N++
		_ = writeDayCount(filepath.Join(d.Dir, runsTodayFile), "runs", runs)
		if d.cur != nil {
			// The day it is counted on, a later one when the clock went
			// back (§16.2, J16).
			d.cur.day = runs.Day
		}
	}
	return view
}

// dayConditions is what the day's tokens and runs hold back, judged by
// reading alone: taking an unreadable count as used up, and telling of a
// limit, stay with the slot (design §31.4). It leaves the day's tokens in
// d.tokens.
func (d *RunbookDispatcher) dayConditions(now time.Time) []Condition {
	var out []Condition
	d.tokens = d.tokensToday(now)
	runs := d.runsToday(now)
	out = append(out, dayLimit(LimitTokens, d.tokens, d.set.Decl.Budget.DailyTokens)...)
	if !d.tokens.Unreadable && d.tokens.N < d.set.Decl.Budget.DailyTokens {
		out = append(out, d.waitingForTokens()...)
	}
	out = append(out, dayLimit(LimitRuns, runs, int64(d.set.Decl.Budget.DailyRuns))...)
	if d.unknownUsage > 0 {
		out = append(out, newCondition(CondRunsWithoutUsage).with(Values{Count: num(d.unknownUsage)}))
	}
	return out
}

// dayLimit is the condition of one of the day's counts: unreadable, for
// as long as the count that stands in for it holds the day, or used up.
func dayLimit(name string, c dayCount, limit int64) []Condition {
	switch {
	case c.Unreadable || (c.Taken && c.N >= limit):
		return []Condition{newCondition(CondCountUnreadable).on(SubjectLimit, name)}
	case c.N >= limit:
		return []Condition{newCondition(CondLimitReached).on(SubjectLimit, name).with(Values{Used: num(c.N), Max: num(limit)})}
	}
	return nil
}

// couldStart says whether there is work the slot would take.
func (d *RunbookDispatcher) couldStart() bool {
	if len(d.waiting) > 0 {
		return true
	}
	for _, e := range d.index {
		if e.State == ledger.Queued && !d.held(e) {
			return true
		}
	}
	return false
}

// held reports whether an entry's runbook is disabled: it is neither
// started nor counted as queued work, and keeps its state until the
// runbook is enabled again (design §12.6, G5).
func (d *RunbookDispatcher) held(e ledger.Entry) bool {
	if d.set == nil {
		return false
	}
	rb, ok := d.set.Find(e.Runbook)
	return ok && (rb.Disabled || d.setHeld(rb.Name))
}

// The scheduler finds HeldReporter by a type assertion, which a renamed
// method would fail without a word (pre-release pass 2, #3).
var _ HeldReporter = (*RunbookDispatcher)(nil)

// HeldReason implements HeldReporter: why a fire of the schedule would
// not start now, "" when nothing holds it (design §14.13.2, V6).
func (d *RunbookDispatcher) HeldReason(schedule string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.set == nil {
		return ""
	}
	rb, ok := d.set.Find(schedule)
	if !ok || rb.Disabled {
		return ""
	}
	return d.heldReason(rb)
}

// heldReason is why a run no ledger approval stands behind does not
// start: the set did not reload after a bounce, or the runbook is not
// confirmed as it is.
func (d *RunbookDispatcher) heldReason(rb runbook.Runbook) string {
	switch {
	case d.setHeld(rb.Name):
		return ReasonModelSetHeld
	case !d.set.IsConfirmed(rb):
		return ReasonUnconfirmed
	}
	return ""
}

// timedUnapproved is a timed entry no ledger approval stands behind: it
// runs only on a confirmed runbook (§14.13.2).
func timedUnapproved(e ledger.Entry) bool { return e.Timed && e.ApprovedHash == "" }

// stopUnconfirmed stops the queued timed entries of runbooks that are
// not confirmed as they are: confirming later does not run a fire from
// before (V7).
func (d *RunbookDispatcher) stopUnconfirmed() {
	if d.set == nil {
		return
	}
	for id, e := range d.index {
		if e.State != ledger.Queued || !timedUnapproved(e) {
			continue
		}
		rb, ok := d.set.Find(e.Runbook)
		if !ok || rb.Disabled || d.set.IsConfirmed(rb) {
			continue
		}
		if ne, err := d.Ledger.Move(id, []string{ledger.Queued}, ledger.Stopped, ReasonUnconfirmed, nil); err == nil {
			d.ledgerEvent(e, ne)
			delete(d.index, id)
		}
	}
}

// sendBack settles a bounced run's entry (§14.6, §14.13.2): a ledger
// task goes back to review uncounted; a timed entry no approval stands
// behind is stopped, its runbook now unconfirmed.
func (d *RunbookDispatcher) sendBack(e ledger.Entry, reason string) (ledger.Entry, error) {
	if timedUnapproved(e) {
		return d.Ledger.Move(e.ID, []string{ledger.Running}, ledger.Stopped, reason, nil)
	}
	return d.Ledger.BackToReview(e.ID, reason)
}

// setHeld reports whether a runbook is held because its child found its
// model set changed or gone and the set has not reloaded since.
func (d *RunbookDispatcher) setHeld(name string) bool {
	return d.bounced[name] != ""
}

func (d *RunbookDispatcher) dropWaiting() {
	why := CallPaused
	if d.br.Tripped() {
		why = CallBreaker
	}
	for _, f := range d.waiting {
		d.dropPaused(f, why)
	}
	d.waiting = nil
}

func (d *RunbookDispatcher) dropPaused(f Fire, why string) {
	f.Outcome = OutcomePaused
	if d.Events != nil {
		d.Events.TriggerFired(f, f.Schedule, "")
	}
	d.endCalls(f.Calls, CallDropped, why)
}

// runsToday reads the day's runs (design §11.6), failing closed on a
// file it cannot read (§16.2, J15).
func (d *RunbookDispatcher) runsToday(now time.Time) dayCount {
	return readDayCount(filepath.Join(d.Dir, runsTodayFile), "runs", now)
}

// startNext starts the next child: a waiting fire and a queued entry
// take turns (F15), idle only when neither is there.
func (d *RunbookDispatcher) startNext(now time.Time, awake time.Duration) bool {
	queued := d.oldestQueuedFitting()
	switch {
	case len(d.waiting) > 0 && (queued == nil || !d.ledgerNow):
		f := d.waiting[0]
		d.waiting = d.waiting[1:]
		d.ledgerNow = true
		d.idleOn = false
		rb, ok := d.set.Find(f.Schedule)
		if !ok || rb.Disabled {
			why := CallNoRunbook
			if ok {
				why = CallDisabled
			}
			d.endCalls(f.Calls, CallDropped, why)
			return false
		}
		// Nor a call's, when the operator paused and resumed between two
		// steps (design §29.6).
		if len(f.Calls) > 0 && StoppedSince(d.Dir, f.Scheduled) {
			d.dropPaused(f, CallPaused)
			return false
		}
		// A fire that waited from before a reload that left it unconfirmed
		// does not start (§14.13.8).
		if why := d.heldReason(rb); why != "" {
			d.missed(f, why)
			d.endCalls(f.Calls, CallDropped, why)
			return false
		}
		// Nor do inputs the runbook no longer takes (design §29.6).
		inputs, problem := rb.CheckInputs(f.Inputs)
		if problem != nil {
			d.missed(f, problem.Code)
			d.endCalls(f.Calls, CallDropped, problem.Code)
			return false
		}
		f.Inputs = inputs
		late := now.Sub(f.Scheduled)
		f.At, f.Late, f.Outcome = now, late, OutcomeOnTime
		if late > onTimeWithin {
			f.Outcome = OutcomeLate
		}
		runID := ledger.NewID(d.now())
		if err := d.startedCalls(f.Calls, runID); err != nil {
			// Not started without the record that it was (design §29.7):
			// it stays first, and is tried on the next tick.
			d.waiting = append([]Fire{f}, d.waiting...)
			return false
		}
		if d.Events != nil {
			d.Events.TriggerFired(f, rb.Name, "")
		}
		return d.start(rb, nil, runID, f.Calls, inputs, awake)
	case queued != nil:
		d.ledgerNow = false
		d.idleOn = false
		e := *queued
		rb, ok := d.set.Find(e.Runbook)
		if !ok {
			d.settleMissing()
			return false
		}
		if !e.Reviewed() {
			// Queued without passing review — never run it so (a second
			// line behind Retry's).
			if ne, err := d.Ledger.Move(e.ID, []string{ledger.Queued}, ledger.Review, ledger.ReasonNotReviewed, nil); err == nil {
				d.index[e.ID] = ne
				d.ledgerEvent(e, ne)
			}
			return false
		}
		if timedUnapproved(e) && !d.set.IsConfirmed(rb) {
			// Back from a cleanup, or queued before its runbook changed.
			d.stopUnconfirmed()
			return false
		}
		if e.ApprovedHash != "" && e.ApprovedHash != rb.Hash {
			// Approved for another version of the runbook (F8).
			if ne, err := d.Ledger.Move(e.ID, []string{ledger.Queued}, ledger.Review, ledger.ReasonRunbookChanged, func(x *ledger.Entry) { x.ApprovedHash = "" }); err == nil {
				d.index[e.ID] = ne
				d.ledgerEvent(e, ne)
			}
			return false
		}
		// The inputs it was put in with, held to the runbook as it is now
		// (design §29.9): it may have changed, or a file may be gone.
		inputs, why := d.entryInputs(rb, e)
		if why != "" {
			if ne, err := d.Ledger.Move(e.ID, []string{ledger.Queued}, ledger.Stopped, why, nil); err == nil {
				d.ledgerEvent(e, ne)
				delete(d.index, e.ID)
			}
			return false
		}
		if d.Events != nil {
			d.Events.TriggerFired(Fire{Schedule: "ledger", Kind: KindState, At: now, Outcome: OutcomeOnTime}, rb.Name, "ledger")
		}
		return d.start(rb, &e, ledger.NewID(d.now()), nil, inputs, awake)
	}
	return d.idle(now, awake)
}

// entryInputs are the inputs an entry's run gets, or why it cannot run.
func (d *RunbookDispatcher) entryInputs(rb runbook.Runbook, e ledger.Entry) (map[string]string, string) {
	kept, err := d.Ledger.Inputs(e)
	if err != nil {
		return nil, ledger.ReasonInputUnreadable
	}
	inputs, problem := rb.CheckInputs(kept)
	if problem != nil {
		return nil, problem.Code
	}
	return inputs, ""
}

// oldestQueuedFitting is the oldest queued entry whose task may start
// on what is left of the day (design §16.2, Q16-5).
func (d *RunbookDispatcher) oldestQueuedFitting() *ledger.Entry {
	var ids []string
	for id, e := range d.index {
		if e.State == ledger.Queued && !d.held(e) && d.fits(e) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	e := d.index[ids[0]]
	return &e
}

// idle starts each idle runbook once per idle period (design §11.11).
func (d *RunbookDispatcher) idle(now time.Time, awake time.Duration) bool {
	if !d.idleOn {
		d.idleOn, d.idleFrom, d.idleDone = true, awake, map[string]bool{}
		return false
	}
	for _, rb := range d.set.Runbooks {
		if rb.Head.Kind != runbook.KindIdle || rb.Disabled || d.heldReason(rb) != "" || d.idleDone[rb.Name] || awake-d.idleFrom < rb.Idle {
			continue
		}
		d.idleDone[rb.Name] = true
		if d.Events != nil {
			d.Events.TriggerFired(Fire{Schedule: rb.Name, Kind: KindState, At: now, Outcome: OutcomeOnTime}, rb.Name, "idle")
		}
		return d.start(rb, nil, ledger.NewID(d.now()), nil, nil, awake)
	}
	return false
}

// start launches one child; calls are the calls from outside behind a
// discovery's fire, already recorded as started by runID, which follow the
// run (design §27.5, §29.7). inputs are what the run was called with.
func (d *RunbookDispatcher) start(rb runbook.Runbook, e *ledger.Entry, runID string, calls []string, inputs map[string]string, awake time.Duration) bool {
	spec := Spec{RunID: runID, Runbook: rb.Name, Kind: rb.Head.Kind, Body: rb.Body, Hash: rb.Hash,
		Criteria: rb.Head.Done.Criteria, Project: rb.Project, AddDirs: rb.AddDirs, ReadDirs: rb.ReadDirs,
		Tools: rb.Tools, ShellLane: rb.ShellLane, Feeds: rb.Head.Feeds, MaxTasks: rb.MaxTasks, MaxTurns: rb.MaxTurns, Config: d.Config,
		ModelSet: rb.ModelSet, Dests: rb.Dests, MCPDefs: rb.MCPDefs, Inputs: specInputs(rb, inputs)}
	spec.TokenCap, spec.CapReason = d.tokenCap(rb)
	info := RunInfo{RunID: runID, Runbook: rb.Name, Kind: rb.Head.Kind, ModelSet: rb.ModelSet, ClearedBy: "confirmed"}
	if e != nil && e.ApprovedHash != "" {
		info.ClearedBy = "ledger"
		if e.ApprovedBy == ledger.ApprovedByIntake {
			// Approved by the evaluators at intake (design §15.7, I19).
			info.ClearedBy = "intake"
		}
	}
	stdin := ""
	if e != nil {
		ne, err := d.Ledger.Start(e.ID, runID)
		if err != nil {
			d.refresh()
			return false
		}
		d.index[e.ID] = ne
		d.ledgerEvent(*e, ne)
		spec.EntryID, info.EntryID, info.Attempt = e.ID, e.ID, ne.Attempts
		if stdin, err = d.Ledger.Body(e.ID); err != nil {
			stdin = ""
		}
	}
	runDir, err := WriteSpec(d.runsDir(), spec)
	if err == nil {
		// Recorded before it starts, by run id: a worker that dies between
		// the start and the record still finds it through the child.json
		// the child writes first (C1).
		d.recordPending(info)
		var proc ChildProc
		if proc, err = d.Launch(spec, runDir, stdin); err == nil {
			d.cur = &active{day: d.now().Local().Format("2006-01-02"), tokenDay: d.tokens.Day, info: info, spec: spec, runDir: runDir, proc: proc, awake: awake, limit: rb.Awake,
				feeds: rb.Head.Feeds, maxTask: rb.MaxTasks, calls: calls}
			d.recordChildren()
			if d.Events != nil {
				d.Events.RunStart(info)
			}
			return true
		}
	}
	// It did not start: the attempt counts as a failure, and so does the
	// breaker, unless the binary is being swapped (design §16.3).
	d.strike(rb.Name, runID, StatusFailed, "start_failed", 0)
	d.endCalls(calls, CallFailed, CallStartFailed)
	if e != nil {
		before := d.index[e.ID]
		if ne, ferr := d.Ledger.Finish(e.ID, false, "start_failed"); ferr == nil {
			if ne.Terminal() {
				delete(d.index, ne.ID)
			} else {
				d.index[ne.ID] = ne
			}
			d.ledgerEvent(before, ne)
			d.notifyEnd(ne)
		}
	}
	return true
}

func (d *RunbookDispatcher) recordPending(info RunInfo) {
	b, _ := json.Marshal([]childRecord{{RunID: info.RunID, Runbook: info.Runbook, Kind: info.Kind, EntryID: info.EntryID}})
	_ = writeAtomic(filepath.Join(d.Dir, childrenFile), b, 0o600)
}

func (d *RunbookDispatcher) recordChildren() {
	var recs []childRecord
	if a := d.cur; a != nil {
		r := childRecord{RunID: a.info.RunID, Runbook: a.info.Runbook, Kind: a.info.Kind, EntryID: a.info.EntryID,
			PID: a.proc.PID(), Start: a.proc.Start()}
		r.CaffPID, r.CaffStart = a.proc.Companion()
		recs = append(recs, r)
	}
	b, _ := json.Marshal(recs)
	_ = writeAtomic(filepath.Join(d.Dir, childrenFile), b, 0o600)
}

// watch enforces the per-run cap and a cancel, and settles a child that
// ended (design §11.5).
func (d *RunbookDispatcher) watch(awake time.Duration) {
	a := d.cur
	select {
	case <-a.proc.Done():
		d.finish(a, awake)
		return
	default:
	}
	switch {
	case a.termAt > 0:
		if awake-a.termAt > KillGrace {
			d.kill(a)
		}
	case awake-a.awake > a.limit:
		a.reason, a.termAt = ReasonAwakeCap, awake
		a.proc.Signal(syscall.SIGTERM)
	case a.info.Kind == KindIntake:
		// An evaluation whose entry left review — the operator decided or
		// cancelled it — is stopped: its result would move nothing (#16).
		if e, err := d.Ledger.Get(a.info.EntryID); err == nil && e.State != ledger.Review {
			a.reason, a.termAt = ReasonCancelled, awake
			a.proc.Signal(syscall.SIGTERM)
		}
	case a.info.EntryID != "":
		if e, err := d.Ledger.Get(a.info.EntryID); err == nil && e.CancelRequested {
			a.reason, a.termAt = ReasonCancelled, awake
			a.proc.Signal(syscall.SIGTERM)
		}
	}
}

// finish settles a run that ended.
func (d *RunbookDispatcher) finish(a *active, awake time.Duration) {
	if d.cur != a {
		return
	}
	d.cur = nil
	// worker/children is rewritten last, after ingest and the ledger are
	// settled: a worker that dies before then finds the run there and
	// settles it at start (A4).
	defer d.recordChildren()
	// What the run left behind — a command it put in the background —
	// ends with it (A2).
	proctree.Kill(ReadDescendants(a.runDir), syscall.SIGKILL)
	u, _ := d.countTokens(a.runDir, a.tokenDay, a.info)
	res, ok, _ := ReadResult(a.runDir)
	info, _ := ReadChildInfo(a.runDir)
	// child.json can be rewritten: what it says stopped the run is closed
	// in the known reasons before it reaches the ledger, the breaker or
	// telemetry (pre-release pass 1, K5). Unknown, it counts as a failure.
	info.Stopped = noticeReason(info.Stopped)
	a.info.Tokens, a.info.Denials = u.Tokens, info.Denials
	if a.info.Kind == KindIntake {
		outcome, reason := d.finishIntake(a, awake, info)
		if d.Events != nil {
			d.Events.RunEnd(a.info, outcome, reason, awake-a.awake, 0)
		}
		return
	}
	outcome, reason := StatusFailed, a.reason
	switch {
	case a.reason != "":
	case info.Stopped != "":
		reason = info.Stopped
	case a.info.Kind == runbook.KindDiscovery && a.proc.ExitCode() == 0:
		outcome = StatusDone
	case a.info.Kind == runbook.KindDiscovery:
		reason = fmt.Sprintf("exit_%d", a.proc.ExitCode())
	case ok && res.Status == StatusDone:
		outcome = StatusDone
	case ok:
		reason = "reported_failed"
	case a.proc.ExitCode() != 0:
		reason = fmt.Sprintf("exit_%d", a.proc.ExitCode())
	default:
		reason = ReasonNoResult
	}
	setGone := a.reason == "" && bounce(reason)
	if a.info.Kind == runbook.KindDiscovery && !setGone {
		d.ingest(a.spec, a.runDir)
	}
	if setGone {
		// Not an attempt: the work did not start. The entry is reviewed
		// again, against the set as it is now (design §14.6, D1).
		d.reloadNow = true
		if d.bounced == nil {
			d.bounced = map[string]string{}
		}
		d.bounced[a.info.Runbook] = bouncedBy(reason)
		// Nor a run of the day's: a set left broken must not use up the
		// day's runs (L1).
		if runs := d.runsToday(d.now()); runs.Day == a.day && runs.N > 0 {
			runs.N--
			_ = writeDayCount(filepath.Join(d.Dir, runsTodayFile), "runs", runs)
		}
		if a.info.EntryID != "" {
			before := d.index[a.info.EntryID]
			if ne, err := d.sendBack(before, reason); err == nil {
				if ne.Terminal() {
					delete(d.index, ne.ID)
				} else {
					d.index[ne.ID] = ne
				}
				d.ledgerEvent(before, ne)
			}
		}
	} else if a.info.EntryID != "" {
		before := d.index[a.info.EntryID]
		if ne, err := d.Ledger.Finish(a.info.EntryID, outcome == StatusDone, reason); err == nil {
			if ne.Terminal() {
				delete(d.index, ne.ID)
			} else {
				d.index[ne.ID] = ne
			}
			d.ledgerEvent(before, ne)
			d.notifyEnd(ne)
		}
	}
	d.strike(a.info.Runbook, a.info.RunID, outcome, reason, info.Denials)
	if len(a.calls) > 0 {
		d.endRunCalls(a.calls, outcome, reason)
	}
	if d.Events != nil {
		d.Events.RunEnd(a.info, outcome, reason, awake-a.awake, len(info.Missing))
	}
}

// SetBinaryMissing implements BinaryWatcher.
func (d *RunbookDispatcher) SetBinaryMissing(missing bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.binMissing = missing
}

// BinaryWatcher is implemented by a Dispatcher that wants to know the
// worker's binary is being swapped (design §10.9, §16.3).
type BinaryWatcher interface {
	SetBinaryMissing(missing bool)
}

// ingest puts what a discovery reported into the ledger, each line
// checked again (F14), once per run (F9).
func (d *RunbookDispatcher) ingest(spec Spec, runDir string) {
	if _, err := os.Lstat(filepath.Join(runDir, IngestedFile)); err == nil {
		return
	}
	lines, _ := ReadTasks(runDir)
	accepted, dup, dropped, disabled := 0, 0, 0, 0
	var batch []ledger.New
	inBatch := map[string]bool{} // a duplicate within this report
	for i, l := range lines {
		var s ledger.Submission
		if i >= spec.MaxTasks || json.Unmarshal([]byte(l), &s) != nil {
			dropped++
			continue
		}
		s, err := ledger.CheckSubmission(s, spec.Feeds)
		if err != nil {
			dropped++
			continue
		}
		if d.set != nil {
			if rb, ok := d.set.Find(s.Runbook); ok && rb.Disabled {
				// Dropped without entering the ledger (G5).
				disabled++
				continue
			}
		}
		k := s.Runbook + "\x00" + s.Key
		if d.keys[k] || inBatch[k] {
			dup++
			continue
		}
		inBatch[k] = true
		hash, attempts := "", 1
		if d.set != nil {
			if rb, ok := d.set.Find(s.Runbook); ok {
				hash, attempts = rb.Hash, rb.Attempts
			}
		}
		batch = append(batch, ledger.New{Runbook: s.Runbook, Source: s.Source, Key: s.Key, Title: s.Title, Body: s.Body,
			RunbookHash: hash, MaxAttempts: attempts, State: ledger.Review, Discovery: spec.Runbook, DiscoveryHash: spec.Hash})
	}
	// One lock and one read of the ledger for the whole report (A3).
	added, errs, err := d.Ledger.AddMany(batch)
	if err != nil {
		dropped += len(batch)
	}
	for i := range added {
		if err != nil || errs[i] != nil {
			if err == nil {
				dropped++
			}
			continue
		}
		e := added[i]
		accepted++
		// Marked seen only once it is in: one the ledger refused is not a
		// duplicate later (C4).
		d.keys[e.Runbook+"\x00"+e.Key] = true
		d.index[e.ID] = e
		if d.Events != nil {
			d.Events.LedgerState(e.ID, e.Runbook, "", e.State, "discovered", 0)
		}
	}
	_ = writeAtomic(filepath.Join(runDir, IngestedFile), []byte("ingested\n"), 0o600)
	if d.Events != nil {
		d.Events.DiscoveryResult(spec.Runbook, spec.RunID, len(lines), accepted, dup, dropped, disabled)
	}
}

// runFiles are the files a run directory may hold; pruning removes
// exactly these, by name, then the directory.
var runFiles = []string{SpecFile, ResultFile, TasksFile, ChildFile, DescendantsFile, IngestedFile, StdoutFile, StderrFile, IntakeFile, UsageFile, CountedFile, ToolCallsFile}

// pruneRuns removes run records past KeepRuns, then the oldest past
// MaxRuns or MaxRunsBytes (F11). The running child's is kept.
func (d *RunbookDispatcher) pruneRuns(now time.Time) {
	f, err := os.Open(d.runsDir())
	if err != nil {
		return
	}
	names, _ := f.Readdirnames(MaxRuns * 2)
	_ = f.Close()
	type run struct {
		id    string
		bytes int64
		mod   time.Time
	}
	var runs []run
	var total int64
	for _, n := range names {
		if !ledger.ValidID(n) || (d.cur != nil && d.cur.info.RunID == n) {
			continue
		}
		r := run{id: n}
		for _, fn := range runFiles {
			if st, err := os.Lstat(filepath.Join(d.runsDir(), n, fn)); err == nil {
				r.bytes += st.Size()
				if st.ModTime().After(r.mod) {
					r.mod = st.ModTime()
				}
			}
		}
		total += r.bytes
		runs = append(runs, r)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].id < runs[j].id })
	for i, r := range runs {
		over := len(runs)-i > MaxRuns || total > MaxRunsBytes
		if !over && now.Sub(r.mod) < KeepRuns {
			break
		}
		dir := filepath.Join(d.runsDir(), r.id)
		// The files go whether or not the directory can then be removed,
		// so their bytes come off the total either way (A11).
		_ = ledger.RemoveKnown(dir, runFiles)
		total -= r.bytes
		_ = os.Remove(dir)
	}
}

// Summary is what status shows of the runbook set and the ledger.
func (d *RunbookDispatcher) Summary() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	counts := map[string]int{}
	for _, e := range d.index {
		counts[e.State]++
	}
	var parts []string
	for _, s := range []string{ledger.Review, ledger.Queued, ledger.Running} {
		if counts[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[s], s))
		}
	}
	return strings.Join(parts, ", ")
}

func sortedNames[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
