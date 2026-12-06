package background

// Background jobs (design §20.8–§20.12): a shell_exec call the model
// asked to run in the background, started by the Manager and watched by
// a goroutine of its own until it ends. The job's context is the
// Manager's, not the turn's, so Ctrl+C on a turn leaves it running; the
// tool, /jobs, /clear's answer, the session's end, the time limit and
// the read-only ceiling stop it.
//
// Stopping never trusts a pid alone: the leader and every descendant the
// watch saw are recorded with their start times, and internal/proctree
// signals only a process whose start time still matches (knowledge
// containers-and-infra: a recorded pid can belong to someone else by
// the time it is used).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/tools"
)

// Fixed bounds and defaults of background work (design §20.9, §20.14).
const (
	// MaxEndedJobs is how many ended jobs the session keeps listed.
	MaxEndedJobs = 20
	// DefaultMaxJobs and DefaultJobTimeout stand in for a zero option.
	DefaultMaxJobs    = 4
	DefaultJobTimeout = time.Hour
	// DefaultWatch is how often a job's process tree is looked at and
	// its time limit compared.
	DefaultWatch = time.Second
	// noticeTail is the most of a job's output a notice carries.
	noticeTail = 4096
	// commandShown is how much of a command a list and a notice show.
	commandShown = 80
	// maxSeen bounds the descendants kept for one job.
	maxSeen = 64
)

// Operations of background work (design §20.15).
const (
	OpJobStarted  = "job_started"
	OpJobEnded    = "job_ended"
	OpJobStopped  = "job_stopped"
	OpJobTimedOut = "job_timed_out"
	OpJobFailed   = "job_failed"
	OpSwept       = "swept"
)

// Causes of background work's events (design §20.15).
const (
	ByTimeout = "timeout"
	ByCeiling = "ceiling"
	BySweep   = "startup_sweep"
)

// Job states (design §20.9).
const (
	StateStarting = "starting"
	StateRunning  = "running"
	StateExited   = "exited"
	StateStopped  = "stopped"
	StateTimedOut = "timed_out"
	StateFailed   = "failed"
)

// JobInfo describes one job, running or ended.
type JobInfo struct {
	ID      string
	Command string // its start, controls replaced, at most 80 characters
	Lane    string
	State   string
	Ran     time.Duration
	Exit    *int   // ended: the exit status, nil when a signal ended it
	Signal  string // ended by a signal: its name
	Path    string // the output file
	// Left says /clear could not move the file into the new
	// conversation's work directory.
	Left   bool
	Origin string // the session that started it, when an earlier one
}

// Running reports whether the job has not ended.
func (j JobInfo) Running() bool { return j.State == StateRunning || j.State == StateStarting }

type job struct {
	id, command, lane string
	timeout           time.Duration
	stopReq           chan string // the first stop's cause; buffered, sent once
	done              chan struct{}

	// Set before the job runs, read after: no lock.
	startAwake time.Duration
	out        *bounded.HeadTail
	file       *os.File
	cancel     context.CancelFunc
	release    func()

	// Under the Manager's lock.
	state   string
	path    string
	left    bool
	origin  string
	leader  proctree.Proc
	seen    []proctree.Proc
	stopBy  string
	exit    *int
	signal  string
	ran     time.Duration
	evicted bool
}

// keepOpen hands the job's file to a HeadTail without letting it close
// the file: the job's output is read back from the same descriptor after
// the job ends.
type keepOpen struct{ io.Writer }

func (keepOpen) Close() error { return nil }

// StartJob starts a background job (tools.BackgroundJobs). On an error
// nothing runs, the request's Release is the caller's, and the output
// file, if made, is closed.
func (m *Manager) StartJob(req tools.JobRequest) (tools.JobStarted, error) {
	timeout := m.opts.JobTimeout
	if req.Timeout > 0 && req.Timeout < timeout {
		timeout = req.Timeout
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return tools.JobStarted{}, ErrClosed
	}
	if n := m.runningLocked(); n >= m.opts.MaxJobs {
		m.mu.Unlock()
		return tools.JobStarted{}, fmt.Errorf("%d background jobs are already running, the most at once; end your turn and wait for a note that one ended, or stop one with background_job", n)
	}
	m.nextJob++
	j := &job{
		id: "j" + strconv.Itoa(m.nextJob), command: req.Command, lane: req.Lane, timeout: timeout,
		state: StateStarting, stopReq: make(chan string, 1), done: make(chan struct{}),
	}
	m.jobs = append(m.jobs, j) // the slot is taken while it starts
	m.mu.Unlock()

	fail := func(err error) (tools.JobStarted, error) {
		m.mu.Lock()
		m.dropLocked(j)
		m.mu.Unlock()
		close(j.done)
		m.saveRecord()
		return tools.JobStarted{}, err
	}
	f, path, err := req.OpenOutput(j.id)
	if err != nil {
		return fail(fmt.Errorf("the output file could not be made: %w", err))
	}
	m.mu.Lock()
	j.file, j.path = f, path
	m.mu.Unlock()
	// Recorded before the child exists: a nagent killed between the
	// start and the next write leaves a record that says so.
	m.saveRecord()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := req.Build(ctx)
	j.out = bounded.NewHeadTailFile(tools.OutputCap, tools.ShellSpoolCap, keepOpen{f}, path)
	cmd.Stdout, cmd.Stderr = j.out, j.out
	if err := cmd.Start(); err != nil {
		cancel()
		_ = f.Close()
		return fail(err)
	}
	j.cancel, j.release = cancel, req.Release
	j.startAwake = m.awake()
	pid := cmd.Process.Pid
	leader := proctree.Proc{PID: pid, PGID: pid}
	var seen []proctree.Proc
	if t, err := proctree.Snapshot(); err == nil {
		if p, ok := t[pid]; ok {
			leader = p
		}
		seen = proctree.Merge(nil, t.Descendants(pid), t)
	}
	m.mu.Lock()
	j.state, j.leader, j.seen = StateRunning, leader, seen
	m.mu.Unlock()
	m.saveRecord()
	m.observe(Event{Op: OpJobStarted, ID: j.id, By: ByModel, Lane: j.lane})
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()
	go m.runJob(j, cmd, waitErr)
	return tools.JobStarted{ID: j.id, Timeout: timeout}, nil
}

// runJob watches a job until it ends and then settles it.
func (m *Manager) runJob(j *job, cmd *exec.Cmd, waitErr <-chan error) {
	by, failed := m.watchJob(j, waitErr)
	// What remains in the group and every descendant the watch saw:
	// what the job left behind must not outlive its management.
	m.killTree(j)
	j.cancel()
	m.finish(j, cmd, by, failed)
}

// watchJob returns once the job's leader has been waited for: why it was
// stopped ("" when it ended by itself), and whether watching it failed.
// A panic stops the job and is reported as a failure (design §20.8.1).
func (m *Manager) watchJob(j *job, waitErr <-chan error) (by string, failed bool) {
	waited := false
	defer func() {
		if r := recover(); r != nil {
			by, failed = "", true
			m.killTree(j)
			j.cancel()
			if !waited {
				<-waitErr
			}
		}
	}()
	tick := time.NewTicker(m.opts.Watch)
	defer tick.Stop()
	stop := func(cause string) {
		by = cause
		m.killTree(j)
		j.cancel()
		<-waitErr
		waited = true
	}
	for !waited {
		select {
		case <-waitErr:
			waited = true
		case cause := <-j.stopReq:
			stop(cause)
		case <-tick.C:
			m.look(j)
			// Time awake, not the wall clock: the command does not run
			// while the machine sleeps either (design §20.8).
			if m.awake()-j.startAwake >= j.timeout {
				stop(ByTimeout)
			}
		}
	}
	return by, failed
}

// look records what is below the job's leader now (design §20.8): a
// process that leaves the group with setsid is still a descendant while
// its parent lives.
func (m *Manager) look(j *job) {
	if m.watchHook != nil {
		m.watchHook(j.id)
	}
	t, err := proctree.Snapshot()
	if err != nil {
		return
	}
	m.mu.Lock()
	j.seen = proctree.Merge(j.seen, t.Descendants(j.leader.PID), t)
	if len(j.seen) > maxSeen {
		j.seen = j.seen[:maxSeen]
	}
	m.mu.Unlock()
	m.saveRecord()
}

// killTree sends SIGKILL to the job's group and its recorded
// descendants, each only if its start time still matches.
func (m *Manager) killTree(j *job) {
	m.mu.Lock()
	procs := append([]proctree.Proc{j.leader}, j.seen...)
	m.mu.Unlock()
	proctree.Kill(procs, syscall.SIGKILL)
}

// finish settles an ended job: its state, the record, the event, and
// the notice its cause calls for.
func (m *Manager) finish(j *job, cmd *exec.Cmd, by string, failed bool) {
	j.out.Close()
	exit, sig := exitOf(cmd)
	ran := m.awake() - j.startAwake
	var state, op string
	switch {
	case failed:
		state, op = StateFailed, OpJobFailed
	case by == ByTimeout:
		state, op = StateTimedOut, OpJobTimedOut
	case by != "":
		state, op = StateStopped, OpJobStopped
	default:
		state, op = StateExited, OpJobEnded
	}
	m.mu.Lock()
	j.state, j.exit, j.signal, j.ran = state, exit, sig, ran
	if by != "" {
		j.stopBy = by
	}
	evicted := m.trimEndedLocked()
	origin := j.origin
	m.mu.Unlock()
	for _, e := range evicted {
		_ = e.file.Close()
	}
	j.release()
	m.saveRecord()
	m.observe(Event{Op: op, ID: j.id, By: by, Lane: j.lane, Exit: exit, Duration: ran, Origin: origin})
	if n, ok := m.jobNotice(j, by, failed); ok {
		m.deliver([]Notice{n})
	}
	close(j.done)
}

func exitOf(cmd *exec.Cmd) (*int, string) {
	ps := cmd.ProcessState
	if ps == nil {
		return nil, ""
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return nil, ws.Signal().String()
	}
	c := ps.ExitCode()
	return &c, ""
}

// jobNotice is what the model hears of an ended job (design §20.3,
// §20.9, §20.10): nothing for a stop it asked for itself or for a stop
// /clear or the session's end made; a notice that rides with the next
// turn for the operator's stop and the ceiling's; one that starts a turn
// otherwise.
func (m *Manager) jobNotice(j *job, by string, failed bool) (Notice, bool) {
	m.mu.Lock()
	info := m.infoLocked(j)
	m.mu.Unlock()
	name := "background job " + j.id
	if info.Origin != "" {
		name += " (started in the previous conversation)"
	}
	ran := FormatDuration(info.Ran)
	var text string
	starts := true
	switch {
	case failed:
		text = fmt.Sprintf("watching %s failed inside nagent, so it was stopped after %s.", name, ran)
	case by == ByTimeout:
		text = fmt.Sprintf("%s reached its time limit of %s and was stopped.", name, FormatDuration(j.timeout))
	case by == ByOperator:
		text = fmt.Sprintf("the operator stopped %s after %s.", name, ran)
		starts = false
	case by == ByCeiling:
		text = fmt.Sprintf("%s (%s lane) was stopped after %s: the read-only ceiling came into force.", name, j.lane, ran)
		starts = false
	case by != "":
		return Notice{}, false
	case info.Exit != nil:
		text = fmt.Sprintf("%s ended with exit status %d after %s.", name, *info.Exit, ran)
	default:
		text = fmt.Sprintf("%s was ended by signal %s after %s.", name, info.Signal, ran)
	}
	tail, total := m.tail(j, noticeTail)
	path := info.Path
	if info.Left {
		path += LeftBehind
	}
	text += " " + outputSentence(path, total, len(tail))
	return Notice{ID: j.id, Text: text, Detail: jobDetail(j.command, tail, total), StartsTurn: starts}, true
}

func outputSentence(path string, total int64, shown int) string {
	switch {
	case total == 0:
		return "It printed nothing."
	case int64(shown) == total:
		return fmt.Sprintf("Its output (%d bytes) is attached and saved in %s.", total, path)
	default:
		return fmt.Sprintf("The last %d of its %d bytes of output are attached; the output is saved in %s.", shown, total, path)
	}
}

func jobDetail(command string, tail []byte, total int64) string {
	var b strings.Builder
	b.WriteString("command: " + ShortCommand(command))
	if total > 0 {
		b.WriteString("\noutput:\n")
		b.Write(tail)
	}
	return b.String()
}

// ShortCommand is the start of a command for a list or a notice: control
// characters become spaces, and at most 80 characters are kept.
func ShortCommand(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) <= commandShown {
		return s
	}
	r := []rune(s)
	return string(r[:commandShown-1]) + "…"
}

// Jobs lists the session's jobs, running and ended, in the order they
// were started.
func (m *Manager) Jobs() []JobInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]JobInfo, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, m.infoLocked(j))
	}
	return out
}

func (m *Manager) infoLocked(j *job) JobInfo {
	ran := j.ran
	if j.state == StateRunning {
		ran = m.awake() - j.startAwake
	}
	return JobInfo{
		ID: j.id, Command: ShortCommand(j.command), Lane: j.lane, State: j.state, Ran: ran,
		Exit: j.exit, Signal: j.signal, Path: j.path, Left: j.left, Origin: j.origin,
	}
}

func (m *Manager) findLocked(id string) *job {
	for _, j := range m.jobs {
		if j.id == id {
			return j
		}
	}
	return nil
}

// JobOutput returns a job's output so far, up to n bytes from its end,
// and how much it has printed in all.
func (m *Manager) JobOutput(id string, n int) (JobInfo, []byte, int64, error) {
	m.mu.Lock()
	j := m.findLocked(id)
	if j == nil || j.out == nil {
		m.mu.Unlock()
		return JobInfo{}, nil, 0, fmt.Errorf("%w: %q", ErrUnknownID, id)
	}
	info := m.infoLocked(j)
	m.mu.Unlock()
	tail, total := m.tail(j, n)
	return info, tail, total, nil
}

// tail reads up to n bytes from the end of what the job printed: from
// the file while it holds the whole output, from the kept tail past the
// save cap.
func (m *Manager) tail(j *job, n int) ([]byte, int64) {
	if n <= 0 || j.out == nil {
		return nil, 0
	}
	v := j.out.View()
	if !v.Over {
		return runeStart(lastBytes(v.Head, n)), v.Total
	}
	if v.SaveErr == nil && v.Saved == v.Total {
		k := min(int64(n), v.Saved)
		buf := make([]byte, k)
		if got, err := j.file.ReadAt(buf, v.Saved-k); int64(got) == k || err == nil {
			return runeStart(buf[:got]), v.Total
		}
	}
	return runeStart(lastBytes(v.Tail, n)), v.Total
}

func lastBytes(b []byte, n int) []byte {
	if len(b) > n {
		return b[len(b)-n:]
	}
	return b
}

// runeStart drops the continuation bytes of a rune cut off at the start.
func runeStart(b []byte) []byte {
	for i := 0; i < utf8.UTFMax-1 && len(b) > 0 && !utf8.RuneStart(b[0]); i++ {
		b = b[1:]
	}
	return b
}

// ErrJobEnded is returned when stopping a job that is no longer running.
var ErrJobEnded = errors.New("the job has already ended")

// StopJob stops a running job and its whole process tree, and returns
// how it ended. It returns once the job has been settled.
func (m *Manager) StopJob(id, by string) (JobInfo, error) {
	m.mu.Lock()
	j := m.findLocked(id)
	if j == nil {
		m.mu.Unlock()
		return JobInfo{}, fmt.Errorf("%w: %q", ErrUnknownID, id)
	}
	if !m.requestStopLocked(j, by) {
		info := m.infoLocked(j)
		m.mu.Unlock()
		return info, fmt.Errorf("%w: %s is %s", ErrJobEnded, id, info.State)
	}
	m.mu.Unlock()
	<-j.done
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.infoLocked(j), nil
}

// StopLane stops every running job of a lane: the read-only ceiling
// stops the write lane's (design §20.8.1).
func (m *Manager) StopLane(lane, by string) int {
	m.mu.Lock()
	var stopping []*job
	for _, j := range m.jobs {
		if j.lane == lane && m.requestStopLocked(j, by) {
			stopping = append(stopping, j)
		}
	}
	m.mu.Unlock()
	for _, j := range stopping {
		<-j.done
	}
	return len(stopping)
}

// stopJobs stops every running job and waits for each to be settled.
func (m *Manager) stopJobs(by string) {
	m.mu.Lock()
	var stopping []*job
	for _, j := range m.jobs {
		if m.requestStopLocked(j, by) {
			stopping = append(stopping, j)
		}
	}
	m.mu.Unlock()
	for _, j := range stopping {
		<-j.done
	}
}

// requestStopLocked asks a running job to stop, once; it reports
// whether the job was running.
func (m *Manager) requestStopLocked(j *job, by string) bool {
	if j.state != StateRunning && j.state != StateStarting {
		return false
	}
	if j.stopBy == "" {
		j.stopBy = by
		j.stopReq <- by
	}
	return true
}

func (m *Manager) runningLocked() int {
	n := 0
	for _, j := range m.jobs {
		if j.state == StateRunning || j.state == StateStarting {
			n++
		}
	}
	return n
}

// trimEndedLocked drops the oldest ended jobs past MaxEndedJobs and
// returns them, for their files to be closed outside the lock.
func (m *Manager) trimEndedLocked() []*job {
	ended := len(m.jobs) - m.runningLocked()
	var out []*job
	kept := m.jobs[:0]
	for _, j := range m.jobs {
		if ended > MaxEndedJobs && j.state != StateRunning && j.state != StateStarting {
			ended--
			j.evicted = true
			out = append(out, j)
			continue
		}
		kept = append(kept, j)
	}
	m.jobs = kept
	return out
}

func (m *Manager) dropLocked(j *job) {
	for i, k := range m.jobs {
		if k == j {
			m.jobs = append(m.jobs[:i], m.jobs[i+1:]...)
			return
		}
	}
}

// RelocateOutputs moves every job's output file with move, for /clear
// answered "continue" (design §20.11): move gets a file's path and
// returns its new one. It returns, for each file, the text that replaces
// its old path in a notice already given: the new path, or the old one
// saying it was left behind.
func (m *Manager) RelocateOutputs(move func(path string) (string, error)) map[string]string {
	m.mu.Lock()
	var paths []string
	for _, j := range m.jobs {
		if j.path != "" {
			paths = append(paths, j.path)
		}
	}
	m.mu.Unlock()
	repl := map[string]string{}
	moved := map[string]string{}
	for _, p := range paths {
		if np, err := move(p); err == nil {
			repl[p], moved[p] = np, np
		} else {
			repl[p] = p + LeftBehind
		}
	}
	m.mu.Lock()
	for _, j := range m.jobs {
		if np, ok := moved[j.path]; ok {
			j.path = np
		} else if _, ok := repl[j.path]; ok {
			j.left = true
		}
	}
	m.mu.Unlock()
	return repl
}

// LeftBehind follows a path that /clear could not move.
const LeftBehind = " (in the previous conversation's work directory: it could not be moved)"

// Relocated replaces the paths /clear moved in a notice's text.
func (n Notice) Relocated(repl map[string]string) Notice {
	for old, nw := range repl {
		if !strings.Contains(n.Text, nw) {
			n.Text = strings.ReplaceAll(n.Text, old, nw)
		}
	}
	return n
}

// ForgetEnded drops the ended jobs from the list and closes their files:
// /clear began a conversation that is not carrying them (design §20.11).
// Their files stay where they are.
func (m *Manager) ForgetEnded() {
	m.mu.Lock()
	var files []*os.File
	kept := m.jobs[:0]
	for _, j := range m.jobs {
		if j.state == StateRunning || j.state == StateStarting {
			kept = append(kept, j)
			continue
		}
		j.evicted = true
		files = append(files, j.file)
	}
	m.jobs = kept
	m.mu.Unlock()
	for _, f := range files {
		_ = f.Close()
	}
}

// closeFiles closes every job's output file: the session has ended.
func (m *Manager) closeFiles() {
	m.mu.Lock()
	var files []*os.File
	for _, j := range m.jobs {
		if j.file != nil {
			files = append(files, j.file)
		}
	}
	m.mu.Unlock()
	for _, f := range files {
		_ = f.Close()
	}
}
