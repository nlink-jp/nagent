package worker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeLaunchd stands in for launchctl (design §10.11).
type fakeLaunchd struct {
	svc   Service
	calls []string
	// onKill decides what a signal does to the job.
	onKill func(sig string)
}

func (f *fakeLaunchd) Print() (Service, error) { return f.svc, nil }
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
}

// setup builds one row of design §10.3's table.
func setup(t *testing.T, row string) *tableCase {
	t.Helper()
	old := ProcStart
	t.Cleanup(func() { ProcStart = old })
	ProcStart = func(pid int) string {
		if pid == os.Getpid() {
			return "start-of-test"
		}
		return ""
	}
	tc := &tableCase{dir: t.TempDir(), l: &fakeLaunchd{}, now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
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

func runFor(t *testing.T, r *Runner, steps func(ticks chan<- time.Time, sig chan<- os.Signal)) int {
	t.Helper()
	sig := make(chan os.Signal, 1)
	r.Signals = sig
	r.Tick = 5 * time.Millisecond
	done := make(chan int, 1)
	go func() { done <- r.Run(context.Background()) }()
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
			time.Sleep(30 * time.Millisecond)
			_ = os.Remove(link) // mid-repoint: missing
			time.Sleep(50 * time.Millisecond)
			hb, _ := ReadHeartbeat(dir)
			if len(hb.Notices) == 0 || !strings.Contains(hb.Notices[0], "missing") {
				t.Errorf("no notice for the missing binary: %+v", hb)
			}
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
			time.Sleep(30 * time.Millisecond)
			hb, _ := ReadHeartbeat(dir)
			if hb.Desired != Paused || len(hb.Notices) == 0 {
				t.Errorf("heartbeat %+v", hb)
			}
			sig <- syscall.SIGTERM
		})
		if code != ExitRestart || !strings.Contains(strings.Join(ev.states, " "), "desired_unreadable") {
			t.Errorf("code %d events %v", code, ev.states)
		}
	})
}
