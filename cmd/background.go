package cmd

// What runs behind the conversation, wired into the session (design
// §20): the alarm manager, the queue its notices reach the TUI through,
// /jobs, and /clear's question when something is held.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/background"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/tui"
)

// backgroundAllowed is where alarms are offered (design §20.13): the
// TUI only, by the predicate the runbook drafting tools use. The plain
// REPL reads a dialog's answer from the stdin its script comes from, so
// a turn a notice started there would take the script's next line as
// its answer.
func backgroundAllowed(oneShot, stdinTTY, stdoutTTY, workerChild bool) bool {
	return runbookToolsAllowed(oneShot, stdinTTY, stdoutTTY, workerChild)
}

// wireBackground makes the session's manager and registers the alarm
// tool. Records and events carry metadata only (design §20.15).
func wireBackground(sess *liveSession) error {
	q := &noticeQueue{send: sess.surf.sendNotices}
	sess.notices = q
	sess.bg = background.New(background.Options{
		Deliver: q.push,
		Observe: func(e background.Event) {
			sess.ag.Record(session.KindBackground, session.BackgroundRecord{
				Op: e.Op, ID: e.ID, By: e.By, LateMS: e.Late.Milliseconds(), OriginSession: e.Origin,
			})
			sess.sink.BackgroundAlarm(e.Op, e.By, e.Late, e.Origin)
		},
	})
	return sess.registry.Register(background.AlarmTool(sess.bg))
}

// tuiNotices wires the TUI's notice delivery to the session (design
// §20.4–§20.6, §20.11). Without a manager it is the zero options: the
// TUI then holds, starts and shows nothing, and /clear runs as before.
// Every runner is counted in runners, like the TUI's other runners.
func tuiNotices(sess *liveSession, runners *sync.WaitGroup, send func(tea.Msg), runClear func() string) tui.NoticeOptions {
	if sess.bg == nil {
		return tui.NoticeOptions{}
	}
	text := func(s string) { send(tui.TextDelta(s)) }
	return tui.NoticeOptions{
		Start: func(ctx context.Context, notices []background.Notice) {
			runners.Go(func() {
				send(tui.TurnDone{Err: turnErr(ctx, sess.noticeTurn(ctx, notices, text))})
			})
		},
		StartWith: func(ctx context.Context, input string, notices []background.Notice) {
			runners.Go(func() {
				err := sess.turnWith(ctx, input, notices, text)
				requeueIfBlocked(err, notices, send)
				send(tui.TurnDone{Err: turnErr(ctx, err)})
			})
		},
		Bound:  sess.cfg.Background.NoticeTurns,
		Counts: sess.bg.Counts,
		Clear: func(ctx context.Context, held int) {
			runners.Go(func() {
				sess.clearWithBackground(ctx, held, sess.surf.askStrict, runClear, send)
			})
		},
		Record: sess.recordNoticeTurn,
	}
}

// turnErr is StartTurn's mapping: a failure the cancellation caused is
// an interrupt, not a backend error.
func turnErr(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return context.Canceled
	}
	return err
}

// runnerGrace is how long the session waits, after the program ends,
// for its cancelled runners to end.
const runnerGrace = 3 * time.Second

// waitRunners waits for the runners up to grace, and reports whether
// they all ended.
func waitRunners(wg *sync.WaitGroup, grace time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(grace):
		return false
	}
}

// quitOnHangup ends the program when the terminal hangs up, as /quit
// would, so the cleanups run (design §20.12). The returned func stops
// listening.
func quitOnHangup(p interface{ Quit() }) func() {
	return quitOn(p, syscall.SIGHUP)
}

func quitOn(p interface{ Quit() }, sig ...os.Signal) func() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, sig...)
	done := make(chan struct{})
	go func() {
		select {
		case <-ch:
			p.Quit()
		case <-done:
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			signal.Stop(ch)
			close(done)
		})
	}
}

// noticeQueue hands notice batches to the TUI in the order they came,
// without blocking the caller: an operator's /jobs cancellation is
// delivered from inside the TUI's Update, where a Send never returns
// (the backgroundWarning lesson, cmd/surface.go).
type noticeQueue struct {
	// send hands one batch over; it may block.
	send    func([]background.Notice)
	mu      sync.Mutex
	batches [][]background.Notice
	running bool
}

func (q *noticeQueue) push(n []background.Notice) {
	q.mu.Lock()
	q.batches = append(q.batches, n)
	if q.running {
		q.mu.Unlock()
		return
	}
	q.running = true
	q.mu.Unlock()
	go q.drain()
}

func (q *noticeQueue) drain() {
	for {
		q.mu.Lock()
		if len(q.batches) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		n := q.batches[0]
		q.batches = q.batches[1:]
		q.mu.Unlock()
		q.send(n)
	}
}

// sendNotices gives a batch to the program. Before the program runs
// there is no alarm to deliver; after it ends, nothing is delivered.
func (s *surface) sendNotices(n []background.Notice) {
	if s.ended.Load() {
		return
	}
	if p := s.prog.Load(); p != nil {
		p.Send(tui.Notices{Items: n})
	}
}

// recordNoticeTurn writes the notice_turn record and event.
func (sess *liveSession) recordNoticeTurn(outcome string, notices, chain int) {
	sess.ag.Record(session.KindNoticeTurn, session.NoticeTurnRecord{Outcome: outcome, Notices: notices, Chain: chain})
	sess.sink.NoticeTurn(outcome, notices, chain)
}

// jobsCommand is /jobs (design §20.10). It reads and changes only the
// manager, so the TUI runs it in the middle of a turn too.
func (sess *liveSession) jobsCommand(input string) (string, bool) {
	if sess.bg == nil {
		return sess.msgs.JobsUnavailable, true
	}
	f := strings.Fields(input)
	switch {
	case len(f) == 1:
		list := sess.bg.Alarms()
		if len(list) == 0 {
			return sess.msgs.JobsNone, false
		}
		var b strings.Builder
		for _, a := range list {
			fmt.Fprintf(&b, sess.msgs.JobsAlarmFmt, a.ID, background.FormatDuration(a.Remaining))
			if a.Origin != "" {
				b.WriteString(sess.msgs.JobsPrevious)
			}
			b.WriteByte('\n')
			if a.Memo != "" {
				fmt.Fprintf(&b, "    %s\n", a.Memo)
			}
		}
		return strings.TrimRight(b.String(), "\n"), false
	case len(f) == 3 && f[1] == "stop" && strings.HasPrefix(f[2], "a"):
		if err := sess.bg.CancelAlarm(f[2], background.ByOperator); err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf(sess.msgs.JobsCancelledFmt, f[2]), false
	case len(f) == 3 && (f[1] == "stop" || f[1] == "output"):
		// Background jobs (j…) come with stage 2 of design §20.
		return fmt.Sprintf("%v: %q", background.ErrUnknownID, f[2]), true
	}
	return sess.msgs.JobsUsage, true
}

// clearAnswer is what /clear's question was answered.
type clearAnswer int

const (
	clearCancel clearAnswer = iota
	clearContinue
	clearStop
)

// askClear asks what happens to the alarms and held notices (design
// §20.11). Cancel is first, so it is what an Enter answers; the question
// is strict, so no digit typed ahead answers it. A declined question is
// a cancel.
func (sess *liveSession) askClear(ctx context.Context, held int, ask askFunc) clearAnswer {
	alarms, _ := sess.bg.Counts()
	q := fmt.Sprintf(sess.msgs.ClearAskFmt, alarms, held)
	idx, err := ask(ctx, q, []string{sess.msgs.ClearCancel, sess.msgs.ClearContinue, sess.msgs.ClearStop})
	if err != nil {
		return clearCancel
	}
	switch idx {
	case 1:
		return clearContinue
	case 2:
		return clearStop
	}
	return clearCancel
}

// clearWithBackground is /clear when something is held. It runs off the
// TUI's loop — the question waits on that loop — and ends with
// ClearOutcome and TurnDone.
func (sess *liveSession) clearWithBackground(ctx context.Context, held int, ask askFunc, runClear func() string, send func(tea.Msg)) {
	switch sess.askClear(ctx, held, ask) {
	case clearContinue:
		sess.bg.MarkPrevious(sess.sessionID)
		out := runClear()
		send(tui.ClearOutcome{Continue: true})
		send(tui.Output{Lines: outputLines(out)})
	case clearStop:
		sess.bg.StopAll(background.ByClear)
		out := runClear()
		send(tui.ClearOutcome{Stop: true})
		send(tui.Output{Lines: outputLines(out)})
	default:
		send(tui.Output{Lines: []string{sess.msgs.ClearCancelled}})
	}
	send(tui.TurnDone{Err: interruptedErr(ctx)})
}

func outputLines(s string) []string {
	return strings.Split(strings.TrimRight(s, "\n"), "\n")
}

// interruptedErr is a runner's TurnDone error: context.Canceled when the
// operator interrupted it, so the TUI holds notices instead of starting
// a turn after it (design §20.4).
func interruptedErr(ctx context.Context) error {
	if ctx.Err() != nil {
		return context.Canceled
	}
	return nil
}

// requeueIfBlocked hands held notices back to the TUI when the prompt
// hook blocked the message they rode with: nothing was recorded, the
// notices included (design §20.5).
func requeueIfBlocked(err error, notices []background.Notice, send func(tea.Msg)) {
	if errors.Is(err, agent.ErrPromptBlocked) && len(notices) > 0 {
		send(tui.Notices{Items: notices, Requeue: true})
	}
}
