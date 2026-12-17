package cmd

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

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/background"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/tui"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// deliveries holds what the manager delivered. Deliver runs on the
// manager's goroutine, so the test reads and resets it under the same
// lock (a bare slice raced under -race).
type deliveries struct {
	mu  sync.Mutex
	got [][]background.Notice
}

func (d *deliveries) get() [][]background.Notice {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([][]background.Notice(nil), d.got...)
}

func (d *deliveries) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.got = nil
}

// bgSession is a live session with only what /jobs and /clear's question
// read: the catalog, the session id and a manager on a fixed clock.
func bgSession(t *testing.T) (*liveSession, *deliveries) {
	t.Helper()
	got := &deliveries{}
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	m := background.New(background.Options{
		Now: func() time.Time { return now },
		// No tick fires in a test: the alarms are only read.
		Tick: time.Hour,
		Deliver: func(n []background.Notice) {
			got.mu.Lock()
			got.got = append(got.got, n)
			got.mu.Unlock()
		},
	})
	t.Cleanup(m.Close)
	return &liveSession{msgs: uitext.For(uitext.EN), transcript: &transcript{sessionID: "sess-1"}, bg: m}, got
}

func TestJobsCommand(t *testing.T) {
	t.Run("without a manager", func(t *testing.T) {
		sess := &liveSession{msgs: uitext.For(uitext.EN)}
		out, isErr := sess.jobsCommand("/jobs")
		if out != sess.msgs.JobsUnavailable || !isErr {
			t.Errorf("got %q, %v", out, isErr)
		}
	})
	sess, delivered := bgSession(t)
	if out, isErr := sess.jobsCommand("/jobs"); out != sess.msgs.JobsNone || isErr {
		t.Errorf("empty list: got %q, %v", out, isErr)
	}
	if _, err := sess.bg.SetAlarm(90*time.Second, "check the export job"); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.bg.SetAlarm(2*time.Minute, ""); err != nil {
		t.Fatal(err)
	}
	out, isErr := sess.jobsCommand("/jobs  ")
	want := "a1  alarm, fires in 1m30s\n    check the export job\na2  alarm, fires in 2m0s"
	if out != want || isErr {
		t.Errorf("list:\ngot  %q\nwant %q", out, want)
	}
	sess.bg.MarkPrevious("sess-0")
	if out, _ := sess.jobsCommand("/jobs"); !strings.Contains(out, "a1  alarm, fires in 1m30s"+sess.msgs.JobsPrevious+"\n") {
		t.Errorf("an alarm from the previous conversation is not marked:\n%s", out)
	}

	for _, c := range []struct{ in, want string }{
		{"/jobs stop a9", background.ErrUnknownID.Error()},
		{"/jobs stop j1", background.ErrUnknownID.Error()},
		{"/jobs output j1", background.ErrUnknownID.Error()},
		{"/jobs output", sess.msgs.JobsUsage},
		{"/jobs wipe a1", sess.msgs.JobsUsage},
		{"/jobs stop a1 a2", sess.msgs.JobsUsage},
	} {
		out, isErr := sess.jobsCommand(c.in)
		if !isErr || !strings.Contains(out, c.want) {
			t.Errorf("%s: got %q, %v; want an error with %q", c.in, out, isErr, c.want)
		}
	}
	if len(sess.bg.Alarms()) != 2 {
		t.Fatal("a refused command changed the alarms")
	}

	out, isErr = sess.jobsCommand("/jobs stop a1")
	if out != fmt.Sprintf(sess.msgs.JobsCancelledFmt, "a1") || isErr {
		t.Errorf("stop: got %q, %v", out, isErr)
	}
	if l := sess.bg.Alarms(); len(l) != 1 || l[0].ID != "a2" {
		t.Errorf("after stop a1: %+v", l)
	}
	// The operator's cancellation reaches the model, without starting a
	// turn of its own (design §20.10).
	if len(delivered.get()) != 1 || len(delivered.get()[0]) != 1 || delivered.get()[0][0].StartsTurn {
		t.Errorf("delivered %+v, want one notice that starts no turn", delivered.get())
	}
}

// clearRig records what /clear's off-loop path asks and sends.
type clearRig struct {
	question string
	options  []string
	cleared  int
	sent     []tea.Msg
}

func (r *clearRig) ask(idx int, err error) askFunc {
	return func(_ context.Context, q string, opts []string) (int, error) {
		r.question, r.options = q, opts
		return idx, err
	}
}

func (r *clearRig) runClear() string { r.cleared++; return "history cleared\n" }
func (r *clearRig) send(m tea.Msg)   { r.sent = append(r.sent, m) }

func TestClearWithBackground(t *testing.T) {
	for _, c := range []struct {
		name     string
		idx      int
		err      error
		cleared  int
		outcome  *tui.ClearOutcome
		alarms   int
		origin   string
		lastLine string
	}{
		{name: "cancel", idx: 0, alarms: 1, lastLine: "/clear cancelled — the conversation is kept"},
		{name: "declined question", idx: 2, err: errors.New("no answer"), alarms: 1, lastLine: "/clear cancelled — the conversation is kept"},
		{name: "continue", idx: 1, cleared: 1, outcome: &tui.ClearOutcome{Continue: true}, alarms: 1, origin: "sess-1", lastLine: "history cleared"},
		{name: "stop", idx: 2, cleared: 1, outcome: &tui.ClearOutcome{Stop: true}, alarms: 0, lastLine: "history cleared"},
	} {
		t.Run(c.name, func(t *testing.T) {
			sess, _ := bgSession(t)
			if _, err := sess.bg.SetAlarm(time.Minute, "memo"); err != nil {
				t.Fatal(err)
			}
			r := &clearRig{}
			sess.clearWithBackground(context.Background(), 3, r.ask(c.idx, c.err), r.runClear, r.send)

			if r.question != fmt.Sprintf(sess.msgs.ClearAskFmt, 0, 1, 3) {
				t.Errorf("question %q", r.question)
			}
			// Cancel first: what an Enter answers (design §20.11).
			wantOpts := []string{sess.msgs.ClearCancel, sess.msgs.ClearContinue, sess.msgs.ClearStop}
			if strings.Join(r.options, "|") != strings.Join(wantOpts, "|") {
				t.Errorf("options %q", r.options)
			}
			if r.cleared != c.cleared {
				t.Errorf("cleared %d times, want %d", r.cleared, c.cleared)
			}
			var outcome *tui.ClearOutcome
			var lines []string
			for _, m := range r.sent {
				switch m := m.(type) {
				case tui.ClearOutcome:
					outcome = &m
				case tui.Output:
					lines = m.Lines
				}
			}
			if (outcome == nil) != (c.outcome == nil) || (outcome != nil && (outcome.Continue != c.outcome.Continue || outcome.Stop != c.outcome.Stop)) {
				t.Errorf("outcome %+v, want %+v", outcome, c.outcome)
			}
			if len(lines) == 0 || lines[len(lines)-1] != c.lastLine {
				t.Errorf("output %q, want it to end with %q", lines, c.lastLine)
			}
			// The outcome comes before the output, and TurnDone last: the
			// TUI applies the answer to the held notices, then shows it.
			if done, ok := r.sent[len(r.sent)-1].(tui.TurnDone); !ok || done.Err != nil {
				t.Errorf("last message %#v, want a clean TurnDone", r.sent[len(r.sent)-1])
			}
			if c.outcome != nil {
				if _, ok := r.sent[0].(tui.ClearOutcome); !ok {
					t.Errorf("first message %#v, want the ClearOutcome", r.sent[0])
				}
			}
			list := sess.bg.Alarms()
			if len(list) != c.alarms {
				t.Fatalf("%d alarms left, want %d", len(list), c.alarms)
			}
			if c.alarms > 0 && list[0].Origin != c.origin {
				t.Errorf("origin %q, want %q", list[0].Origin, c.origin)
			}
		})
	}

	t.Run("interrupted", func(t *testing.T) {
		sess, _ := bgSession(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := &clearRig{}
		sess.clearWithBackground(ctx, 0, r.ask(0, ctx.Err()), r.runClear, r.send)
		if done, ok := r.sent[len(r.sent)-1].(tui.TurnDone); !ok || !errors.Is(done.Err, context.Canceled) {
			t.Errorf("last message %#v, want an interrupted TurnDone", r.sent[len(r.sent)-1])
		}
	})
}

// The queue hands batches over in the order they came and never makes
// the caller wait: /jobs stop delivers from inside the TUI's Update,
// where a Send does not return until Update does.
func TestNoticeQueueKeepsOrderWithoutBlocking(t *testing.T) {
	release := make(chan struct{})
	got := make(chan string, 8)
	// One sender at a time: two would race each other to the program,
	// and the batches could arrive out of order.
	var inFlight, most atomic.Int32
	q := &noticeQueue{send: func(n []background.Notice) {
		c := inFlight.Add(1)
		for m := most.Load(); c > m && !most.CompareAndSwap(m, c); m = most.Load() {
		}
		<-release
		inFlight.Add(-1)
		got <- n[0].ID
	}}
	pushed := make(chan struct{})
	go func() {
		for _, id := range []string{"a1", "a2", "a3"} {
			q.push([]background.Notice{{ID: id}})
		}
		close(pushed)
	}()
	select {
	case <-pushed:
	case <-time.After(2 * time.Second):
		t.Fatal("push waited for the receiver")
	}
	// A moment for a second sender to start, were there one.
	time.Sleep(100 * time.Millisecond)
	close(release)
	for _, want := range []string{"a1", "a2", "a3"} {
		select {
		case id := <-got:
			if id != want {
				t.Fatalf("got %s, want %s", id, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s never arrived", want)
		}
	}
	if most.Load() != 1 {
		t.Errorf("%d senders ran at once", most.Load())
	}
	// Drained, the queue starts a sender again for the next batch.
	q.push([]background.Notice{{ID: "a4"}})
	select {
	case id := <-got:
		if id != "a4" {
			t.Fatalf("got %s, want a4", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a batch after the queue drained never arrived")
	}
}

func TestRequeueIfBlocked(t *testing.T) {
	notices := []background.Notice{{ID: "a1", StartsTurn: true}}
	for _, c := range []struct {
		name    string
		err     error
		notices []background.Notice
		want    bool
	}{
		{"blocked", agent.ErrPromptBlocked, notices, true},
		{"blocked, wrapped", fmt.Errorf("turn: %w", agent.ErrPromptBlocked), notices, true},
		{"blocked, nothing held", agent.ErrPromptBlocked, nil, false},
		{"another failure", errors.New("backend"), notices, false},
		{"clean", nil, notices, false},
	} {
		var sent []tea.Msg
		requeueIfBlocked(c.err, c.notices, func(m tea.Msg) { sent = append(sent, m) })
		if !c.want {
			if len(sent) != 0 {
				t.Errorf("%s: sent %#v", c.name, sent)
			}
			continue
		}
		n, ok := sent[0].(tui.Notices)
		if len(sent) != 1 || !ok || !n.Requeue || len(n.Items) != 1 || n.Items[0].ID != "a1" {
			t.Errorf("%s: sent %#v, want the notices requeued", c.name, sent)
		}
	}
}

func TestTurnErrors(t *testing.T) {
	live := context.Background()
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	backendErr := errors.New("backend")
	if interruptedErr(live) != nil || !errors.Is(interruptedErr(gone), context.Canceled) {
		t.Error("interruptedErr")
	}
	if turnErr(live, nil) != nil || turnErr(live, backendErr) != backendErr {
		t.Error("turnErr passes a live turn's result through")
	}
	if turnErr(gone, nil) != nil || !errors.Is(turnErr(gone, backendErr), context.Canceled) {
		t.Error("turnErr maps a cancelled turn's failure to an interrupt")
	}
}

func TestWaitRunners(t *testing.T) {
	var wg sync.WaitGroup
	release := make(chan struct{})
	wg.Go(func() { <-release })
	start := time.Now()
	if waitRunners(&wg, 100*time.Millisecond) {
		t.Error("reported a stuck runner as ended")
	}
	if d := time.Since(start); d < 100*time.Millisecond || d > 2*time.Second {
		t.Errorf("waited %v for a 100ms grace", d)
	}
	close(release)
	if !waitRunners(&wg, 2*time.Second) {
		t.Error("an ended runner was not seen")
	}
}

type quitter chan struct{}

func (q quitter) Quit() { close(q) }

func TestQuitOnSignal(t *testing.T) {
	q := make(quitter)
	stop := quitOn(q, syscall.SIGUSR1)
	defer stop()
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-q:
	case <-time.After(2 * time.Second):
		t.Fatal("the signal did not quit the program")
	}
	stop() // a second stop is harmless
}

// Alarms are the TUI's (design §20.13): the predicate the runbook
// drafting tools use, so -p, a worker child and the plain REPL get
// neither the tool nor /jobs.
func TestBackgroundAllowed(t *testing.T) {
	for _, c := range []struct {
		oneShot, stdin, stdout, worker, want bool
	}{
		{false, true, true, false, true},
		{true, true, true, false, false},
		{false, false, true, false, false},
		{false, true, false, false, false},
		{false, true, true, true, false},
	} {
		if got := backgroundAllowed(c.oneShot, c.stdin, c.stdout, c.worker); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}

// max_jobs decides the declaration and the background_job tool (design
// §20.14); notice_turns reaches the TUI, every other key the Manager.
func TestWireBackgroundOffersJobsByMaxJobs(t *testing.T) {
	t.Setenv(statedir.EnvRoot, t.TempDir())
	for _, maxJobs := range []int{0, 1} {
		reg, err := tools.New(t.TempDir(), func(ctx context.Context, command string) *exec.Cmd {
			return exec.CommandContext(ctx, "/bin/sh", "-c", command)
		}, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		cfg := &config.Config{Background: config.BackgroundConfig{NoticeTurns: 9, MaxAlarms: 1, MaxJobs: maxJobs, JobTimeoutSec: 7}}
		sess := &liveSession{cfg: cfg, registry: reg, surf: &surface{}, msgs: uitext.For(uitext.EN)}
		if err := wireBackground(sess); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(sess.bg.Close)
		shell, _ := reg.Get(tools.ShellExecName)
		_, declared := shell.Parameters["properties"].(map[string]any)[tools.BackgroundArg]
		_, jobTool := reg.Get(background.JobToolName)
		_, alarmTool := reg.Get(background.AlarmToolName)
		if declared != (maxJobs > 0) || jobTool != (maxJobs > 0) || !alarmTool {
			t.Fatalf("max_jobs %d: background declared %v, background_job %v, alarm %v", maxJobs, declared, jobTool, alarmTool)
		}
		if opts := tuiNotices(sess, &sync.WaitGroup{}, func(tea.Msg) {}, func() string { return "" }, nil); opts.Bound != 9 {
			t.Fatalf("notice_turns did not reach the TUI: bound = %d", opts.Bound)
		}
		if _, err := sess.bg.SetAlarm(time.Minute, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := sess.bg.SetAlarm(time.Minute, ""); err == nil {
			t.Fatal("max_alarms did not reach the Manager: a second alarm was set")
		}
		if maxJobs == 0 {
			continue
		}
		dir := t.TempDir()
		req := func(command string) tools.JobRequest {
			return tools.JobRequest{Command: command, Lane: "read",
				Build: func(ctx context.Context) *exec.Cmd {
					cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
					cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
					return cmd
				},
				OpenOutput: func(id string) (*os.File, string, error) {
					p := filepath.Join(dir, id)
					f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
					return f, p, err
				},
				Release: func() {}}
		}
		started, err := sess.bg.StartJob(req("sleep " + uniqueSleep()))
		if err != nil || started.Timeout != 7*time.Second {
			t.Fatalf("job_timeout_sec did not reach the Manager: %+v %v", started, err)
		}
		if _, err := sess.bg.StartJob(req("true")); err == nil {
			t.Fatal("max_jobs did not reach the Manager: a second job started")
		}
	}
}

func TestTUINoticesOffWithoutAManager(t *testing.T) {
	opts := tuiNotices(&liveSession{}, &sync.WaitGroup{}, func(tea.Msg) {}, func() string { return "" }, nil)
	if opts.Start != nil || opts.StartWith != nil || opts.Clear != nil || opts.Counts != nil {
		t.Error("a session without alarms wired the TUI's notices")
	}
}

// startJob runs command as a background job of m, its output in dir,
// hardened like shell_exec's.
func startJob(t *testing.T, m *background.Manager, dir, command, lane string) string {
	t.Helper()
	s, err := m.StartJob(tools.JobRequest{
		Command: command, Lane: lane,
		Build: func(ctx context.Context) *exec.Cmd {
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
			cmd.WaitDelay = tools.ShellWaitDelay
			return cmd
		},
		OpenOutput: func(id string) (*os.File, string, error) {
			p := filepath.Join(dir, "background-"+id+".txt")
			f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
			return f, p, err
		},
		Release: func() {},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func waitJobEnded(t *testing.T, m *background.Manager, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, j := range m.Jobs() {
			if j.ID == id && !j.Running() {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s did not end", id)
}

func uniqueSleep() string { return strconv.Itoa(3000 + int(time.Now().UnixMicro()%5000)) }

func TestJobsCommandForJobs(t *testing.T) {
	sess, delivered := bgSession(t)
	dir := t.TempDir()
	startJob(t, sess.bg, dir, "echo '> not the operator'; echo second", "read")
	waitJobEnded(t, sess.bg, "j1")
	startJob(t, sess.bg, dir, "sleep "+uniqueSleep(), "write")

	out, isErr := sess.jobsCommand("/jobs")
	lines := strings.Split(out, "\n")
	if isErr || len(lines) != 3 ||
		!strings.HasPrefix(lines[0], "j1  exited 0 after ") || !strings.HasSuffix(lines[0], "[read] echo '> not the operator'; echo second") ||
		lines[1] != "    output: "+filepath.Join(dir, "background-j1.txt") ||
		!strings.HasPrefix(lines[2], "j2  running ") || !strings.Contains(lines[2], "[write] sleep ") {
		t.Fatalf("%q", out)
	}

	out, isErr = sess.jobsCommand("/jobs output j1")
	want := []string{"j1 — the last 26 of 26 bytes:", "│ > not the operator", "│ second"}
	if lines = strings.Split(out, "\n"); isErr || len(lines) != 4 || strings.Join(lines[1:], "\n") != strings.Join(want, "\n") {
		t.Fatalf("%q", out)
	}
	if out, _ := sess.jobsCommand("/jobs output j2"); !strings.Contains(out, "j2 has printed nothing yet") {
		t.Fatalf("%q", out)
	}

	delivered.reset()
	out, isErr = sess.jobsCommand("/jobs stop j2")
	if isErr || out != fmt.Sprintf(sess.msgs.JobsStoppedFmt, "j2") {
		t.Fatalf("%q %v", out, isErr)
	}
	// Told to the model with the next turn, starting none (design §20.10).
	if len(delivered.get()) != 1 || delivered.get()[0][0].StartsTurn || delivered.get()[0][0].ID != "j2" {
		t.Fatalf("%+v", delivered.get())
	}
	out, isErr = sess.jobsCommand("/jobs stop j1")
	if !isErr || !strings.HasPrefix(out, "j1: exited 0 after ") {
		t.Fatalf("%q %v", out, isErr)
	}
}

func TestJobsOutputShowsTheLastLines(t *testing.T) {
	sess, _ := bgSession(t)
	startJob(t, sess.bg, t.TempDir(), "seq 1 100", "read")
	waitJobEnded(t, sess.bg, "j1")
	out, _ := sess.jobsCommand("/jobs output j1")
	lines := strings.Split(out, "\n")
	if len(lines) != 2+jobsOutputLines || lines[2] != "│ 61" || lines[len(lines)-1] != "│ 100" {
		t.Fatalf("%d lines: %q…%q", len(lines), lines[:3], lines[len(lines)-1])
	}
	// 61..100: 9 two-digit lines and 31 more, and "100".
	if lines[1] != "j1 — the last 121 of 292 bytes:" {
		t.Fatalf("%q", lines[1])
	}
}

func TestJobsCommandInJapanese(t *testing.T) {
	sess, _ := bgSession(t)
	sess.msgs = uitext.For(uitext.JA)
	startJob(t, sess.bg, t.TempDir(), "exit 4", "read")
	waitJobEnded(t, sess.bg, "j1")
	if out, _ := sess.jobsCommand("/jobs"); !strings.HasPrefix(out, "j1  終了コード 4 で終了（0s 後）  [read] exit 4") {
		t.Fatalf("%q", out)
	}
}

func TestOnReadOnlyStopsTheWriteLane(t *testing.T) {
	sess, delivered := bgSession(t)
	dir := t.TempDir()
	startJob(t, sess.bg, dir, "sleep "+uniqueSleep(), "read")
	startJob(t, sess.bg, dir, "sleep "+uniqueSleep(), "write")
	sess.onReadOnly("auto")
	jobs := sess.bg.Jobs()
	if !jobs[0].Running() || jobs[1].State != background.StateStopped {
		t.Fatalf("%+v", jobs)
	}
	if len(delivered.get()) != 1 || !strings.Contains(delivered.get()[0][0].Text, "read-only ceiling") {
		t.Fatalf("%+v", delivered.get())
	}
	(&liveSession{}).onReadOnly("auto") // no manager: nothing to stop
}

func TestCarryJobOutputs(t *testing.T) {
	parent := t.TempDir()
	oldDir, newDir := filepath.Join(parent, "old"), filepath.Join(parent, "new")
	for _, d := range []string{oldDir, newDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	realNew, _ := filepath.EvalSymlinks(newDir)

	sess, _ := bgSession(t)
	startJob(t, sess.bg, oldDir, "echo kept", "read")
	waitJobEnded(t, sess.bg, "j1")
	oldPath := sess.bg.Jobs()[0].Path
	sess.carryJobs = true
	sess.carryJobOutputs(oldDir, newDir)
	want := filepath.Join(realNew, "background-j1.txt")
	if sess.movedOutputs[oldPath] != want || sess.bg.Jobs()[0].Path != want {
		t.Fatalf("%v %+v", sess.movedOutputs, sess.bg.Jobs())
	}
	if b, err := os.ReadFile(want); err != nil || string(b) != "kept\n" {
		t.Fatalf("%q %v", b, err)
	}

	// Not carried: the ended jobs are forgotten, their files left.
	sess.carryJobs, sess.movedOutputs = false, nil
	sess.carryJobOutputs(newDir, oldDir)
	if len(sess.bg.Jobs()) != 0 || sess.movedOutputs != nil {
		t.Fatalf("%+v", sess.bg.Jobs())
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal("a forgotten job's file was removed")
	}
	(&liveSession{}).carryJobOutputs(oldDir, newDir) // no manager
}

func TestWorkDirMover(t *testing.T) {
	parent := t.TempDir()
	oldDir, newDir, other := filepath.Join(parent, "old"), filepath.Join(parent, "new"), t.TempDir()
	for _, d := range []string{oldDir, newDir, filepath.Join(oldDir, "sub")} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(oldDir, "a.txt"), filepath.Join(oldDir, "sub", "b.txt")} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	move, done := workDirMover(oldDir, newDir)
	defer done()
	got, err := move(filepath.Join(oldDir, "a.txt"))
	realNew, _ := filepath.EvalSymlinks(newDir)
	if err != nil || got != filepath.Join(realNew, "a.txt") {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatal(err)
	}
	if _, err := move(filepath.Join(oldDir, "sub", "b.txt")); err == nil {
		t.Fatal("a file below the work directory was moved")
	}
	if _, err := move(filepath.Join(oldDir, "missing.txt")); err == nil {
		t.Fatal("a missing file was moved")
	}
	// A path elsewhere that names a file the work directory also has is
	// not taken for it.
	for _, d := range []string{filepath.Join(other, "a2.txt"), filepath.Join(oldDir, "a2.txt")} {
		if err := os.WriteFile(d, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := move(filepath.Join(other, "a2.txt")); err == nil {
		t.Fatal("a file outside the work directory was taken for one in it")
	}
	if _, err := os.Stat(filepath.Join(oldDir, "a2.txt")); err != nil {
		t.Fatal("the work directory's file of that name was moved")
	}
	// A new directory of the same name elsewhere is not the sibling.
	elsewhere := filepath.Join(other, "new")
	if err := os.Mkdir(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	m2, d2 := workDirMover(oldDir, elsewhere)
	if _, err := m2(filepath.Join(oldDir, "a2.txt")); err == nil {
		t.Fatal("moved into a directory that is not the sibling")
	}
	d2()
	if _, err := os.Stat(filepath.Join(oldDir, "a2.txt")); err != nil {
		t.Fatal("the file left the work directory")
	}
	for _, c := range [][2]string{{oldDir, other}, {"", newDir}, {oldDir, ""}, {filepath.Join(parent, "gone"), newDir}} {
		m, d := workDirMover(c[0], c[1])
		if _, err := m(filepath.Join(oldDir, "sub", "b.txt")); err == nil {
			t.Fatalf("%q → %q moved", c[0], c[1])
		}
		d()
	}
}

func TestClearAsksAboutRunningJobs(t *testing.T) {
	sess, _ := bgSession(t)
	startJob(t, sess.bg, t.TempDir(), "sleep "+uniqueSleep(), "read")
	r := &clearRig{}
	sess.askClear(context.Background(), 2, r.ask(0, nil))
	if r.question != fmt.Sprintf(sess.msgs.ClearAskFmt, 1, 0, 2) {
		t.Fatalf("%q", r.question)
	}
}

func TestClearContinueCarriesTheMoves(t *testing.T) {
	sess, _ := bgSession(t)
	if _, err := sess.bg.SetAlarm(time.Minute, ""); err != nil {
		t.Fatal(err)
	}
	r := &clearRig{}
	carried := false
	runClear := func() string {
		carried = sess.carryJobs
		sess.movedOutputs = map[string]string{"/old/x": "/new/x"}
		return "history cleared\n"
	}
	sess.clearWithBackground(context.Background(), 0, r.ask(1, nil), runClear, r.send)
	if !carried {
		t.Fatal("clear ran without carrying the jobs")
	}
	out, ok := r.sent[0].(tui.ClearOutcome)
	if !ok || !out.Continue || out.Moved["/old/x"] != "/new/x" {
		t.Fatalf("%#v", r.sent[0])
	}
	if sess.carryJobs || sess.movedOutputs != nil {
		t.Fatal("the carry outlived the clear")
	}
	// Stop carries nothing.
	if _, err := sess.bg.SetAlarm(time.Minute, ""); err != nil {
		t.Fatal(err)
	}
	carried = true
	sess.clearWithBackground(context.Background(), 0, r.ask(2, nil), func() string { carried = sess.carryJobs; return "" }, r.send)
	if carried {
		t.Fatal("stop carried the jobs")
	}
}

// spawnLeader starts a sleep leading its own group, as a job's leader,
// and returns it as the process table has it.
func spawnLeader(t *testing.T) proctree.Proc {
	t.Helper()
	cmd := exec.Command("/bin/sleep", uniqueSleep())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	tab, err := proctree.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := tab[cmd.Process.Pid]
	if !ok {
		t.Fatal("the leader is not in the process table")
	}
	return p
}

func TestSweepBackgroundSaysWhatItStopped(t *testing.T) {
	sess, _ := bgSession(t)
	if line := sess.sweepBackground(filepath.Join(t.TempDir(), "none")); line != "" {
		t.Fatalf("%q", line)
	}
	dir := t.TempDir()
	// Two jobs still running and one that ended by itself: only the two
	// are reported.
	j1, j2 := spawnLeader(t), spawnLeader(t)
	gone := j1
	gone.Start = gone.Start.Add(-time.Second)
	rec, _ := json.Marshal(map[string]any{
		"owner": map[string]any{"pid": 1, "start": "2001-01-01T00:00:00Z"},
		"jobs": []map[string]any{
			{"id": "j1", "state": "running", "leader": j1},
			{"id": "j2", "state": "running", "leader": j2},
			{"id": "j3", "state": "running", "leader": gone},
		},
	})
	if err := os.WriteFile(filepath.Join(dir, "1-978307200000000000.json"), rec, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2-978307200000000000.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	line := sess.sweepBackground(dir)
	if !strings.HasPrefix(line, fmt.Sprintf(sess.msgs.JobsSweptFmt, 2)+"\nbackground: 2-978307200000000000.json: ") {
		t.Fatalf("%q", line)
	}
}
