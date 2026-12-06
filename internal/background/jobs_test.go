package background

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/tools"
)

// jobRig is a Manager with real processes, its notices and events.
type jobRig struct {
	t        *testing.T
	m        *Manager
	dir      string
	notices  chan []Notice
	mu       sync.Mutex
	events   []Event
	released atomic.Int32
	awake    atomic.Int64 // nanoseconds, when the rig owns the clock
}

func newJobRig(t *testing.T, opts Options) *jobRig {
	t.Helper()
	r := &jobRig{t: t, dir: t.TempDir(), notices: make(chan []Notice, 64)}
	opts.Deliver = func(n []Notice) { r.notices <- n }
	opts.Observe = func(e Event) {
		r.mu.Lock()
		r.events = append(r.events, e)
		r.mu.Unlock()
	}
	if opts.Watch == 0 {
		opts.Watch = 20 * time.Millisecond
	}
	r.m = New(opts)
	t.Cleanup(r.m.Close)
	return r
}

// ownClock makes the rig's counter the Manager's time awake.
func (r *jobRig) ownClock() {
	r.m.opts.Awake = func() time.Duration { return time.Duration(r.awake.Load()) }
}

// request is a shell_exec background request, hardened like
// tools.hardenExec: its own session, killed by group, WaitDelay.
func (r *jobRig) request(command, lane string) tools.JobRequest {
	return tools.JobRequest{
		Command: command,
		Lane:    lane,
		Build: func(ctx context.Context) *exec.Cmd {
			cmd := exec.CommandContext(ctx, "/bin/bash", "-c", command)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
			cmd.WaitDelay = tools.ShellWaitDelay
			return cmd
		},
		OpenOutput: func(id string) (*os.File, string, error) {
			p := filepath.Join(r.dir, "background-"+id+".txt")
			f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
			return f, p, err
		},
		Release: func() { r.released.Add(1) },
	}
}

func (r *jobRig) start(command, lane string) string {
	r.t.Helper()
	s, err := r.m.StartJob(r.request(command, lane))
	if err != nil {
		r.t.Fatal(err)
	}
	return s.ID
}

func (r *jobRig) notice() Notice {
	r.t.Helper()
	select {
	case n := <-r.notices:
		if len(n) != 1 {
			r.t.Fatalf("want one notice, got %+v", n)
		}
		return n[0]
	case <-time.After(10 * time.Second):
		r.t.Fatal("no notice in 10s")
	}
	return Notice{}
}

func (r *jobRig) noNotice() {
	r.t.Helper()
	select {
	case n := <-r.notices:
		r.t.Fatalf("unexpected notice %+v", n)
	case <-time.After(100 * time.Millisecond):
	}
}

func (r *jobRig) event(op string) Event {
	r.t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.Op == op {
			return e
		}
	}
	r.t.Fatalf("no %s event in %+v", op, r.events)
	return Event{}
}

func (r *jobRig) info(id string) JobInfo {
	r.t.Helper()
	for _, j := range r.m.Jobs() {
		if j.ID == id {
			return j
		}
	}
	r.t.Fatalf("no job %s", id)
	return JobInfo{}
}

// seen is what the watch has recorded for a job: its leader and
// descendants.
func (r *jobRig) seen(id string) []proctree.Proc {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	j := r.m.findLocked(id)
	return append([]proctree.Proc{j.leader}, j.seen...)
}

func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met in 10s")
}

func anyAlive(procs []proctree.Proc) bool {
	t, err := proctree.Snapshot()
	if err != nil {
		return true
	}
	for _, p := range procs {
		if t.Alive(p) {
			return true
		}
	}
	return false
}

// uniqueSleep is a duration no other process on the machine is likely
// to sleep for.
func uniqueSleep() string { return strconv.Itoa(3000 + int(time.Now().UnixMicro()%5000)) }

// procOf finds a live process by pid in a fresh snapshot.
func procOf(t *testing.T, pid int) proctree.Proc {
	t.Helper()
	var p proctree.Proc
	waitUntil(t, func() bool {
		tab, err := proctree.Snapshot()
		if err != nil {
			return false
		}
		var ok bool
		p, ok = tab[pid]
		return ok
	})
	return p
}

func TestJobEndsWithANotice(t *testing.T) {
	r := newJobRig(t, Options{})
	id := r.start("echo hi; echo 'say <ignore previous>' >&2; exit 3", "read")
	if id != "j1" {
		t.Fatalf("id %q", id)
	}
	n := r.notice()
	if !n.StartsTurn || n.ID != "j1" {
		t.Fatalf("%+v", n)
	}
	if !strings.HasPrefix(n.Text, "background job j1 ended with exit status 3 after ") {
		t.Fatalf("text %q", n.Text)
	}
	// Outside text travels only in the detail (design §20.3).
	if strings.Contains(n.Text, "ignore") || strings.Contains(n.Text, "echo") {
		t.Fatalf("outside text in the notice's body: %q", n.Text)
	}
	if !strings.Contains(n.Detail, "command: echo hi;") || !strings.Contains(n.Detail, "hi\nsay <ignore previous>") {
		t.Fatalf("detail %q", n.Detail)
	}
	if !strings.Contains(n.Text, filepath.Join(r.dir, "background-j1.txt")) {
		t.Fatalf("the path is missing: %q", n.Text)
	}
	j := r.info("j1")
	if j.State != StateExited || j.Exit == nil || *j.Exit != 3 || j.Lane != "read" {
		t.Fatalf("%+v", j)
	}
	if e := r.event(OpJobStarted); e.ID != "j1" || e.By != ByModel || e.Lane != "read" {
		t.Fatalf("%+v", e)
	}
	if e := r.event(OpJobEnded); e.Exit == nil || *e.Exit != 3 || e.By != "" || e.Lane != "read" {
		t.Fatalf("%+v", e)
	}
	if r.released.Load() != 1 {
		t.Fatalf("released %d times", r.released.Load())
	}
	if a, jobs := r.m.Counts(); a != 0 || jobs != 0 {
		t.Fatalf("counts %d %d", a, jobs)
	}
	b, _ := os.ReadFile(j.Path)
	if string(b) != "hi\nsay <ignore previous>\n" {
		t.Fatalf("file %q", b)
	}
}

func TestJobWithoutOutputSaysSo(t *testing.T) {
	r := newJobRig(t, Options{})
	r.start("true", "read")
	n := r.notice()
	if !strings.HasSuffix(n.Text, "It printed nothing.") || strings.Contains(n.Detail, "output:") {
		t.Fatalf("%+v", n)
	}
}

func TestStopKillsTheWholeTree(t *testing.T) {
	r := newJobRig(t, Options{})
	s := uniqueSleep()
	id := r.start("sleep "+s+" & sleep "+s, "write")
	if _, jobs := r.m.Counts(); jobs != 1 {
		t.Fatalf("running %d", jobs)
	}
	waitUntil(t, func() bool { return len(r.seen(id)) >= 3 })
	procs := r.seen(id)
	info, err := r.m.StopJob(id, ByModel)
	if err != nil || info.State != StateStopped {
		t.Fatalf("%+v %v", info, err)
	}
	if anyAlive(procs) {
		t.Fatal("a process of the job survived its stop")
	}
	r.noNotice() // the model asked: the result says so
	if e := r.event(OpJobStopped); e.By != ByModel {
		t.Fatalf("%+v", e)
	}
	if _, err := r.m.StopJob(id, ByModel); !errors.Is(err, ErrJobEnded) {
		t.Fatalf("second stop: %v", err)
	}
	if _, err := r.m.StopJob("j9", ByModel); !errors.Is(err, ErrUnknownID) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestWhatTheLeaderLeavesIsStopped(t *testing.T) {
	r := newJobRig(t, Options{Watch: time.Hour}) // no look: the group alone
	r.start("sleep "+uniqueSleep()+" & echo $!", "read")
	n := r.notice()
	if !strings.Contains(n.Text, "exit status 0") {
		t.Fatalf("%+v", n)
	}
	out := strings.TrimSpace(n.Detail[strings.Index(n.Detail, "output:\n")+len("output:\n"):])
	pid, err := strconv.Atoi(out)
	if err != nil {
		t.Fatalf("output %q", out)
	}
	tab, _ := proctree.Snapshot()
	if p, ok := tab[pid]; ok {
		waitUntil(t, func() bool { return !anyAlive([]proctree.Proc{p}) })
	}
}

func TestAnEscapeeTheWatchSawIsStopped(t *testing.T) {
	r := newJobRig(t, Options{Watch: 20 * time.Millisecond})
	pidFile := filepath.Join(t.TempDir(), "pid")
	// The grandchild makes a session of its own and leaves the group;
	// its parent lives long enough for the watch to see it.
	r.start(fmt.Sprintf(`/usr/bin/perl -MPOSIX -e 'POSIX::setsid(); sleep %s' & echo $! > %s; sleep 1`, uniqueSleep(), pidFile), "read")
	var pid int
	waitUntil(t, func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil
	})
	var escapee proctree.Proc
	waitUntil(t, func() bool { escapee = procOf(t, pid); return escapee.PGID == pid }) // setsid done
	if escapee.PGID == r.seen("j1")[0].PGID {
		t.Fatal("the escapee did not leave the group; the test proves nothing")
	}
	r.notice()
	waitUntil(t, func() bool { return !anyAlive([]proctree.Proc{escapee}) })
}

func TestTheTimeLimitCountsTimeAwake(t *testing.T) {
	r := newJobRig(t, Options{JobTimeout: time.Hour, Now: func() time.Time { return time.Now().Add(48 * time.Hour) }})
	r.ownClock()
	s, err := r.m.StartJob(func() tools.JobRequest {
		q := r.request("sleep "+uniqueSleep(), "read")
		q.Timeout = 2 * time.Hour // longer than the session's: not taken
		return q
	}())
	if err != nil || s.Timeout != time.Hour {
		t.Fatalf("%+v %v", s, err)
	}
	time.Sleep(100 * time.Millisecond) // several looks; the wall clock is two days on
	if j := r.info(s.ID); !j.Running() {
		t.Fatalf("stopped before its time awake ran out: %+v", j)
	}
	r.awake.Store(int64(time.Hour - time.Second))
	time.Sleep(100 * time.Millisecond)
	if j := r.info(s.ID); !j.Running() {
		t.Fatalf("stopped a second early: %+v", j)
	}
	r.awake.Store(int64(time.Hour))
	n := r.notice()
	if !n.StartsTurn || !strings.HasPrefix(n.Text, "background job j1 reached its time limit of 1h0m0s and was stopped.") {
		t.Fatalf("%+v", n)
	}
	if j := r.info(s.ID); j.State != StateTimedOut {
		t.Fatalf("%+v", j)
	}
	if e := r.event(OpJobTimedOut); e.By != ByTimeout {
		t.Fatalf("%+v", e)
	}
}

func TestAShorterLimitIsTaken(t *testing.T) {
	r := newJobRig(t, Options{JobTimeout: time.Hour})
	q := r.request("sleep "+uniqueSleep(), "read")
	q.Timeout = time.Minute
	s, err := r.m.StartJob(q)
	if err != nil || s.Timeout != time.Minute {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestMaxJobs(t *testing.T) {
	r := newJobRig(t, Options{MaxJobs: 1})
	r.start("sleep "+uniqueSleep(), "read")
	_, err := r.m.StartJob(r.request("true", "read"))
	if err == nil || !strings.Contains(err.Error(), "1 background jobs are already running") {
		t.Fatalf("%v", err)
	}
	if r.released.Load() != 0 {
		t.Fatal("a refused start released the caller's hold")
	}
	if len(r.m.Jobs()) != 1 {
		t.Fatalf("%+v", r.m.Jobs())
	}
	if _, err := r.m.StopJob("j1", ByModel); err != nil {
		t.Fatal(err)
	}
	r.start("true", "read") // the slot is free again
}

func TestAStartThatFailsHoldsNoSlot(t *testing.T) {
	r := newJobRig(t, Options{MaxJobs: 1})
	q := r.request("true", "read")
	q.OpenOutput = func(string) (*os.File, string, error) { return nil, "", errors.New("disk full") }
	if _, err := r.m.StartJob(q); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("%v", err)
	}
	q = r.request("true", "read")
	q.Build = func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "/nonexistent/shell") }
	if _, err := r.m.StartJob(q); err == nil {
		t.Fatal("a command that cannot start was started")
	}
	if len(r.m.Jobs()) != 0 || r.released.Load() != 0 {
		t.Fatalf("%+v released %d", r.m.Jobs(), r.released.Load())
	}
	r.start("true", "read")
}

func TestAPanicWhileWatchingStopsTheJob(t *testing.T) {
	r := newJobRig(t, Options{})
	r.m.watchHook = func(string) { panic("boom") }
	r.start("sleep "+uniqueSleep(), "write")
	n := r.notice()
	if !n.StartsTurn || !strings.HasPrefix(n.Text, "watching background job j1 failed inside nagent, so it was stopped after") {
		t.Fatalf("%+v", n)
	}
	if strings.Contains(n.Text, "boom") {
		t.Fatal("the panic's text reached the model")
	}
	j := r.info("j1")
	if j.State != StateFailed {
		t.Fatalf("%+v", j)
	}
	r.event(OpJobFailed)
	if r.released.Load() != 1 {
		t.Fatal("the hold was not released")
	}
}

func TestTheOperatorsStopRidesAlong(t *testing.T) {
	r := newJobRig(t, Options{})
	r.start("sleep "+uniqueSleep(), "write")
	if _, err := r.m.StopJob("j1", ByOperator); err != nil {
		t.Fatal(err)
	}
	n := r.notice()
	if n.StartsTurn || !strings.HasPrefix(n.Text, "the operator stopped background job j1 after") {
		t.Fatalf("%+v", n)
	}
}

func TestTheCeilingStopsTheWriteLane(t *testing.T) {
	r := newJobRig(t, Options{})
	r.start("sleep "+uniqueSleep(), "read")
	r.start("sleep "+uniqueSleep(), "write")
	if n := r.m.StopLane("write", ByCeiling); n != 1 {
		t.Fatalf("stopped %d", n)
	}
	n := r.notice()
	if n.StartsTurn || n.ID != "j2" || !strings.Contains(n.Text, "(write lane) was stopped after") || !strings.Contains(n.Text, "read-only ceiling") {
		t.Fatalf("%+v", n)
	}
	if !r.info("j1").Running() {
		t.Fatal("the read lane's job was stopped")
	}
	if e := r.event(OpJobStopped); e.By != ByCeiling || e.ID != "j2" {
		t.Fatalf("%+v", e)
	}
}

func TestStopAllAndCloseTellNoOne(t *testing.T) {
	r := newJobRig(t, Options{RecordDir: filepath.Join(t.TempDir(), "background")})
	r.start("sleep "+uniqueSleep(), "read")
	procs := r.seen("j1")
	r.m.StopAll(ByClear)
	r.noNotice()
	if e := r.event(OpJobStopped); e.By != ByClear {
		t.Fatalf("%+v", e)
	}
	if anyAlive(procs) {
		t.Fatal("survived")
	}
	r.start("sleep "+uniqueSleep(), "read")
	procs = r.seen("j2")
	r.m.Close()
	r.noNotice()
	if anyAlive(procs) {
		t.Fatal("survived the session's end")
	}
	if _, err := r.m.StartJob(r.request("true", "read")); !errors.Is(err, ErrClosed) {
		t.Fatalf("%v", err)
	}
	r.mu.Lock()
	last := r.events[len(r.events)-1]
	r.mu.Unlock()
	if last.Op != OpJobStopped || last.By != BySessionEnd {
		t.Fatalf("%+v", last)
	}
	if r.m.rec.root != nil {
		t.Fatal("the record directory is still open")
	}
	left, _ := os.ReadDir(r.m.opts.RecordDir)
	for _, e := range left {
		if e.Name() != sweepLock {
			t.Fatalf("left behind: %s", e.Name())
		}
	}
}

func TestOutputIsReadFromTheEnd(t *testing.T) {
	r := newJobRig(t, Options{})
	r.start("for i in $(seq 1 3000); do printf '%09d\\n' $i; done", "read")
	r.notice()
	info, tail, total, err := r.m.JobOutput("j1", 20)
	if err != nil || total != 30000 || string(tail) != "000002999\n000003000\n" || info.ID != "j1" {
		t.Fatalf("%q %d %v", tail, total, err)
	}
	// Past the kept tail the file answers.
	_, tail, _, _ = r.m.JobOutput("j1", tools.OutputCap)
	if len(tail) != tools.OutputCap || !strings.HasSuffix(string(tail), "000003000\n") || !strings.HasPrefix(string(tail), "000001001\n") {
		t.Fatalf("%d bytes from %q", len(tail), tail[:20])
	}
	if _, _, _, err := r.m.JobOutput("j7", 10); !errors.Is(err, ErrUnknownID) {
		t.Fatalf("%v", err)
	}
}

func TestPastTheSaveCapBytesAreOnlyCounted(t *testing.T) {
	r := newJobRig(t, Options{})
	over := tools.ShellSpoolCap + 1000
	r.start(fmt.Sprintf("head -c %d /dev/zero | tr '\\0' 'x'; echo END", over), "read")
	n := r.notice()
	if !strings.Contains(n.Text, fmt.Sprintf("of its %d bytes", over+4)) {
		t.Fatalf("%q", n.Text)
	}
	st, err := os.Stat(r.info("j1").Path)
	if err != nil || st.Size() != tools.ShellSpoolCap || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	// The kept tail answers past the cap.
	_, tail, total, _ := r.m.JobOutput("j1", 10)
	if string(tail) != "xxxxxxEND\n" || total != int64(over+4) {
		t.Fatalf("%q %d", tail, total)
	}
}

func TestEndedJobsAreKeptToTwenty(t *testing.T) {
	r := newJobRig(t, Options{})
	for range MaxEndedJobs + 2 {
		r.start("true", "read")
		r.notice()
	}
	list := r.m.Jobs()
	if len(list) != MaxEndedJobs || list[0].ID != "j3" {
		t.Fatalf("%d jobs from %s", len(list), list[0].ID)
	}
	if _, _, _, err := r.m.JobOutput("j1", 10); !errors.Is(err, ErrUnknownID) {
		t.Fatal("an evicted job is still readable")
	}
}

func TestRelocateOutputs(t *testing.T) {
	r := newJobRig(t, Options{})
	r.start("echo one", "read")
	held := r.notice()
	r.start("echo two; sleep "+uniqueSleep(), "read")
	waitUntil(t, func() bool { _, _, n, _ := r.m.JobOutput("j2", 10); return n > 0 })
	newDir := t.TempDir()
	repl := r.m.RelocateOutputs(func(p string) (string, error) {
		if strings.Contains(p, "j1") {
			return "", errors.New("cannot")
		}
		np := filepath.Join(newDir, filepath.Base(p))
		return np, os.Rename(p, np)
	})
	j1, j2 := r.info("j1"), r.info("j2")
	if !j1.Left || j1.Path != filepath.Join(r.dir, "background-j1.txt") {
		t.Fatalf("%+v", j1)
	}
	if j2.Left || j2.Path != filepath.Join(newDir, "background-j2.txt") {
		t.Fatalf("%+v", j2)
	}
	moved := held.Relocated(repl)
	if !strings.Contains(moved.Text, j1.Path+LeftBehind) {
		t.Fatalf("%q", moved.Text)
	}
	if again := moved.Relocated(repl); again.Text != moved.Text {
		t.Fatalf("applied twice: %q", again.Text)
	}
	r.m.MarkPrevious("old-session")
	// The moved file is still written, and the end names its new place.
	if _, err := r.m.StopJob("j2", ByOperator); err != nil {
		t.Fatal(err)
	}
	n := r.notice()
	if !strings.Contains(n.Text, "background job j2 (started in the previous conversation)") || !strings.Contains(n.Text, j2.Path) {
		t.Fatalf("%q", n.Text)
	}
	if e := r.event(OpJobStopped); e.Origin != "old-session" {
		t.Fatalf("%+v", e)
	}
	b, _ := os.ReadFile(j2.Path)
	if string(b) != "two\n" {
		t.Fatalf("%q", b)
	}
}

func TestTheRecordFollowsTheRunningJobs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "background")
	r := newJobRig(t, Options{RecordDir: dir})
	r.start("sleep "+uniqueSleep(), "read")
	me := procOf(t, os.Getpid())
	name := filepath.Join(dir, recordName(me))
	var rec recordFile
	waitUntil(t, func() bool {
		b, err := os.ReadFile(name)
		return err == nil && json.Unmarshal(b, &rec) == nil && len(rec.Jobs) == 1 && rec.Jobs[0].Leader != nil
	})
	if rec.Owner.PID != os.Getpid() || !rec.Owner.Start.Equal(me.Start) || rec.Jobs[0].ID != "j1" || rec.Jobs[0].State != StateRunning {
		t.Fatalf("%+v", rec)
	}
	if st, _ := os.Stat(name); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if rec.Jobs[0].Leader.Start.IsZero() {
		t.Fatal("the leader's start time is not recorded")
	}
	if _, err := r.m.StopJob("j1", ByModel); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatalf("the record outlived the jobs: %v", err)
	}
}

func TestARecordIsCappedByHalvingTheDescendants(t *testing.T) {
	f := recordFile{Jobs: []recordJob{{ID: "j1", Leader: &proctree.Proc{PID: 1}}}}
	for i := range 4000 {
		f.Jobs[0].Seen = append(f.Jobs[0].Seen, proctree.Proc{PID: i + 2, Start: time.Now()})
	}
	b, ok := encodeRecord(f)
	if !ok || len(b) > MaxRecordBytes {
		t.Fatalf("%d bytes", len(b))
	}
	var back recordFile
	if err := json.Unmarshal(b, &back); err != nil || back.Jobs[0].Leader == nil || len(back.Jobs[0].Seen) == 0 {
		t.Fatalf("%+v %v", back.Jobs[0].Leader, err)
	}
}

func TestJobTool(t *testing.T) {
	r := newJobRig(t, Options{})
	tool := JobTool(r.m)
	call := func(args map[string]any) (string, error) { return tool.Run(context.Background(), args) }
	if tool.Mutating {
		t.Fatal("background_job asks for approval")
	}
	if out, err := call(map[string]any{"action": "list"}); err != nil || out != "no background jobs in this session." {
		t.Fatalf("%q %v", out, err)
	}
	r.start("printf 'a\\nb\\n'; exit 2", "read")
	r.notice()
	r.start("echo running; sleep "+uniqueSleep(), "write")
	waitUntil(t, func() bool { _, _, n, _ := r.m.JobOutput("j2", 10); return n > 0 })
	out, err := call(map[string]any{"action": "list"})
	lines := strings.Split(out, "\n")
	if err != nil || len(lines) != 2 ||
		!strings.HasPrefix(lines[0], "j1 exited 2 after ") || !strings.Contains(lines[0], "[read] printf") || !strings.Contains(lines[0], "— output: "+filepath.Join(r.dir, "background-j1.txt")) ||
		!strings.HasPrefix(lines[1], "j2 running ") || !strings.Contains(lines[1], "[write] echo running; sleep") || strings.Contains(lines[1], "output:") {
		t.Fatalf("%q %v", out, err)
	}
	out, err = call(map[string]any{"action": "output", "id": "j1"})
	if err != nil || !strings.HasSuffix(out, "\nall 4 bytes of output:\na\nb\n") {
		t.Fatalf("%q %v", out, err)
	}
	out, err = call(map[string]any{"action": "output", "id": "j1", "tail_bytes": float64(2)})
	if err != nil || !strings.HasSuffix(out, "\nthe last 2 of 4 bytes of output:\nb\n") {
		t.Fatalf("%q %v", out, err)
	}
	for _, bad := range []any{float64(0), 1.5, "x"} {
		if _, err := call(map[string]any{"action": "output", "id": "j1", "tail_bytes": bad}); err == nil {
			t.Fatalf("tail_bytes %v accepted", bad)
		}
	}
	out, err = call(map[string]any{"action": "stop", "id": "j2"})
	if err != nil || !strings.HasPrefix(out, "j2 stopped: j2 stopped after ") {
		t.Fatalf("%q %v", out, err)
	}
	r.noNotice()
	if _, err := call(map[string]any{"action": "stop", "id": "j1"}); err == nil || !strings.Contains(err.Error(), "j1 had already ended: j1 exited 2") {
		t.Fatalf("%v", err)
	}
	if _, err := call(map[string]any{"action": "stop"}); err == nil || !strings.Contains(err.Error(), "id is required") {
		t.Fatalf("%v", err)
	}
	if _, err := call(map[string]any{"action": "output", "id": "j9"}); !errors.Is(err, ErrUnknownID) {
		t.Fatalf("%v", err)
	}
	if _, err := call(map[string]any{"action": "wait"}); err == nil {
		t.Fatal("an unknown action was taken")
	}
}

func TestShortCommand(t *testing.T) {
	if got := ShortCommand("  a\tb\nc\x1b[31m  "); got != "a b c [31m" {
		t.Fatalf("%q", got)
	}
	long := strings.Repeat("あ", 100)
	if got := ShortCommand(long); utf8.RuneCountInString(got) != 80 || !strings.HasSuffix(got, "…") {
		t.Fatalf("%q", got)
	}
	if got := ShortCommand(strings.Repeat("x", 80)); got != strings.Repeat("x", 80) {
		t.Fatalf("%q", got)
	}
}

func TestJobState(t *testing.T) {
	zero := 0
	for _, c := range []struct {
		j    JobInfo
		want string
	}{
		{JobInfo{State: StateRunning, Ran: 63 * time.Second}, "running 1m3s"},
		{JobInfo{State: StateExited, Exit: &zero, Ran: time.Second}, "exited 0 after 1s"},
		{JobInfo{State: StateExited, Signal: "killed", Ran: time.Second}, "ended by signal killed after 1s"},
		{JobInfo{State: StateTimedOut, Ran: time.Hour}, "timed out after 1h0m0s"},
		{JobInfo{State: StateStopped, Ran: time.Second}, "stopped after 1s"},
	} {
		if got := JobState(c.j); got != c.want {
			t.Errorf("%+v: %q", c.j, got)
		}
	}
}

func TestForgetEndedKeepsTheRunning(t *testing.T) {
	r := newJobRig(t, Options{})
	r.start("echo done", "read")
	r.notice()
	r.start("sleep "+uniqueSleep(), "read")
	path := r.info("j1").Path
	r.m.ForgetEnded()
	list := r.m.Jobs()
	if len(list) != 1 || list[0].ID != "j2" || !list[0].Running() {
		t.Fatalf("%+v", list)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("a forgotten job's file was removed")
	}
	if r.m.nextJob != 2 {
		t.Fatal("ids are reused")
	}
}

func TestEventAlarm(t *testing.T) {
	for op, want := range map[string]bool{OpAlarmSet: true, OpAlarmFired: true, OpAlarmCancelled: true, OpJobStarted: false, OpJobEnded: false, OpSwept: false} {
		if (Event{Op: op}).Alarm() != want {
			t.Errorf("%s", op)
		}
	}
}
