package worker

import (
	"fmt"
	"strings"
	"syscall"
	"time"
)

// heartbeatFresh is how old a heartbeat may be before the worker is
// reported as not responding: the worker writes one every second.
const heartbeatFresh = 10 * time.Second

// StopWait is how long stop waits for the worker to end after SIGTERM
// before SIGKILL: past the 30 s the worker gives its children (design
// §10.3).
const StopWait = 35 * time.Second

// Controller carries out status, pause, resume and stop from any state
// (design §10.3's table). Its parts are injected so every cell of the
// table is a test.
type Controller struct {
	Dir     string
	Launchd Launchd
	// Signal sends a signal to a hand-run worker's pid, which Held has
	// checked against its start time.
	Signal func(pid int, sig syscall.Signal) error
	Now    func() time.Time
	Sleep  func(time.Duration)
	Wait   time.Duration // StopWait unless set
}

// Report is what a control did and says, ending with the next command
// when there is one.
type Report struct {
	Lines []string
}

func (r *Report) say(format string, a ...any) { r.Lines = append(r.Lines, fmt.Sprintf(format, a...)) }

func (c *Controller) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Controller) sleep(d time.Duration) {
	if c.Sleep != nil {
		c.Sleep(d)
		return
	}
	time.Sleep(d)
}

// situation is the state the table's rows name.
type situation struct {
	svc     Service
	svcErr  error
	holder  Holder
	byHand  bool // a worker holds the lock and launchd does not run it
	desired Desired
	hb      Heartbeat
	hbErr   error
	// started is when the process launchd runs began, read only while
	// that process has no heartbeat of its own; startKnown is false when
	// ps could not say.
	started    time.Time
	startKnown bool
}

func (c *Controller) look() situation {
	var s situation
	s.svc, s.svcErr = c.Launchd.Print()
	s.holder, s.byHand = Held(c.Dir)
	if s.byHand && s.svc.Registered && s.svc.PID == s.holder.PID {
		s.byHand = false // the lock holder is launchd's job
	}
	if s.svcErr != nil {
		// Without launchd's answer a held lock may be launchd's own job:
		// it is not taken for a worker run by hand (second review).
		s.byHand = false
	}
	s.desired = ReadDesired(c.Dir)
	s.hb, s.hbErr = ReadHeartbeat(c.Dir)
	if s.svcErr == nil && !s.byHand && s.svc.PID > 0 && !s.current() {
		s.started, s.startKnown = procStarted(s.svc.PID)
	}
	return s
}

// procStartLayout is how ps prints a start time in the locale and zone
// ProcStart fixes.
const procStartLayout = "Mon Jan _2 15:04:05 2006"

// procStarted reports when a process began, false when ps does not say.
func procStarted(pid int) (time.Time, bool) {
	t, err := time.Parse(procStartLayout, ProcStart(pid))
	return t, err == nil
}

// current reports whether the heartbeat is the running worker's own:
// one left by an earlier process is not (design §10.3).
func (s situation) current() bool {
	if s.hbErr != nil {
		return false
	}
	if s.byHand {
		return s.hb.Current(s.holder)
	}
	return s.svc.PID > 0 && s.hb.PID == s.svc.PID
}

// responding reports whether the running worker's heartbeat is its own
// and recent.
func (c *Controller) responding(s situation) bool {
	return s.current() && c.now().Sub(s.hb.At) <= heartbeatFresh
}

// starting reports whether the process launchd runs has only just begun:
// it has no heartbeat of its own yet — it writes its first on its first
// tick, and look reads its start only then — and began no longer ago
// than a heartbeat may be old. Past that, or when its start cannot be
// read, it is not responding (design §10.3).
func (c *Controller) starting(s situation) bool {
	return s.startKnown && c.now().Sub(s.started) <= heartbeatFresh
}

// Process is the worker process's state as Status's state line judges
// it, as a value (design §28.7).
type Process int

// The states of Process, in the order Status judges them.
const (
	ProcUnknown       Process = iota // launchd could not be asked
	ProcByHand                       // running, not registered with launchd
	ProcNotRegistered                // not installed
	ProcRunning
	ProcStarting
	ProcNotResponding
	ProcStopped    // stopped on purpose (desired is stopped)
	ProcNotRunning // launchd restarts it
)

// process is Status's one judgment of the process.
func (c *Controller) process(s situation) Process {
	switch {
	case s.svcErr != nil:
		return ProcUnknown
	case s.byHand:
		return ProcByHand
	case !s.svc.Registered:
		return ProcNotRegistered
	case s.svc.PID > 0 && c.responding(s):
		return ProcRunning
	case c.starting(s):
		return ProcStarting
	case s.svc.PID > 0:
		return ProcNotResponding
	case s.desired.Readable && s.desired.State == Stopped:
		return ProcStopped
	}
	return ProcNotRunning
}

// Situation is the worker's state as a value: its process and its desired
// state, judged as Status judges them. The breaker is read apart
// (ReadBreaker).
type Situation struct {
	Process Process
	Desired Desired
}

// Situation looks once and returns the worker's state (design §28.7).
func (c *Controller) Situation() Situation {
	s := c.look()
	return Situation{Process: c.process(s), Desired: s.desired}
}

// View is what the controls can tell of the worker, as values: `status`,
// its JSON and the /worker screen are made from it (design §31.11).
type View struct {
	Process    Process
	Desired    Desired
	PID        int
	Responding bool // the running worker's own heartbeat, and recent
	// Current says Heartbeat is the running worker's own; an earlier
	// process's is not given as this one's.
	Current   bool
	Heartbeat Heartbeat
	Breaker   BreakerState
	Undone    []UndoneInput
	At        time.Time
}

// Look looks once and returns it.
func (c *Controller) Look() View { return c.view(c.look()) }

func (c *Controller) view(s situation) View {
	v := View{Process: c.process(s), Desired: s.desired, PID: s.svc.PID, Responding: c.responding(s), Current: s.current(),
		Breaker: ReadBreaker(c.Dir), Undone: UndoneInputs(c.Dir, c.now()), At: c.now()}
	if s.byHand {
		v.PID = s.holder.PID
	}
	if s.hbErr == nil {
		v.Heartbeat = s.hb
	}
	return v
}

// ConditionsKnown says the worker's own conditions can be told: it answers,
// and it is of a version that writes them.
func (v View) ConditionsKnown() bool { return v.Responding && v.Heartbeat.Conditions != nil }

// Conditions are what holds now. When the worker's own are not known, only
// what the files tell without it is given (design §31.5).
func (v View) Conditions() []Condition {
	var out []Condition
	if v.ConditionsKnown() {
		out = append(out, v.Heartbeat.Conditions...)
	} else {
		for _, c := range breakerConditions(v.Breaker, nil) {
			// How near the others are is not known without the set.
			if c.Code != CondFailuresInARow {
				out = append(out, c)
			}
		}
		// A worker never installed has no desired state, and that is no
		// fault.
		if !v.Desired.Readable && v.Process != ProcNotRegistered {
			out = append(out, newCondition(CondDesiredUnreadable).saying(v.Desired.Problem))
		}
	}
	if n := len(v.Undone); n > 0 {
		total := 0
		for _, u := range v.Undone {
			total += u.Count
		}
		out = append(out, newCondition(CondInputsUndone).with(Values{Count: num(total)}))
	}
	return out
}

// Held are the calls the running worker holds.
func (v View) Held() []HeldCall {
	if !v.Current {
		return nil
	}
	return v.Heartbeat.HeldCalls
}

// HeldLines are they as lines, a worker's from before HeldCall too.
func (v View) HeldLines() []string {
	if !v.Current {
		return nil
	}
	out := append([]string(nil), v.Heartbeat.OldHeldCalls...)
	for _, h := range v.Heartbeat.HeldCalls {
		out = append(out, h.String())
	}
	return out
}

// Status reports the worker's state.
func (c *Controller) Status() Report {
	r, _ := c.StatusView()
	return r
}

// StatusView is Status with the values it was made from, both of one
// look.
func (c *Controller) StatusView() (Report, View) {
	var r Report
	s := c.look()
	v := c.view(s)
	if s.svcErr != nil {
		r.say("launchd could not be asked about the worker: %v — run `nagent worker status` again", s.svcErr)
	}
	switch v.Process {
	case ProcUnknown:
		r.say("worker: state unknown (pid %d holds the lock)", s.holder.PID)
	case ProcByHand:
		r.say("worker: running by hand (pid %d), not registered with launchd", s.holder.PID)
	case ProcNotRegistered:
		r.say("worker: not registered — run `nagent worker install`")
	case ProcRunning:
		r.say("worker: running (pid %d, %d start(s))", s.svc.PID, s.svc.Runs)
	case ProcStarting:
		r.say("worker: starting (pid %d, %d start(s))", s.svc.PID, s.svc.Runs)
	case ProcNotResponding:
		r.say("worker: not responding (pid %d; %s) — `nagent worker stop` ends it", s.svc.PID, heartbeatAge(c.now(), s))
	case ProcStopped:
		r.say("worker: stopped — `nagent worker resume` starts it")
	default:
		r.say("worker: not running; launchd restarts it (last exit: %s)", orNone(s.svc.LastExit))
	}
	if s.desired.Readable {
		r.say("desired: %s", s.desired.State)
	} else {
		r.say("desired: unreadable, behaving as paused — %s", s.desired.Problem)
	}
	switch {
	case s.current():
		r.say("version: %s", s.hb.Version)
		for _, name := range SortedNames(s.hb.Next) {
			r.say("next: %s at %s", name, s.hb.Next[name].Local().Format("2006-01-02 15:04"))
		}
		for _, h := range v.HeldLines() {
			r.say("held: %s", h)
		}
		for _, cond := range s.hb.Conditions {
			if t := cond.Text(); t != "" {
				r.say("notice: %s", t)
			}
		}
		for _, n := range s.hb.Notices {
			r.say("notice: %s", n)
		}
	case s.hbErr == nil:
		// An earlier process's heartbeat: only what it last ran.
		r.say("last ran: version %s, %s", s.hb.Version, s.hb.At.Local().Format("2006-01-02 15:04"))
	}
	if len(v.Undone) > 0 {
		r.say("calls with inputs not done in the last 24 hours: %s", JoinUndone(v.Undone))
	}
	r.say("the worker runs only while you are logged in")
	return r, v
}

// heartbeatAge says how old the running worker's heartbeat is. An
// earlier process's is not this one's: its time is not given as the
// last heartbeat (design §10.3).
func heartbeatAge(now time.Time, s situation) string {
	if !s.current() {
		return "no heartbeat since it started"
	}
	return "last heartbeat " + now.Sub(s.hb.At).Round(time.Second).String() + " ago"
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// Pause stops new fires; running work finishes.
func (c *Controller) Pause() (Report, error) {
	var r Report
	if err := WriteDesired(c.Dir, Paused, c.now()); err != nil {
		return r, fmt.Errorf("worker/desired: %w", err)
	}
	s := c.look()
	switch {
	case s.svcErr != nil && !s.byHand:
		return r, fmt.Errorf("desired set to paused, but launchd could not be asked about the worker (%v); it reads worker/desired within a second if it runs — check with `nagent worker status`", s.svcErr)
	case s.byHand:
		c.poke(s, &r)
		r.say("paused (pid %d, run by hand)", s.holder.PID)
	case !s.svc.Registered:
		r.say("desired set to paused; the worker is not registered — run `nagent worker install`")
	case s.svc.PID > 0:
		if err := c.Launchd.Kill("SIGUSR1"); err != nil {
			r.say("could not notify the worker (%v); it reads worker/desired within a second", err)
		}
		switch {
		case c.responding(s):
			r.say("paused: no new fires; running work finishes")
		case c.starting(s):
			r.say("desired set to paused; the worker is starting, and reads it within a second")
		default:
			r.say("desired set to paused; the worker is not responding, and it takes effect when it does")
		}
	default:
		r.say("desired set to paused; the worker is not running and is not started")
	}
	return r, nil
}

// Resume starts fires again, starting the worker when it is not running.
// A tripped breaker is asked to clear too: the worker clears it when it
// reads the request, now or when it next starts (design §16.3).
func (c *Controller) Resume() (Report, error) {
	var r Report
	if b := ReadBreaker(c.Dir); b.Tripped() {
		if err := RequestBreakerReset(c.Dir, c.now()); err != nil {
			return r, fmt.Errorf("worker/%s: %w", breakerResetFile, err)
		}
		switch {
		case b.Unreadable:
			r.say("the breaker's unreadable record is cleared by the worker when it reads this")
		default:
			n := 0
			if cnt := b.Runbooks[b.TrippedBy]; cnt != nil {
				n = cnt.Count
			}
			r.say("the breaker (%d failures in a row of %s) is cleared by the worker when it reads this", n, b.TrippedBy)
		}
	}
	if err := WriteDesired(c.Dir, Running, c.now()); err != nil {
		return r, fmt.Errorf("worker/desired: %w", err)
	}
	s := c.look()
	switch {
	case s.svcErr != nil && !s.byHand:
		return r, fmt.Errorf("desired set to running, but launchd could not be asked about the worker (%v) — run `nagent worker resume` again", s.svcErr)
	case s.byHand:
		c.poke(s, &r)
		r.say("resumed (pid %d, run by hand)", s.holder.PID)
	case !s.svc.Registered:
		r.say("desired set to running; the worker is not registered — run `nagent worker install`")
	case s.svc.PID > 0:
		if err := c.Launchd.Kill("SIGUSR1"); err != nil {
			r.say("could not notify the worker (%v); it reads worker/desired within a second", err)
		}
		switch {
		case c.responding(s):
			r.say("running")
		case c.starting(s):
			r.say("desired set to running; the worker is starting, and reads it within a second")
		default:
			r.say("desired set to running; the worker is not responding — `nagent worker stop` ends it")
		}
	default:
		if err := c.Launchd.Kickstart(); err != nil {
			return r, err
		}
		r.say("started")
	}
	return r, nil
}

// poke tells a hand-run worker to reread worker/desired, after Held has
// checked its pid against its start time.
func (c *Controller) poke(s situation, r *Report) {
	if c.Signal == nil {
		return
	}
	if err := c.Signal(s.holder.PID, syscall.SIGUSR1); err != nil {
		r.say("could not notify pid %d (%v); it reads worker/desired within a second", s.holder.PID, err)
	}
}

// Notify tells a running worker to reread what changed outside it — the
// ledger, a reload request — without changing desired (design §11.9,
// §11.12). It is addressed as the controls are (§10.3).
func (c *Controller) Notify() Report {
	var r Report
	s := c.look()
	switch {
	case s.byHand:
		if c.Signal == nil || c.Signal(s.holder.PID, syscall.SIGUSR1) != nil {
			// Not "within a second": a ledger change waits for the next
			// signal or start (B6).
			r.say("could not notify the worker (pid %d, run by hand); it reads this when it next starts", s.holder.PID)
			break
		}
		r.say("told the worker (pid %d, run by hand)", s.holder.PID)
	case s.svcErr == nil && s.svc.Registered && s.svc.PID > 0:
		if err := c.Launchd.Kill("SIGUSR1"); err != nil {
			r.say("could not notify the worker (%v); it reads this when it next starts", err)
		} else {
			r.say("told the worker")
		}
	default:
		r.say("the worker is not running; it reads this when it starts")
	}
	return r
}

// InEffect waits up to wait for the running worker's heartbeat to name
// the runbook set whose fingerprint is want (design §12.6, G10). When it
// does not, the reason says why: no worker is running, its last reload
// failed (and it keeps the set it had), it is a worker of another
// version than version, or it has not reloaded yet.
func (c *Controller) InEffect(want, version string, wait time.Duration) (bool, string) {
	deadline := c.now().Add(wait)
	for {
		s := c.look()
		if !c.responding(s) {
			if !c.starting(s) {
				return false, "the worker is not running; it loads the set when it starts"
			}
			// A worker that has just started is waited for like one that
			// has not reloaded yet (design §10.3).
			if !c.now().Before(deadline) {
				return false, "the worker is starting; it loads the set as it starts"
			}
			c.sleep(250 * time.Millisecond)
			continue
		}
		if s.hb.SetFingerprint == want {
			return true, ""
		}
		if !c.now().Before(deadline) {
			switch {
			case s.hb.ReloadError != "":
				return false, "the worker's reload failed, and it keeps the set it had: " + s.hb.ReloadError
			case version != "" && s.hb.Version != version:
				return false, fmt.Sprintf("the worker runs nagent %s, not %s; restart it (`nagent worker stop`, then `nagent worker resume`) to run this version", s.hb.Version, version)
			}
			return false, "the worker has not reloaded yet"
		}
		c.sleep(250 * time.Millisecond)
	}
}

// Stop ends the worker and keeps it ended, from any state: desired is
// set to stopped first, so a worker launchd restarts ends at once
// (design §10.3).
func (c *Controller) Stop() (Report, error) {
	var r Report
	werr := WriteDesired(c.Dir, Stopped, c.now())
	s := c.look()
	if werr != nil && s.byHand && c.Signal != nil {
		// Run by hand there is no launchd to restart it: a SIGTERM to the
		// checked pid ends it whatever worker/desired says.
		_ = c.Signal(s.holder.PID, syscall.SIGTERM)
		r.say("worker/desired could not be written (%v); sent SIGTERM to the worker run by hand (pid %d)", werr, s.holder.PID)
		return r, nil
	}
	if werr == nil && s.svcErr != nil && !s.byHand {
		return r, fmt.Errorf("desired set to stopped, but launchd could not be asked about the worker (%v); if it runs it ends within a second — check with `nagent worker status`", s.svcErr)
	}
	if werr != nil {
		if s.svc.Registered {
			if err := c.Launchd.Bootout(); err != nil {
				return r, fmt.Errorf("worker/desired could not be written (%v), and launchctl bootout failed: %w", werr, err)
			}
			r.say("worker/desired could not be written (%v); removed the worker from launchd instead. It starts again at the next login — `nagent worker resume` or `nagent worker install` brings it back", werr)
			return r, nil
		}
		return r, fmt.Errorf("worker/desired: %w", werr)
	}
	wait := c.Wait
	if wait == 0 {
		wait = StopWait
	}
	switch {
	case s.byHand:
		if c.Signal == nil {
			return r, fmt.Errorf("cannot signal pid %d", s.holder.PID)
		}
		_ = c.Signal(s.holder.PID, syscall.SIGTERM)
		if !c.waitGone(wait, func() bool { _, held := Held(c.Dir); return !held }) {
			_ = c.Signal(s.holder.PID, syscall.SIGKILL)
			// Its child may be what kept it from ending (F3).
			StopLeftovers(c.Dir)
			r.say("the worker (pid %d, run by hand) did not end in %s; killed, with what it had started", s.holder.PID, wait)
			return r, nil
		}
		r.say("stopped (pid %d, run by hand)", s.holder.PID)
	case !s.svc.Registered:
		r.say("desired set to stopped; the worker is not registered")
	case s.svc.PID == 0:
		r.say("stopped")
	default:
		pid := s.svc.PID
		if err := c.Launchd.Kill("SIGTERM"); err != nil {
			r.say("SIGTERM through launchd failed: %v", err)
		}
		if !c.waitGone(wait, func() bool { svc, err := c.Launchd.Print(); return err == nil && svc.PID != pid }) {
			if err := c.Launchd.Kill("SIGKILL"); err != nil {
				return r, fmt.Errorf("the worker did not end in %s and SIGKILL failed: %w", wait, err)
			}
			// Its child may be what kept it from ending; the restarted
			// worker cleans up too, but stop does not wait for it (F3).
			StopLeftovers(c.Dir)
			r.say("the worker did not end in %s; killed. launchd restarts it, and it ends at once because desired is stopped", wait)
			return r, nil
		}
		r.say("stopped")
	}
	return r, nil
}

func (c *Controller) waitGone(wait time.Duration, gone func() bool) bool {
	deadline := c.now().Add(wait)
	for {
		if gone() {
			return true
		}
		if !c.now().Before(deadline) {
			return false
		}
		c.sleep(250 * time.Millisecond)
	}
}

// String joins a report for printing.
func (r Report) String() string { return strings.Join(r.Lines, "\n") }
