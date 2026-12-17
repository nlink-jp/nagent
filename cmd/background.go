package cmd

// What runs behind the conversation, wired into the session (design
// §20): the manager of alarms and background jobs, the queue its notices
// reach the TUI through, /jobs, /clear's question when something is held,
// and the startup sweep of what a dead nagent left running.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/background"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/statedir"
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
// tool, and — unless [background].max_jobs is 0 — shell_exec's background
// form and the background_job tool. It runs before the agent reads the
// declarations, which do not change in a session (addendum C).
func wireBackground(sess *liveSession) error {
	q := &noticeQueue{send: sess.surf.sendNotices}
	sess.notices = q
	opts := background.Options{
		Deliver:    q.push,
		Observe:    sess.observeBackground,
		MaxAlarms:  sess.cfg.Background.MaxAlarms,
		MaxJobs:    sess.cfg.Background.MaxJobs,
		JobTimeout: time.Duration(sess.cfg.Background.JobTimeoutSec) * time.Second,
	}
	if dir, err := backgroundRecordDir(); err == nil {
		opts.RecordDir = dir
	}
	sess.bg = background.New(opts)
	if err := sess.registry.Register(background.AlarmTool(sess.bg)); err != nil {
		return err
	}
	if sess.cfg.Background.MaxJobs == 0 {
		return nil
	}
	sess.registry.SetBackground(sess.bg)
	return sess.registry.Register(background.JobTool(sess.bg))
}

// backgroundRecordDir is where running jobs are recorded for the startup
// sweep (design §20.12): in the state root, which no lane can write.
func backgroundRecordDir() (string, error) {
	root, err := statedir.Root()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "background"), nil
}

// observeBackground writes an event's record and telemetry. Records and
// events carry metadata only (design §20.15).
func (sess *liveSession) observeBackground(e background.Event) {
	if sess.ag != nil {
		sess.ag.Record(session.KindBackground, session.BackgroundRecord{
			Op: e.Op, ID: e.ID, By: e.By, Lane: e.Lane, ExitStatus: e.Exit,
			DurationMS: e.Duration.Milliseconds(), LateMS: e.Late.Milliseconds(), OriginSession: e.Origin,
		})
	}
	if e.Alarm() {
		sess.sink.BackgroundAlarm(e.Op, e.By, e.Late, e.Origin)
		return
	}
	sess.sink.BackgroundJob(e.Op, e.By, e.Lane, e.Exit, e.Duration, e.Origin)
}

// onReadOnly stops the write lane's background jobs when the read-only
// ceiling comes into force (design §20.8.1, point for decision 3): the
// permission they started under no longer holds. The read lane's run on.
func (sess *liveSession) onReadOnly(string) {
	if sess.bg != nil {
		sess.bg.StopLane(sandbox.LaneWrite.String(), background.ByCeiling)
	}
}

// sweepBackground stops what dead nagent processes left running, once at
// the start of an interactive session (design §20.12), and says so in a
// line when it stopped anything.
func (sess *liveSession) sweepBackground(dir string) string {
	events, err := background.Sweep(dir)
	for _, e := range events {
		sess.observeBackground(e)
	}
	var line string
	if len(events) > 0 {
		line = fmt.Sprintf(sess.msgs.JobsSweptFmt, len(events))
	}
	if err != nil {
		if line != "" {
			line += "\n"
		}
		line += fmt.Sprintf("background: %v", err)
	}
	return line
}

// tuiNotices wires the TUI's notice delivery to the session (design
// §20.4–§20.6, §20.11). Without a manager it is the zero options: the
// TUI then holds, starts and shows nothing, and /clear runs as before.
// Every runner is counted in runners, like the TUI's other runners.
//
// afterTurn is the TUI's, called when an operator turn carrying notices
// ends and before TurnDone, as StartTurn calls it: the operator typed
// the message, and automatic titling counts it (design §26.5).
func tuiNotices(sess *liveSession, runners *sync.WaitGroup, send func(tea.Msg), runClear func() string, afterTurn func(error)) tui.NoticeOptions {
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
				err = turnErr(ctx, err)
				if afterTurn != nil {
					afterTurn(err)
				}
				send(tui.TurnDone{Err: err})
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
// manager, so the TUI runs it in the middle of a turn too. An id's first
// letter says what it names: a… an alarm, j… a background job.
func (sess *liveSession) jobsCommand(input string) (string, bool) {
	if sess.bg == nil {
		return sess.msgs.JobsUnavailable, true
	}
	f := strings.Fields(input)
	switch {
	case len(f) == 1:
		return sess.jobsList(), false
	case len(f) == 3 && f[1] == "stop" && strings.HasPrefix(f[2], "a"):
		if err := sess.bg.CancelAlarm(f[2], background.ByOperator); err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf(sess.msgs.JobsCancelledFmt, f[2]), false
	case len(f) == 3 && f[1] == "stop":
		info, err := sess.bg.StopJob(f[2], background.ByOperator)
		if errors.Is(err, background.ErrJobEnded) {
			return fmt.Sprintf("%s: %s", f[2], sess.jobState(info)), true
		}
		if err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf(sess.msgs.JobsStoppedFmt, f[2]), false
	case len(f) == 3 && f[1] == "output":
		return sess.jobsOutput(f[2])
	}
	return sess.msgs.JobsUsage, true
}

// jobsList is /jobs alone: the alarms not yet fired, then the background
// jobs, running and ended, each ended one with its output file.
func (sess *liveSession) jobsList() string {
	alarms, jobs := sess.bg.Alarms(), sess.bg.Jobs()
	if len(alarms)+len(jobs) == 0 {
		return sess.msgs.JobsNone
	}
	var b strings.Builder
	for _, a := range alarms {
		fmt.Fprintf(&b, sess.msgs.JobsAlarmFmt, a.ID, background.FormatDuration(a.Remaining))
		if a.Origin != "" {
			b.WriteString(sess.msgs.JobsPrevious)
		}
		b.WriteByte('\n')
		if a.Memo != "" {
			fmt.Fprintf(&b, "    %s\n", a.Memo)
		}
	}
	for _, j := range jobs {
		fmt.Fprintf(&b, sess.msgs.JobsJobFmt, j.ID, sess.jobState(j), j.Lane, j.Command)
		if j.Origin != "" {
			b.WriteString(sess.msgs.JobsPreviousJob)
		}
		b.WriteByte('\n')
		if !j.Running() && j.Path != "" {
			path := j.Path
			if j.Left {
				path += sess.msgs.JobsLeftBehind
			}
			fmt.Fprintf(&b, sess.msgs.JobsOutputFileFmt+"\n", path)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// jobState is a job's state in the operator's language.
func (sess *liveSession) jobState(j background.JobInfo) string {
	ran := background.FormatDuration(j.Ran)
	switch {
	case j.Running():
		return fmt.Sprintf(sess.msgs.JobStateRunningFmt, ran)
	case j.State == background.StateExited && j.Exit != nil:
		return fmt.Sprintf(sess.msgs.JobStateExitedFmt, *j.Exit, ran)
	case j.State == background.StateExited:
		return fmt.Sprintf(sess.msgs.JobStateSignalFmt, j.Signal, ran)
	case j.State == background.StateTimedOut:
		return fmt.Sprintf(sess.msgs.JobStateTimedOutFmt, ran)
	case j.State == background.StateFailed:
		return fmt.Sprintf(sess.msgs.JobStateFailedFmt, ran)
	}
	return fmt.Sprintf(sess.msgs.JobStateStoppedFmt, ran)
}

// jobsOutputLines is how much of a job's output /jobs output shows: the
// last lines that fit a screen.
const (
	jobsOutputLines = 40
	jobsOutputBytes = 8 << 10
)

// jobsOutput is /jobs output <id>: the end of what a job printed so far.
// Every line carries the outside-text mark, so a line of output that
// starts like the operator's input never reads as it (design §20.3).
func (sess *liveSession) jobsOutput(id string) (string, bool) {
	info, tail, total, err := sess.bg.JobOutput(id, jobsOutputBytes)
	if err != nil {
		return err.Error(), true
	}
	if total == 0 {
		return fmt.Sprintf(sess.msgs.JobsNoOutputFmt, id), false
	}
	lines := strings.Split(strings.TrimRight(string(tail), "\n"), "\n")
	if len(lines) > jobsOutputLines {
		lines = lines[len(lines)-jobsOutputLines:]
	}
	shown := 0
	for _, l := range lines {
		shown += len(l) + 1
	}
	shown = min(shown, len(tail))
	var b strings.Builder
	fmt.Fprintf(&b, sess.msgs.JobsJobFmt, info.ID, sess.jobState(info), info.Lane, info.Command)
	b.WriteByte('\n')
	fmt.Fprintf(&b, sess.msgs.JobsOutputHeadFmt, info.ID, shown, total)
	for _, l := range lines {
		b.WriteString("\n│ " + l)
	}
	return b.String(), false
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
	alarms, jobs := sess.bg.Counts()
	q := fmt.Sprintf(sess.msgs.ClearAskFmt, jobs, alarms, held)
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
		// clear moves the jobs' output files into the new work
		// directory before it removes the old one.
		sess.carryJobs = true
		out := runClear()
		moved := sess.movedOutputs
		sess.carryJobs, sess.movedOutputs = false, nil
		send(tui.ClearOutcome{Continue: true, Moved: moved})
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

// carryJobOutputs is /clear's part in background work (design §20.11):
// answered "continue", the jobs' output files move from the old work
// directory into the new one, through an os.Root on the directory both
// sit in — the lanes can write the work directories, so neither is
// touched by an absolute path; otherwise the ended jobs are forgotten,
// their files left where they are. It runs before the old directory is
// removed if empty.
func (sess *liveSession) carryJobOutputs(oldDir, newDir string) {
	if sess.bg == nil {
		return
	}
	if !sess.carryJobs {
		sess.bg.ForgetEnded()
		return
	}
	move, done := workDirMover(oldDir, newDir)
	defer done()
	sess.movedOutputs = sess.bg.RelocateOutputs(move)
}

// workDirMover returns a move of a file from oldDir into newDir, two
// session work directories of one project: siblings, so one os.Root on
// their parent reaches both by name. A file not directly in oldDir, or a
// directory missing, is not moved.
func workDirMover(oldDir, newDir string) (move func(string) (string, error), done func()) {
	fail := func(err error) (func(string) (string, error), func()) {
		return func(string) (string, error) { return "", err }, func() {}
	}
	if oldDir == "" || newDir == "" {
		return fail(errors.New("no work directory"))
	}
	from, err1 := filepath.EvalSymlinks(oldDir)
	to, err2 := filepath.EvalSymlinks(newDir)
	if err := errors.Join(err1, err2); err != nil {
		return fail(err)
	}
	parent := filepath.Dir(from)
	if filepath.Dir(to) != parent {
		return fail(fmt.Errorf("%s and %s are not in one directory", from, to))
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return fail(err)
	}
	return func(p string) (string, error) {
		dir, name := filepath.Split(p)
		if real, err := filepath.EvalSymlinks(filepath.Clean(dir)); err != nil || real != from {
			return "", fmt.Errorf("%s is not in the work directory", p)
		}
		if err := root.Rename(filepath.Join(filepath.Base(from), name), filepath.Join(filepath.Base(to), name)); err != nil {
			return "", err
		}
		return filepath.Join(to, name), nil
	}, func() { _ = root.Close() }
}
