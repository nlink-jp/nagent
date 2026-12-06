package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/background"
	"github.com/nlink-jp/nagent/internal/tui"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// bgSession is a live session with only what /jobs and /clear's question
// read: the catalog, the session id and a manager on a fixed clock.
func bgSession(t *testing.T) (*liveSession, *[][]background.Notice) {
	t.Helper()
	var mu sync.Mutex
	var got [][]background.Notice
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	m := background.New(background.Options{
		Now: func() time.Time { return now },
		// No tick fires in a test: the alarms are only read.
		Tick: time.Hour,
		Deliver: func(n []background.Notice) {
			mu.Lock()
			got = append(got, n)
			mu.Unlock()
		},
	})
	t.Cleanup(m.Close)
	return &liveSession{msgs: uitext.For(uitext.EN), transcript: &transcript{sessionID: "sess-1"}, bg: m}, &got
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
	if len(*delivered) != 1 || len((*delivered)[0]) != 1 || (*delivered)[0][0].StartsTurn {
		t.Errorf("delivered %+v, want one notice that starts no turn", *delivered)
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

			if r.question != fmt.Sprintf(sess.msgs.ClearAskFmt, 1, 3) {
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
			if (outcome == nil) != (c.outcome == nil) || (outcome != nil && *outcome != *c.outcome) {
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

func TestTUINoticesOffWithoutAManager(t *testing.T) {
	opts := tuiNotices(&liveSession{}, &sync.WaitGroup{}, func(tea.Msg) {}, func() string { return "" })
	if opts.Start != nil || opts.StartWith != nil || opts.Clear != nil || opts.Counts != nil {
		t.Error("a session without alarms wired the TUI's notices")
	}
}
