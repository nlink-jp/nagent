package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeLaunchd stands in for launchctl (design §10.11).
type fakeLaunchd struct {
	svc      Service
	printErr error
	calls    []string
	// onKill decides what a signal does to the job.
	onKill func(sig string)
}

func (f *fakeLaunchd) Print() (Service, error) { return f.svc, f.printErr }
func (f *fakeLaunchd) Bootstrap(string) error  { f.calls = append(f.calls, "bootstrap"); return nil }
func (f *fakeLaunchd) Bootout() error {
	f.calls = append(f.calls, "bootout")
	f.svc = Service{}
	return nil
}
func (f *fakeLaunchd) Kickstart() error {
	f.calls = append(f.calls, "kickstart")
	f.svc.PID = 4242
	return nil
}
func (f *fakeLaunchd) Kill(sig string) error {
	f.calls = append(f.calls, "kill "+sig)
	if f.onKill != nil {
		f.onKill(sig)
	}
	return nil
}

type tableCase struct {
	dir  string
	l    *fakeLaunchd
	c    *Controller
	sent []string
	now  time.Time
	// starts is what ps says of a pid's start, "" for one it does not know.
	starts map[int]string
}

// began sets how long ago ps says the process launchd runs started.
func (tc *tableCase) began(ago time.Duration) {
	tc.starts[tc.l.svc.PID] = tc.now.Add(-ago).Format(procStartLayout)
}

// setup builds one row of design §10.3's table.
func setup(t *testing.T, row string) *tableCase {
	t.Helper()
	old := ProcStart
	t.Cleanup(func() { ProcStart = old })
	tc := &tableCase{dir: t.TempDir(), l: &fakeLaunchd{}, now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), starts: map[int]string{}}
	ProcStart = func(pid int) string {
		if pid == os.Getpid() {
			return "start-of-test"
		}
		return tc.starts[pid]
	}
	clock := tc.now
	tc.c = &Controller{Dir: tc.dir, Launchd: tc.l, Now: func() time.Time { return clock }, Sleep: func(d time.Duration) { clock = clock.Add(d) },
		Signal: func(pid int, sig syscall.Signal) error { tc.sent = append(tc.sent, sig.String()); return nil }}
	beat := func(pid int, age time.Duration) {
		if err := WriteHeartbeat(tc.dir, Heartbeat{PID: pid, At: tc.now.Add(-age), Version: "v0.2.0", Desired: Running}); err != nil {
			t.Fatal(err)
		}
	}
	switch row {
	case "unregistered":
	case "running", "paused", "not responding", "upgrade wait":
		tc.l.svc = Service{Registered: true, PID: 4242, Runs: 1}
		desired := map[string]string{"paused": Paused}[row]
		if desired == "" {
			desired = Running
		}
		_ = WriteDesired(tc.dir, desired, tc.now)
		age := time.Second
		if row == "not responding" {
			age = time.Minute
		}
		beat(4242, age)
		// A responsive job ends on SIGTERM; an unresponsive one only on SIGKILL.
		tc.l.onKill = func(sig string) {
			if sig == "SIGKILL" || (sig == "SIGTERM" && row != "not responding") {
				tc.l.svc.PID = 0
			}
		}
	case "starting":
		// launchd started it a second ago, and the heartbeat on disk is
		// the process's it replaced: what the real machine showed after
		// resume and after reload.
		tc.l.svc = Service{Registered: true, PID: 4242, Runs: 2}
		_ = WriteDesired(tc.dir, Running, tc.now)
		beat(4000, time.Second)
		tc.began(time.Second)
		tc.l.onKill = func(sig string) {
			if sig == "SIGKILL" || sig == "SIGTERM" {
				tc.l.svc.PID = 0
			}
		}
	case "stopped":
		tc.l.svc = Service{Registered: true}
		_ = WriteDesired(tc.dir, Stopped, tc.now)
	case "restart wait":
		tc.l.svc = Service{Registered: true, LastExit: "75"}
		_ = WriteDesired(tc.dir, Running, tc.now)
	case "by hand":
		l, _, err := AcquireLock(tc.dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.Release)
		_ = WriteDesired(tc.dir, Running, tc.now)
		beat(os.Getpid(), time.Second)
	default:
		t.Fatalf("unknown row %q", row)
	}
	return tc
}

func (tc *tableCase) desired() string { return ReadDesired(tc.dir).State }
func (tc *tableCase) called(s string) bool {
	for _, c := range tc.l.calls {
		if c == s {
			return true
		}
	}
	return false
}

func has(r Report, s string) bool { return strings.Contains(r.String(), s) }

// Every cell of design §10.3's state × control table.
func TestControlTable(t *testing.T) {
	type cell struct {
		row, op string
		check   func(t *testing.T, tc *tableCase, r Report, err error)
	}
	cells := []cell{
		{"unregistered", "status", func(t *testing.T, tc *tableCase, r Report, err error) {
			if !has(r, "not registered") || !has(r, "nagent worker install") {
				t.Error(r)
			}
		}},
		{"unregistered", "pause", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Paused || !has(r, "not registered") {
				t.Error(r)
			}
		}},
		{"unregistered", "resume", func(t *testing.T, tc *tableCase, r Report, err error) {
			if !has(r, "nagent worker install") || tc.called("kickstart") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"unregistered", "stop", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Stopped || !has(r, "not registered") {
				t.Error(r)
			}
		}},
		{"running", "status", func(t *testing.T, tc *tableCase, r Report, err error) {
			if !has(r, "worker: running (pid 4242") || !has(r, "desired: running") {
				t.Error(r)
			}
		}},
		{"running", "pause", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Paused || !tc.called("kill SIGUSR1") || !has(r, "no new fires") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"running", "resume", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Running || tc.called("kickstart") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"running", "stop", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Stopped || !tc.called("kill SIGTERM") || tc.called("kill SIGKILL") || !has(r, "stopped") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"paused", "status", func(t *testing.T, tc *tableCase, r Report, err error) {
			if !has(r, "desired: paused") {
				t.Error(r)
			}
		}},
		{"paused", "pause", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Paused {
				t.Error(r)
			}
		}},
		{"paused", "resume", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Running || !tc.called("kill SIGUSR1") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"paused", "stop", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Stopped || !tc.called("kill SIGTERM") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"stopped", "status", func(t *testing.T, tc *tableCase, r Report, err error) {
			if !has(r, "worker: stopped") || !has(r, "nagent worker resume") {
				t.Error(r)
			}
		}},
		{"stopped", "pause", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Paused || tc.called("kickstart") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"stopped", "resume", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Running || !tc.called("kickstart") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"stopped", "stop", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Stopped || len(tc.l.calls) != 0 || !has(r, "stopped") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"not responding", "status", func(t *testing.T, tc *tableCase, r Report, err error) {
			if !has(r, "not responding") || !has(r, "nagent worker stop") {
				t.Error(r)
			}
		}},
		{"not responding", "pause", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Paused || !has(r, "not responding") {
				t.Error(r)
			}
		}},
		{"not responding", "resume", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Running {
				t.Error(r)
			}
		}},
		{"not responding", "stop", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Stopped || !tc.called("kill SIGTERM") || !tc.called("kill SIGKILL") || !has(r, "killed") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"starting", "status", func(t *testing.T, tc *tableCase, r Report, err error) {
			if !has(r, "worker: starting (pid 4242, 2 start(s))") || has(r, "not responding") || has(r, "nagent worker stop") {
				t.Error(r)
			}
		}},
		{"starting", "pause", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Paused || !tc.called("kill SIGUSR1") || !has(r, "the worker is starting, and reads it within a second") || has(r, "not responding") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"starting", "resume", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Running || tc.called("kickstart") || !has(r, "the worker is starting, and reads it within a second") || has(r, "nagent worker stop") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"starting", "stop", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Stopped || !tc.called("kill SIGTERM") || tc.called("kill SIGKILL") || !has(r, "stopped") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"restart wait", "status", func(t *testing.T, tc *tableCase, r Report, err error) {
			if !has(r, "launchd restarts it") {
				t.Error(r)
			}
		}},
		{"restart wait", "pause", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Paused {
				t.Error(r)
			}
		}},
		{"restart wait", "resume", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Running {
				t.Error(r)
			}
		}},
		{"restart wait", "stop", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Stopped || tc.called("kill SIGTERM") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"by hand", "status", func(t *testing.T, tc *tableCase, r Report, err error) {
			if !has(r, "running by hand") {
				t.Error(r)
			}
		}},
		{"by hand", "pause", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Paused || len(tc.sent) != 1 || tc.sent[0] != syscall.SIGUSR1.String() {
				t.Error(r, tc.sent)
			}
		}},
		{"by hand", "resume", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Running || tc.called("kickstart") {
				t.Error(r, tc.l.calls)
			}
		}},
		{"by hand", "stop", func(t *testing.T, tc *tableCase, r Report, err error) {
			if tc.desired() != Stopped || len(tc.sent) == 0 || tc.sent[0] != syscall.SIGTERM.String() {
				t.Error(r, tc.sent)
			}
		}},
	}
	for _, c := range cells {
		t.Run(c.row+"/"+c.op, func(t *testing.T) {
			tc := setup(t, c.row)
			var r Report
			var err error
			switch c.op {
			case "status":
				r = tc.c.Status()
			case "pause":
				r, err = tc.c.Pause()
			case "resume":
				r, err = tc.c.Resume()
			case "stop":
				r, err = tc.c.Stop()
			}
			if err != nil {
				t.Fatalf("%s: %v", c.op, err)
			}
			c.check(t, tc, r, err)
		})
	}
}

// When worker/desired cannot be written, stop removes the job from
// launchd instead (design §10.3).
func TestStopFallsBackToBootout(t *testing.T) {
	tc := setup(t, "running")
	if err := os.Chmod(tc.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tc.dir, 0o700) })
	r, err := tc.c.Stop()
	if err != nil || !tc.called("bootout") || !has(r, "could not be written") {
		t.Fatalf("%v %v %v", r, err, tc.l.calls)
	}
}

type recEvents struct{ states, fired, missed []string }

func (e *recEvents) WorkerState(from, to, reason, version string) {
	e.states = append(e.states, from+">"+to+":"+reason)
}
func (e *recEvents) TriggerFired(f Fire)    { e.fired = append(e.fired, f.Schedule+":"+f.Outcome) }
func (e *recEvents) TriggerMissed(m Missed) { e.missed = append(e.missed, m.Schedule+":"+m.Reason) }

// waitFor polls cond until it holds or the time runs out, instead of a
// fixed sleep (pre-release review: those flaked on a loaded machine).
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached in 5 s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func runFor(t *testing.T, r *Runner, steps func(ticks chan<- time.Time, sig chan<- os.Signal)) int {
	t.Helper()
	sig := make(chan os.Signal, 1)
	r.Signals = sig
	r.Tick = 5 * time.Millisecond
	done := make(chan int, 1)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { done <- r.Run(ctx); close(ended) }()
	// A test that fails part way must not leave the worker running: it
	// would go on writing its heartbeat, and the test's directory could
	// not be removed (two were found left in the temporary directory).
	t.Cleanup(func() {
		cancel()
		select {
		case <-ended:
		case <-time.After(2 * time.Second):
		}
	})
	steps(nil, sig)
	select {
	case code := <-done:
		return code
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not end")
		return -1
	}
}

// The supervisor's exit codes (design §10.2, §10.3, §10.9).
func TestRunnerExitCodes(t *testing.T) {
	t.Run("stopped at start ends with 0", func(t *testing.T) {
		dir := t.TempDir()
		_ = WriteDesired(dir, Stopped, time.Now())
		ev := &recEvents{}
		if code := (&Runner{Dir: dir, Events: ev}).Run(context.Background()); code != ExitStopped || ev.states[0] != ">stopped:stopped_at_start" {
			t.Fatalf("code %d events %v", code, ev.states)
		}
	})
	t.Run("lock held: 75 under launchd, 0 by hand", func(t *testing.T) {
		dir := t.TempDir()
		l, _, err := AcquireLock(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Release()
		if code := (&Runner{Dir: dir, UnderLaunchd: true}).Run(context.Background()); code != ExitRestart {
			t.Errorf("under launchd: %d", code)
		}
		if code := (&Runner{Dir: dir}).Run(context.Background()); code != ExitStopped {
			t.Errorf("by hand: %d", code)
		}
	})
	t.Run("SIGTERM: 0 when stopped, 75 otherwise", func(t *testing.T) {
		dir := t.TempDir()
		_ = WriteDesired(dir, Running, time.Now())
		code := runFor(t, &Runner{Dir: dir}, func(_ chan<- time.Time, sig chan<- os.Signal) {
			time.Sleep(30 * time.Millisecond)
			sig <- syscall.SIGTERM
		})
		if code != ExitRestart {
			t.Errorf("SIGTERM while running: %d, want 75", code)
		}
		dir = t.TempDir()
		_ = WriteDesired(dir, Running, time.Now())
		code = runFor(t, &Runner{Dir: dir}, func(_ chan<- time.Time, sig chan<- os.Signal) {
			time.Sleep(30 * time.Millisecond)
			_ = os.WriteFile(filepath.Join(dir, desiredFile), []byte("stopped\n"), 0o600)
			sig <- syscall.SIGTERM
		})
		if code != ExitStopped {
			t.Errorf("SIGTERM after stop: %d, want 0", code)
		}
		ev := &recEvents{}
		dir = t.TempDir()
		_ = WriteDesired(dir, Running, time.Now())
		runFor(t, &Runner{Dir: dir, Events: ev}, func(_ chan<- time.Time, sig chan<- os.Signal) {
			time.Sleep(30 * time.Millisecond)
			_ = WriteDesired(dir, Stopped, time.Now())
			sig <- syscall.SIGTERM
		})
		// Whether the tick or the signal sees stopped first, the worker
		// ends for the stop, not for an unexplained signal.
		if last := ev.states[len(ev.states)-1]; !strings.HasSuffix(last, ">exited:stop") {
			t.Errorf("the stop's SIGTERM was recorded as %q", last)
		}
	})
	t.Run("desired stopped while running ends with 0", func(t *testing.T) {
		dir := t.TempDir()
		_ = WriteDesired(dir, Running, time.Now())
		code := runFor(t, &Runner{Dir: dir}, func(_ chan<- time.Time, _ chan<- os.Signal) {
			time.Sleep(30 * time.Millisecond)
			_ = WriteDesired(dir, Stopped, time.Now())
		})
		if code != ExitStopped {
			t.Errorf("%d", code)
		}
	})
	t.Run("upgrade ends with 75; a missing binary does not end", func(t *testing.T) {
		dir := t.TempDir()
		_ = WriteDesired(dir, Running, time.Now())
		bin := t.TempDir()
		v1, v2, link := filepath.Join(bin, "v1"), filepath.Join(bin, "v2"), filepath.Join(bin, "nagent")
		for _, p := range []string{v1, v2} {
			_ = os.WriteFile(p, []byte("x"), 0o755)
		}
		_ = os.Symlink(v1, link)
		ev := &recEvents{}
		code := runFor(t, &Runner{Dir: dir, Binary: link, Events: ev}, func(_ chan<- time.Time, _ chan<- os.Signal) {
			waitFor(t, func() bool { _, err := ReadHeartbeat(dir); return err == nil })
			_ = os.Remove(link) // mid-repoint: missing
			waitFor(t, func() bool {
				hb, _ := ReadHeartbeat(dir)
				return len(hb.Notices) > 0 && strings.Contains(hb.Notices[0], "missing")
			})
			_ = os.Symlink(v2, link)
		})
		if code != ExitRestart || !strings.Contains(strings.Join(ev.states, " "), ":binary_missing") || !strings.Contains(strings.Join(ev.states, " "), ">exited:upgrade") {
			t.Errorf("code %d events %v", code, ev.states)
		}
	})
	t.Run("unreadable desired runs as paused", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, desiredFile), []byte("garbage"), 0o600)
		ev := &recEvents{}
		code := runFor(t, &Runner{Dir: dir, Events: ev}, func(_ chan<- time.Time, sig chan<- os.Signal) {
			waitFor(t, func() bool {
				hb, _ := ReadHeartbeat(dir)
				return hb.Desired == Paused && len(hb.Notices) > 0
			})
			sig <- syscall.SIGTERM
		})
		if code != ExitRestart || !strings.Contains(strings.Join(ev.states, " "), "desired_unreadable") {
			t.Errorf("code %d events %v", code, ev.states)
		}
	})
}

// busyKids is a Dispatcher whose children are always at work.
type busyKids struct{ Recorder }

func (busyKids) Busy() bool            { return true }
func (busyKids) Names() []string       { return []string{"task"} }
func (busyKids) StopAll(time.Duration) {}

// The table's "waiting to change versions" row (design §10.3, §10.9):
// the heartbeat says so, and a stop then ends with 0, not 75.
func TestUpgradeWaitRow(t *testing.T) {
	dir := t.TempDir()
	_ = WriteDesired(dir, Running, time.Now())
	bin := t.TempDir()
	v1, v2, link := filepath.Join(bin, "v1"), filepath.Join(bin, "v2"), filepath.Join(bin, "nagent")
	_ = os.WriteFile(v1, []byte("x"), 0o755)
	_ = os.WriteFile(v2, []byte("x"), 0o755)
	_ = os.Symlink(v1, link)
	code := runFor(t, &Runner{Dir: dir, Binary: link, Dispatch: busyKids{}}, func(_ chan<- time.Time, _ chan<- os.Signal) {
		waitFor(t, func() bool { _, err := ReadHeartbeat(dir); return err == nil })
		_ = os.Remove(link)
		_ = os.Symlink(v2, link)
		waitFor(t, func() bool {
			hb, _ := ReadHeartbeat(dir)
			return strings.Contains(strings.Join(hb.Notices, " "), "new version")
		})
		_ = WriteDesired(dir, Stopped, time.Now())
	})
	if code != ExitStopped {
		t.Errorf("stop during the upgrade wait ended with %d, want 0", code)
	}
}

// status shows only the running process's heartbeat; an earlier one's
// next times are not shown as current (pre-release review).
func TestStatusIgnoresAnEarlierHeartbeat(t *testing.T) {
	tc := setup(t, "stopped")
	_ = WriteHeartbeat(tc.dir, Heartbeat{PID: 777, At: tc.now.Add(-time.Hour), Version: "v0.2.0", Next: map[string]time.Time{"h": tc.now.Add(time.Hour)}})
	r := tc.c.Status()
	if has(r, "next:") || !has(r, "last ran: version v0.2.0") {
		t.Error(r)
	}
}

// When launchctl cannot be asked, the controls say so instead of
// treating the worker as not registered (pre-release review).
func TestControlsWhenLaunchdCannotBeAsked(t *testing.T) {
	tc := setup(t, "stopped")
	tc.l.printErr = os.ErrDeadlineExceeded
	if r := tc.c.Status(); !has(r, "could not be asked") || has(r, "not registered") {
		t.Error(r)
	}
	if _, err := tc.c.Resume(); err == nil || !strings.Contains(err.Error(), "could not be asked") {
		t.Errorf("resume: %v", err)
	}
	if tc.called("kickstart") {
		t.Error("kickstarted on a guess")
	}
	if _, err := tc.c.Stop(); err == nil || tc.desired() != Stopped {
		t.Errorf("stop: %v, desired %s", err, tc.desired())
	}
}

func TestResumeWhenNotResponding(t *testing.T) {
	tc := setup(t, "not responding")
	r, err := tc.c.Resume()
	if err != nil || !has(r, "not responding") {
		t.Errorf("%v %v", r, err)
	}
}

// A worker run by hand: stop's SIGTERM ends it (the success path), and it
// is signalled even when worker/desired cannot be written.
func TestStopByHand(t *testing.T) {
	old := ProcStart
	t.Cleanup(func() { ProcStart = old })
	ProcStart = func(pid int) string {
		if pid == os.Getpid() {
			return "start-of-test"
		}
		return ""
	}
	dir := t.TempDir()
	l, _, err := AcquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	var sent []syscall.Signal
	c := &Controller{Dir: dir, Launchd: &fakeLaunchd{}, Sleep: func(time.Duration) {},
		Signal: func(pid int, sig syscall.Signal) error {
			sent = append(sent, sig)
			if sig == syscall.SIGTERM {
				l.Release() // the worker ends on SIGTERM
			}
			return nil
		}}
	r, err := c.Stop()
	if err != nil || !has(r, "stopped (pid") || len(sent) != 1 || sent[0] != syscall.SIGTERM {
		t.Fatalf("%v %v %v", r, err, sent)
	}

	dir2 := t.TempDir()
	l2, _, _ := AcquireLock(dir2)
	defer l2.Release()
	if err := os.Chmod(dir2, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir2, 0o700) })
	sent = nil
	c.Dir = dir2
	if r, err := c.Stop(); err != nil || len(sent) != 1 || sent[0] != syscall.SIGTERM || !has(r, "could not be written") {
		t.Errorf("unwritable desired: %v %v %v", r, err, sent)
	}
}

// A worker is starting only while it has no heartbeat of its own and
// began no longer ago than a heartbeat may be old; an earlier process's
// heartbeat is never given as its last (design §10.3).
func TestStartingEndsWhereAHeartbeatWouldBeOld(t *testing.T) {
	first := func(r Report) string { return r.Lines[0] }
	for _, c := range []struct {
		name  string
		setup func(tc *tableCase)
		want  string
	}{
		{"just started", func(tc *tableCase) {}, "worker: starting (pid 4242, 2 start(s))"},
		{"no heartbeat at all", func(tc *tableCase) { _ = os.Remove(filepath.Join(tc.dir, heartbeatFile)) },
			"worker: starting (pid 4242, 2 start(s))"},
		{"started ten seconds ago", func(tc *tableCase) { tc.began(10 * time.Second) }, "worker: starting (pid 4242, 2 start(s))"},
		{"started eleven seconds ago", func(tc *tableCase) { tc.began(11 * time.Second) },
			"worker: not responding (pid 4242; no heartbeat since it started) — `nagent worker stop` ends it"},
		{"ps does not know the process", func(tc *tableCase) { delete(tc.starts, 4242) },
			"worker: not responding (pid 4242; no heartbeat since it started) — `nagent worker stop` ends it"},
		{"ps prints what is not a time", func(tc *tableCase) { tc.starts[4242] = "start-of-test" },
			"worker: not responding (pid 4242; no heartbeat since it started) — `nagent worker stop` ends it"},
		{"no heartbeat at all, long after the start", func(tc *tableCase) {
			_ = os.Remove(filepath.Join(tc.dir, heartbeatFile))
			tc.began(time.Minute)
		}, "worker: not responding (pid 4242; no heartbeat since it started) — `nagent worker stop` ends it"},
		{"its own heartbeat, fresh", func(tc *tableCase) {
			_ = WriteHeartbeat(tc.dir, Heartbeat{PID: 4242, At: tc.now.Add(-time.Second), Version: "v0.2.0", Desired: Running})
		}, "worker: running (pid 4242, 2 start(s))"},
		{"its own heartbeat, old, whatever ps says of the start", func(tc *tableCase) {
			_ = WriteHeartbeat(tc.dir, Heartbeat{PID: 4242, At: tc.now.Add(-time.Minute), Version: "v0.2.0", Desired: Running})
		}, "worker: not responding (pid 4242; last heartbeat 1m0s ago) — `nagent worker stop` ends it"},
	} {
		tc := setup(t, "starting")
		c.setup(tc)
		if got := first(tc.c.Status()); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}

	// Pause and resume follow the same line.
	tc := setup(t, "starting")
	tc.began(11 * time.Second)
	if r, err := tc.c.Pause(); err != nil || !has(r, "the worker is not responding, and it takes effect when it does") {
		t.Errorf("pause past the wait: %v %v", r, err)
	}
	if r, err := tc.c.Resume(); err != nil || !has(r, "the worker is not responding — `nagent worker stop` ends it") {
		t.Errorf("resume past the wait: %v %v", r, err)
	}
}

// What launchd does not run is not starting: the start of a process is
// asked of ps only for the one launchd runs.
func TestOnlyLaunchdsProcessIsStarting(t *testing.T) {
	tc := setup(t, "restart wait")
	tc.starts[0] = tc.now.Format(procStartLayout)
	if r := tc.c.Status(); has(r, "starting") || !has(r, "launchd restarts it") {
		t.Error(r)
	}
	tc = setup(t, "by hand")
	tc.starts[4242] = tc.now.Format(procStartLayout)
	tc.l.svc = Service{Registered: true, PID: 4242, Runs: 1}
	if s := tc.c.look(); !s.byHand || s.startKnown {
		t.Errorf("a worker run by hand beside launchd's: byHand %v, start known %v", s.byHand, s.startKnown)
	}
	// What launchd said before it could not be asked is not gone by.
	tc = setup(t, "starting")
	tc.l.printErr = os.ErrDeadlineExceeded
	if s := tc.c.look(); s.startKnown {
		t.Error("launchd could not be asked, and its process's start was read")
	}
	if r := tc.c.Status(); has(r, "starting") || !has(r, "state unknown") {
		t.Error(r)
	}
}

// The start ps prints is a time the controls can read: with the real ps,
// for this process, and in the two widths of the day it prints.
func TestProcStartedReadsWhatPsPrints(t *testing.T) {
	at, ok := procStarted(os.Getpid())
	if !ok {
		t.Fatalf("ps printed %q for this process, which is not read as a time", ProcStart(os.Getpid()))
	}
	if age := time.Since(at); age < -2*time.Second || age > time.Hour {
		t.Errorf("this process started %s ago by ps (%s)", age, at)
	}
	old := ProcStart
	t.Cleanup(func() { ProcStart = old })
	for printed, want := range map[string]time.Time{
		"Tue Dec  8 05:33:10 2026": time.Date(2026, 12, 8, 5, 33, 10, 0, time.UTC),
		"Fri Dec 18 23:03:01 2026": time.Date(2026, 12, 18, 23, 3, 1, 0, time.UTC),
	} {
		ProcStart = func(int) string { return printed }
		if at, ok := procStarted(1); !ok || !at.Equal(want) {
			t.Errorf("%q: %v %v", printed, at, ok)
		}
	}
	ProcStart = func(int) string { return "" }
	if _, ok := procStarted(1); ok {
		t.Error("no process, and a start was read")
	}
}

func TestProcStartIgnoresLocale(t *testing.T) {
	got := withoutLocale([]string{"PATH=/bin", "LANG=ja_JP.UTF-8", "LC_ALL=ja_JP.UTF-8", "LC_TIME=x", "TZ=Asia/Tokyo", "HOME=/h"})
	if strings.Join(got, " ") != "PATH=/bin HOME=/h" {
		t.Errorf("%v", got)
	}
}

// With launchd unreachable, a held lock is not taken for a worker run by
// hand: status says the state is unknown, and stop with an unwritable
// desired returns an error instead of signalling (second review).
func TestLaunchdUnreachableWhileTheLockIsHeld(t *testing.T) {
	tc := setup(t, "by hand")
	tc.l.printErr = os.ErrDeadlineExceeded
	r := tc.c.Status()
	if has(r, "by hand") || !has(r, "state unknown") {
		t.Error(r)
	}
	if err := os.Chmod(tc.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tc.dir, 0o700) })
	if _, err := tc.c.Stop(); err == nil || len(tc.sent) != 0 {
		t.Errorf("stop: err %v, sent %v", err, tc.sent)
	}
}

// B6: when a hand-run worker cannot be signalled, Notify says so rather
// than that it was told.
func TestNotifySaysWhenItCouldNotTell(t *testing.T) {
	tc := setup(t, "by hand")
	tc.c.Signal = func(int, syscall.Signal) error { return errors.New("no") }
	r := tc.c.Notify()
	if !has(r, "could not notify") || has(r, "told the worker") {
		t.Fatal(r)
	}
}

// After a write, the writer waits for the heartbeat to name the new set,
// and says why when it does not (design §12.6, G10).
func TestInEffect(t *testing.T) {
	set := func(tc *tableCase, fp, reloadErr, version string) {
		t.Helper()
		if err := WriteHeartbeat(tc.dir, Heartbeat{PID: 4242, At: tc.now, Version: version, Desired: Running, SetFingerprint: fp, ReloadError: reloadErr}); err != nil {
			t.Fatal(err)
		}
	}
	tc := setup(t, "running")
	set(tc, "new", "", "v1")
	if ok, why := tc.c.InEffect("new", "v1", 3*time.Second); !ok {
		t.Fatalf("in effect, but: %s", why)
	}
	for _, c := range []struct{ reloadErr, version, want string }{
		{"label: broken", "v1", "reload failed, and it keeps the set it had: label: broken"},
		{"", "v0", "runs nagent v0, not v1; restart it (`nagent worker stop`, then `nagent worker resume`)"},
		{"", "v1", "has not reloaded yet"},
	} {
		tc := setup(t, "running")
		set(tc, "old", c.reloadErr, c.version)
		if ok, why := tc.c.InEffect("new", "v1", 3*time.Second); ok || !strings.Contains(why, c.want) {
			t.Errorf("%v: %v %q", c, ok, why)
		}
	}
	// It waits for the reload.
	tc = setup(t, "running")
	set(tc, "old", "", "v1")
	slept := 0
	inner := tc.c.Sleep
	tc.c.Sleep = func(d time.Duration) {
		inner(d)
		if slept++; slept == 2 {
			set(tc, "new", "", "v1")
		}
	}
	if ok, why := tc.c.InEffect("new", "v1", 3*time.Second); !ok {
		t.Fatalf("did not wait for the reload: %s", why)
	}
	// A worker that has just started is waited for: its first heartbeat
	// names the set.
	tc = setup(t, "starting")
	slept = 0
	inner = tc.c.Sleep
	tc.c.Sleep = func(d time.Duration) {
		inner(d)
		if slept++; slept == 2 {
			set(tc, "new", "", "v1")
		}
	}
	if ok, why := tc.c.InEffect("new", "v1", 3*time.Second); !ok || slept != 2 {
		t.Fatalf("did not wait for the worker that was starting (%d sleeps): %s", slept, why)
	}
	// Still starting when the wait ends: said so, not "not running".
	tc = setup(t, "starting")
	if ok, why := tc.c.InEffect("new", "v1", 3*time.Second); ok || why != "the worker is starting; it loads the set as it starts" {
		t.Fatalf("%v %q", ok, why)
	}
	// Past the ten seconds it is not waited for.
	tc = setup(t, "starting")
	tc.began(11 * time.Second)
	slept = 0
	tc.c.Sleep = func(time.Duration) { slept++ }
	if ok, why := tc.c.InEffect("new", "v1", 3*time.Second); ok || slept != 0 || !strings.Contains(why, "not running") {
		t.Fatalf("%v %q after %d sleeps", ok, why, slept)
	}
	// No worker: said at once.
	tc = setup(t, "unregistered")
	if ok, why := tc.c.InEffect("new", "v1", time.Hour); ok || !strings.Contains(why, "not running") {
		t.Fatalf("%v %q", ok, why)
	}
}

// resume asks a tripped breaker to clear and says so; with nothing
// tripped it leaves no request (design §16.3).
func TestResumeAsksTheBreakerToClear(t *testing.T) {
	tc := setup(t, "running")
	if r, err := tc.c.Resume(); err != nil || has(r, "breaker") {
		t.Fatalf("%v %v", r, err)
	}
	if _, err := os.Lstat(filepath.Join(tc.dir, breakerResetFile)); err == nil {
		t.Fatal("a request with nothing tripped")
	}
	b := BreakerState{Runbooks: map[string]*BreakerCount{"label": {Count: 3}}, TrippedAt: time.Now(), TrippedBy: "label"}
	if err := writeBreaker(tc.dir, b); err != nil {
		t.Fatal(err)
	}
	r, err := tc.c.Resume()
	if err != nil || !has(r, "the breaker (3 failures in a row of label)") {
		t.Fatalf("%v %v", r, err)
	}
	if _, err := os.Lstat(filepath.Join(tc.dir, breakerResetFile)); err != nil {
		t.Fatal("no request")
	}
	// Pause and stop do not ask.
	_ = os.Remove(filepath.Join(tc.dir, breakerResetFile))
	if _, err := tc.c.Pause(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(tc.dir, breakerResetFile)); err == nil {
		t.Fatal("pause asked")
	}
	_, _ = tc.c.Stop()
	if _, err := os.Lstat(filepath.Join(tc.dir, breakerResetFile)); err == nil {
		t.Fatal("stop asked")
	}
}

// Situation judges the process as Status says it (design §28.7): one
// judgment, two forms.
func TestSituationAgreesWithStatus(t *testing.T) {
	for row, want := range map[string]struct {
		p    Process
		line string
	}{
		"unregistered":   {ProcNotRegistered, "worker: not registered"},
		"running":        {ProcRunning, "worker: running"},
		"paused":         {ProcRunning, "worker: running"},
		"not responding": {ProcNotResponding, "worker: not responding"},
		"starting":       {ProcStarting, "worker: starting"},
		"stopped":        {ProcStopped, "worker: stopped"},
		"restart wait":   {ProcNotRunning, "worker: not running"},
		"by hand":        {ProcByHand, "worker: running by hand"},
	} {
		tc := setup(t, row)
		s := tc.c.Situation()
		if s.Process != want.p || !has(tc.c.Status(), want.line) {
			t.Errorf("%s: process %d, status %q", row, s.Process, tc.c.Status().String())
		}
		if row == "paused" && s.Desired.State != Paused {
			t.Errorf("paused: desired %q", s.Desired.State)
		}
	}
	tc := setup(t, "stopped")
	tc.l.printErr = os.ErrDeadlineExceeded
	if s := tc.c.Situation(); s.Process != ProcUnknown {
		t.Errorf("launchd cannot be asked: %d", s.Process)
	}
}
