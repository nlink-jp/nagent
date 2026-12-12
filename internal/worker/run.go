package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Exit codes of `nagent worker run` (design §10.2–§10.3, §10.9). 0 is
// not restarted by launchd (L2); anything else is (L1, L6, L7).
const (
	ExitStopped = 0
	ExitRestart = 75 // EX_TEMPFAIL: upgrade, lock held, SIGTERM while not stopped
)

// Events is where the supervisor reports, telemetry in nagent
// (design §10.10).
type Events interface {
	WorkerState(from, to, reason, version string)
	TriggerFired(f Fire)
	TriggerMissed(m Missed)
}

// Runner is the resident supervisor's loop.
type Runner struct {
	Dir       string
	Version   string
	Schedules []Schedule
	Loc       *time.Location
	Dispatch  Dispatcher
	Events    Events
	// UnderLaunchd says launchd started this process (XPC_SERVICE_NAME
	// is the label, L5): it then ends with 75 when another holds the
	// lock, so launchd keeps trying (design §10.2).
	UnderLaunchd bool
	// Binary is the path the plist names; a change in where it resolves
	// to is an upgrade (design §10.9). Empty disables the check.
	Binary string
	// Slept reports whether the machine slept between from and to, from
	// the kernel's sleep and wake times (design §10.4).
	Slept func(from, to time.Time) bool
	// WokeRecently reports a wake within the wake gate: a worker started
	// then (as in a DarkWake) waits like one that saw the sleep (S6).
	WokeRecently func() bool
	// Notices are shown in the heartbeat from the start: something the
	// command found before the loop, such as a config that does not load.
	Notices []string
	// ConfigLoads reports whether the configuration loads now. Only a
	// worker that started without it sets this: what such a worker made
	// at its start (where its telemetry goes, its notifier, the notice
	// that says why) is for a configuration no longer on disk, so once
	// the runbook set is read again and the configuration loads, the
	// worker starts again on it, the way it does on an upgrade (design
	// §23.10). Nil for a worker whose configuration loaded. A worker
	// that launchd did not start has nothing to start it again: it keeps
	// running and says to stop it and run it again.
	ConfigLoads func() bool
	// MoreNotices are notices that can come after the start, read on
	// every tick: a telemetry destination that went off, or an export
	// that failed, which nothing else would show (a worker has no
	// terminal). Nil for none.
	MoreNotices func() []string
	// Signals carries SIGTERM, SIGINT and SIGUSR1.
	Signals <-chan os.Signal
	Tick    time.Duration
	Out     io.Writer
	Now     func() time.Time
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) say(format string, a ...any) {
	if r.Out != nil {
		fmt.Fprintf(r.Out, format+"\n", a...)
	}
}

// Run supervises until stopped, and returns the exit code.
func (r *Runner) Run(ctx context.Context) int {
	lock, holder, err := AcquireLock(r.Dir)
	if errors.Is(err, ErrLocked) {
		if r.UnderLaunchd {
			r.say("another nagent worker holds %s (pid %d); launchd will try again", filepath.Join(r.Dir, lockFile), holder.PID)
			return ExitRestart
		}
		r.say("a nagent worker is already running (pid %d)", holder.PID)
		return ExitStopped
	}
	if err != nil {
		r.say("worker lock: %v", err)
		return ExitRestart
	}
	defer lock.Release()

	sup, _ := r.Dispatch.(Supervisor)
	var supNotes []string
	if sup != nil {
		// Under the lock (A9), and before desired is read: a worker that
		// starts stopped still stops what a killed one left running
		// (design §11.5, F3).
		var fresh []Schedule
		fresh, supNotes = sup.Init()
		r.Schedules = fresh
		sup.Cleanup()
	}
	state := ReadDesired(r.Dir)
	if state.Readable && state.State == Stopped {
		r.event("", Stopped, "stopped_at_start")
		return ExitStopped
	}
	current := state.State
	r.event("", current, "start")
	if !state.Readable {
		r.event(current, current, "desired_unreadable")
	}

	statePath := filepath.Join(r.Dir, scheduleFile)
	st, err := LoadState(statePath)
	notices := append([]string(nil), r.Notices...)
	if err != nil {
		notices = append(notices, "the schedule state could not be read and was started afresh: "+err.Error())
		st = &State{}
	}
	// What is said of the runbook set belongs to the set loaded: a reload
	// replaces it. Kept with the start's notices, "the set is not in use"
	// outlived the set saved from a session (measured on the real
	// machine, step 2b). A schedule the scheduler cannot keep is left out
	// and named, not skipped in silence (second review).
	setNotes := append([]string(nil), supNotes...)
	schedules := keepValid(r.Schedules, &setNotes)
	sched := &Scheduler{Schedules: schedules, Loc: r.Loc, State: st, Dispatch: r.Dispatch, Slept: r.Slept,
		GateAtStart: r.WokeRecently != nil && r.WokeRecently(),
		MissReason: func(from, to time.Time) string {
			// Read afresh: a control may have written it since start.
			if ReadDesiredHistory(r.Dir).MostlyStopped(from, to) {
				return ReasonStopped
			}
			if r.Slept != nil && r.Slept(from, to) {
				return ReasonAsleep
			}
			return ReasonNotRunning
		}}

	target := ""
	if r.Binary != "" {
		target, _ = filepath.EvalSymlinks(r.Binary)
	}
	tick := r.Tick
	if tick <= 0 {
		tick = time.Second
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	start := time.Now() // its monotonic reading measures awake time
	upgrading, binaryMissing := false, false
	// reconfig is set once the configuration that did not load at start
	// loads: the worker leaves as on an upgrade, for launchd to start it
	// again on that configuration (design §23.10).
	reconfig := false
	// byHand is the same finding in a worker launchd did not start:
	// leaving would end it for good, so it stays and says what to do.
	byHand := false
	reread := func() {
		fresh, notes := sup.Reload()
		sched.Schedules = keepValid(fresh, &notes)
		setNotes = notes
		if byHand || r.ConfigLoads == nil || !r.ConfigLoads() {
			return
		}
		if r.UnderLaunchd {
			reconfig = true
			return
		}
		byHand = true
		r.say("%s", loadsNowByHand)
	}

	for {
		select {
		case <-ctx.Done():
			return r.finish(current, "signal")
		case sig := <-r.Signals:
			if sig == syscall.SIGUSR1 {
				// Reread below; a supervisor also rereads the ledger, and
				// the runbook set when a reload was asked for (F13).
				if sup != nil {
					sup.Refresh()
					if takeReload(r.Dir) {
						reread()
					}
				}
				break
			}
			return r.finish(current, "signal")
		case <-t.C:
		}

		d := ReadDesired(r.Dir)
		switch {
		case d.State != current:
			reason := map[string]string{Running: "resume", Paused: "pause", Stopped: "stop"}[d.State]
			if !d.Readable {
				reason = "desired_unreadable"
			}
			r.event(current, d.State, reason)
			current = d.State
		case !d.Readable && state.Readable:
			r.event(current, current, "desired_unreadable")
		}
		state = d
		if current == Stopped {
			r.stopChildren()
			r.event(Stopped, "exited", "stop")
			return ExitStopped
		}

		if rt, ok := r.Dispatch.(LoadRetrier); ok && sup != nil && rt.RetryLoad(r.now()) {
			reread()
		}

		var hbNotices []string
		hbNotices = append(hbNotices, notices...)
		if r.MoreNotices != nil {
			hbNotices = append(hbNotices, r.MoreNotices()...)
		}
		if byHand {
			hbNotices = append(hbNotices, loadsNowByHand)
		}
		hbNotices = append(hbNotices, setNotes...)
		if !d.Readable {
			hbNotices = append(hbNotices, d.Problem)
		}
		if r.Binary != "" {
			now, err := filepath.EvalSymlinks(r.Binary)
			switch {
			case err != nil:
				if !binaryMissing {
					r.event(current, current, "binary_missing")
				}
				binaryMissing = true
				hbNotices = append(hbNotices, "the nagent binary at "+r.Binary+" is missing; the worker keeps running")
			case now != target:
				binaryMissing = false
				upgrading = true
			default:
				binaryMissing = false
			}
		}

		if bw, ok := r.Dispatch.(BinaryWatcher); ok {
			bw.SetBinaryMissing(binaryMissing)
		}
		// The breaker holds the worker as paused without touching
		// desired, the operator's intent (design §16.3).
		tripped := false
		if bh, ok := r.Dispatch.(BreakerHolder); ok {
			var change string
			tripped, change = bh.BreakerTick()
			switch change {
			case "tripped":
				r.event(current, Paused, "breaker")
			case "cleared":
				r.event(Paused, current, "resume")
			}
		}
		paused := current != Running || tripped
		wall := r.now()
		var fires []Fire
		var missed []Missed
		save := false
		// Leaving for a new version or for a configuration that loads
		// now is one wait: nothing new starts, and the worker ends once
		// running work has.
		leaving := upgrading || reconfig
		if !leaving {
			// While waiting to change versions the schedule is not
			// evaluated: what falls due is the new version's to count
			// and catch up, not a fire recorded as paused (pre-release
			// review).
			fires, missed, save = sched.Tick(wall, time.Since(start), paused)
		}
		switch {
		case upgrading:
			hbNotices = append(hbNotices, "a new version of nagent is installed; the worker restarts on it once running work ends")
		case reconfig:
			hbNotices = append(hbNotices, "the configuration loads now; the worker restarts on it once running work ends")
		}
		if sched.Behind > 0 {
			hbNotices = append(hbNotices, fmt.Sprintf("the clock is %s behind the time the schedules last reached; they wait for it, so nothing fires twice", sched.Behind.Round(time.Minute)))
		}
		for _, f := range fires {
			// A supervisor reports the fires it acts on itself, when the
			// child starts (F15); the scheduler reports the paused ones.
			if r.Events != nil && (sup == nil || f.Outcome == OutcomePaused) {
				r.Events.TriggerFired(f)
			}
		}
		// Calls from outside are judged after the scheduler, which raises
		// the wake gate on noticing a sleep, and before Step, which starts
		// what they hand on (design §27.5).
		if ct, ok := r.Dispatch.(CallTaker); ok {
			ct.TakeCalls(wall, sched.Waking(), current != Running, leaving)
		}
		if sup != nil {
			hbNotices = append(hbNotices, sup.Step(wall, time.Since(start), paused, leaving)...)
		}
		for _, m := range missed {
			if r.Events != nil {
				r.Events.TriggerMissed(m)
			}
		}
		if save {
			if err := st.Save(statePath); err != nil {
				hbNotices = append(hbNotices, "the schedule state could not be saved: "+err.Error())
			}
		}
		hb := Heartbeat{PID: holder.PID, Start: holder.Start, At: wall.UTC(), Version: r.Version, Desired: current, Next: sched.Next(wall), Children: r.children(), Notices: hbNotices}
		if rep, ok := r.Dispatch.(SetReporter); ok {
			hb.SetFingerprint, hb.ReloadError = rep.SetState()
		}
		if ch, ok := r.Dispatch.(CallHolder); ok {
			hb.HeldCalls = ch.HeldCalls()
		}
		_ = WriteHeartbeat(r.Dir, hb)

		if leaving && !r.busy() {
			reason := "upgrade"
			if !upgrading {
				reason = "config"
			}
			r.event(current, "exited", reason)
			return ExitRestart
		}
	}
}

// loadsNowByHand is what a worker run by hand says once the
// configuration it started without loads: nothing would start it again,
// so it does not leave, and what it made at its start stays as it is.
const loadsNowByHand = "the configuration loads now, but this worker was not started by launchd and keeps the telemetry and notification settings it started with: stop it and run it again to use the configuration"

// finish ends on a signal: children are stopped, and the exit code
// follows the desired state, so a SIGTERM that did not come from stop
// (logout, bootout, a hand kill) is restarted (design §10.3).
func (r *Runner) finish(current, reason string) int {
	r.stopChildren()
	d := ReadDesired(r.Dir)
	if d.Readable && d.State == Stopped {
		// The SIGTERM came from stop, which wrote desired first.
		r.event(current, "exited", "stop")
		return ExitStopped
	}
	r.event(current, "exited", reason)
	return ExitRestart
}

func (r *Runner) event(from, to, reason string) {
	if r.Events != nil {
		r.Events.WorkerState(from, to, reason, r.Version)
	}
}

// Children is implemented by a Dispatcher that starts children (step 2).
type Children interface {
	Busy() bool
	Names() []string
	StopAll(wait time.Duration)
}

// ChildWait is how long the worker gives its children to end on stop
// (design §10.3).
const ChildWait = 30 * time.Second

func (r *Runner) stopChildren() {
	if c, ok := r.Dispatch.(Children); ok {
		c.StopAll(ChildWait)
	}
}

func (r *Runner) busy() bool {
	c, ok := r.Dispatch.(Children)
	return ok && c.Busy()
}

func (r *Runner) children() []string {
	if c, ok := r.Dispatch.(Children); ok {
		return c.Names()
	}
	return nil
}

// Recorder is step 1's Dispatcher: it starts nothing (design §10.1).
type Recorder struct{}

func (Recorder) Running(string) bool { return false }
func (Recorder) Fire(Fire)           {}

// keepValid leaves out a schedule the scheduler cannot keep, and names
// it, rather than skipping it in silence (second review).
func keepValid(in []Schedule, notices *[]string) []Schedule {
	var out []Schedule
	for _, sc := range in {
		if err := sc.Validate(); err != nil {
			*notices = append(*notices, "not kept: "+err.Error())
			continue
		}
		out = append(out, sc)
	}
	return out
}
