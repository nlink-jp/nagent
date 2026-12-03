package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/sandbox"
)

// Notification (design §16.4): what the worker stopped and what the
// operator may overturn, told to macOS's Notification Center and to a
// command the operator wrote. It only tells: it stops and starts
// nothing, and a failure to tell never stops the worker.

// The kinds of notice (Q16-4).
const (
	NotifyBreaker              = "breaker"
	NotifyBudget               = "budget"
	NotifyIntakeRejected       = "intake_rejected"
	NotifyEvaluatorUnavailable = "evaluator_unavailable"
	NotifyFailed               = "failed"
	// NotifyNeverStarts: a queued task's runbook can never start it
	// (design §17.9). Sent at once, once for each Key.
	NotifyNeverStarts = "never_starts"
)

const (
	notifyFile = "notify.json"
	// NotifyGather is how long the notices of a gathered kind are held
	// after the first went out (wall clock; design §16.4).
	NotifyGather = time.Hour
	// NotifyTimeout bounds one delivery; NotifyKillGrace is the wait
	// between SIGTERM and SIGKILL (J13).
	NotifyTimeout   = 10 * time.Second
	NotifyKillGrace = 2 * time.Second
	maxNotifyBytes  = 1 << 20
	maxHeld         = 1000
	// Unspecified stands for a value that is not in the closed
	// vocabulary a notice may carry (J12).
	Unspecified = "unspecified"
	// osascriptPath is the one interpreter a desktop notice starts.
	osascriptPath = "/usr/bin/osascript"
)

// desktopScript is constant: the title and text arrive as arguments and
// are never read as AppleScript.
var desktopScript = []string{"-e", "on run argv", "-e", "display notification (item 2 of argv) with title (item 1 of argv)", "-e", "end run"}

// Notice is one thing to tell, every field from a closed vocabulary or
// the runtime's own: never the ingested text, a title, an evaluator's
// reason or model output (design §16.4, J12).
type Notice struct {
	Kind    string    `json:"kind"`
	At      time.Time `json:"at"`
	ID      string    `json:"id,omitempty"`
	Runbook string    `json:"runbook,omitempty"`
	Reason  string    `json:"reason,omitempty"`
	// Budget is which of the day's limits a budget notice is about:
	// tokens, runs or intake; Day the day it was reached on.
	Budget string `json:"budget,omitempty"`
	Day    string `json:"day,omitempty"`
	// Count is 1, or how many notices one gathered.
	Count int `json:"count"`
	// Key is what a once-only notice is sent once for: for never_starts,
	// the runbook's fingerprint and the day's tokens (design §17.9).
	Key string `json:"key,omitempty"`
}

// NoticeText is a notice in the operator's words.
type NoticeText struct{ Title, Text, Next string }

// NotifyEvents records each delivery (design §16.7).
type NotifyEvents interface {
	NotifySent(kind, channel, outcome string, count int)
}

// notifyState is notify.json: what waits to go out, each gathered
// kind's window and what it holds, the day each budget notice went out,
// and how many could not be sent.
type notifyState struct {
	Pending    []Notice             `json:"pending,omitempty"`
	Windows    map[string]time.Time `json:"windows,omitempty"`
	Held       map[string][]Notice  `json:"held,omitempty"`
	BudgetSent map[string]string    `json:"budget_sent,omitempty"`
	// NeverSent is the Key each runbook's never_starts notice last went
	// out for.
	NeverSent map[string]string `json:"never_sent,omitempty"`
	NotSent   int               `json:"not_sent,omitempty"`
}

// Notifier gathers notices and delivers them one at a time, apart from
// the worker's tick.
type Notifier struct {
	Dir     string
	Desktop bool
	Command []string
	Text    func(Notice) NoticeText
	Lang    string
	Events  NotifyEvents
	// Run starts one delivery; nil is the real one (runDelivery).
	Run     func(ctx context.Context, argv []string, stdin []byte) error
	Timeout time.Duration
	Now     func() time.Time
	// Guarded is nagent's configuration directory, where a command
	// starts. Where the command itself lives is the operator's: it is
	// held to the level of hooks and MCP commands (design §17.2).
	Guarded string

	mu         sync.Mutex
	st         notifyState
	unreadable bool
	wake       chan struct{}
	cancel     context.CancelFunc
	done       chan struct{}
}

func (n *Notifier) now() time.Time {
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

// Load reads notify.json; an unreadable one starts empty, and is said.
func (n *Notifier) Load() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.st = notifyState{}
	raw, err := readNoFollow(filepath.Join(n.Dir, notifyFile), maxNotifyBytes)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil || json.Unmarshal(raw, &n.st) != nil:
		n.st, n.unreadable = notifyState{}, true
	}
}

func (n *Notifier) save() {
	raw, _ := json.Marshal(n.st)
	_ = writeAtomic(filepath.Join(n.Dir, notifyFile), raw, 0o600)
}

// Add takes one notice: a breaker and a budget go at once (a budget
// once a day for each limit); the others go at once when no window of
// their kind is open, and are held for the window's end otherwise.
func (n *Notifier) Add(x Notice) {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.now()
	if x.At.IsZero() {
		x.At = now.UTC()
	}
	if x.Count == 0 {
		x.Count = 1
	}
	switch x.Kind {
	case NotifyBreaker:
	case NotifyBudget:
		if n.st.BudgetSent == nil {
			n.st.BudgetSent = map[string]string{}
		}
		if n.st.BudgetSent[x.Budget] == x.Day {
			return
		}
		n.st.BudgetSent[x.Budget] = x.Day
	case NotifyNeverStarts:
		if n.st.NeverSent == nil {
			n.st.NeverSent = map[string]string{}
		}
		if n.st.NeverSent[x.Runbook] == x.Key {
			return
		}
		n.st.NeverSent[x.Runbook] = x.Key
	default:
		if n.st.Windows == nil {
			n.st.Windows = map[string]time.Time{}
		}
		if start, open := n.st.Windows[x.Kind]; open && now.Sub(start) < NotifyGather {
			if n.st.Held == nil {
				n.st.Held = map[string][]Notice{}
			}
			if len(n.st.Held[x.Kind]) < maxHeld {
				n.st.Held[x.Kind] = append(n.st.Held[x.Kind], x)
			}
			n.save()
			return
		}
		n.st.Windows[x.Kind] = now
	}
	n.queue(x)
}

// Flush sends what a window held once its hour is up, as one notice.
func (n *Notifier) Flush() {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.now()
	var kinds []string
	for k := range n.st.Windows {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	changed := false
	for _, k := range kinds {
		if now.Sub(n.st.Windows[k]) < NotifyGather {
			continue
		}
		held := n.st.Held[k]
		delete(n.st.Windows, k)
		delete(n.st.Held, k)
		changed = true
		if len(held) == 0 {
			continue
		}
		// The first held names the run; Count says how many more.
		sum := held[0]
		sum.At, sum.Count = now.UTC(), len(held)
		n.queue(sum)
	}
	if changed {
		n.save()
	}
}

// queue puts a notice to go out next. n.mu is held.
func (n *Notifier) queue(x Notice) {
	n.st.Pending = append(n.st.Pending, x)
	n.save()
	if n.wake != nil {
		select {
		case n.wake <- struct{}{}:
		default:
		}
	}
}

// Start runs the deliveries, one at a time, until Stop.
func (n *Notifier) Start() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.done != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	n.cancel, n.done, n.wake = cancel, make(chan struct{}), make(chan struct{}, 1)
	n.wake <- struct{}{} // what a restart left pending goes first
	go n.loop(ctx)
}

// Stop ends the deliveries, stopping one in flight with its process
// group; what was not sent stays in notify.json for the next start.
func (n *Notifier) Stop() {
	n.mu.Lock()
	cancel, done := n.cancel, n.done
	n.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}

func (n *Notifier) loop(ctx context.Context) {
	defer close(n.done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.wake:
		}
		for ctx.Err() == nil {
			n.mu.Lock()
			if len(n.st.Pending) == 0 {
				n.mu.Unlock()
				break
			}
			x := n.st.Pending[0]
			n.mu.Unlock()
			n.deliver(ctx, x)
			if ctx.Err() != nil {
				// Stopped mid-delivery: it stays pending.
				return
			}
			n.mu.Lock()
			if len(n.st.Pending) > 0 {
				n.st.Pending = n.st.Pending[1:]
			}
			n.save()
			n.mu.Unlock()
		}
	}
}

// deliver tells one notice to each destination.
func (n *Notifier) deliver(ctx context.Context, x Notice) {
	t := NoticeText{Title: "nagent", Text: x.Kind, Next: ""}
	if n.Text != nil {
		t = n.Text(x)
	}
	run := n.Run
	if run == nil {
		run = n.runDelivery
	}
	if n.Desktop {
		body := t.Text
		if t.Next != "" {
			body += "\n" + t.Next
		}
		argv := append(append([]string{osascriptPath}, desktopScript...), t.Title, body)
		n.outcome(ctx, x, "desktop", run(ctx, argv, nil))
	}
	if len(n.Command) > 0 {
		stdin, _ := json.Marshal(map[string]any{
			"version": 1, "kind": x.Kind, "at": x.At.Format(time.RFC3339), "lang": n.Lang,
			"text": t.Text, "next": t.Next, "id": x.ID, "runbook": x.Runbook, "reason": x.Reason, "count": x.Count,
		})
		n.outcome(ctx, x, "command", run(ctx, n.Command, stdin))
	}
}

var (
	errTimeout = errors.New("the notification timed out")
)

func (n *Notifier) outcome(ctx context.Context, x Notice, channel string, err error) {
	if ctx.Err() != nil {
		return
	}
	outcome := "sent"
	switch {
	case errors.Is(err, errTimeout):
		outcome = "timeout"
	case err != nil:
		outcome = "failed"
	}
	if outcome != "sent" {
		n.mu.Lock()
		n.st.NotSent++
		n.mu.Unlock()
	}
	if n.Events != nil {
		n.Events.NotifySent(x.Kind, channel, outcome, x.Count)
	}
}

// runDelivery starts argv in a process group of its own, with stdin,
// its output dropped, and stops the group when the time is up or ctx
// ends (J13).
func (n *Notifier) runDelivery(ctx context.Context, argv []string, stdin []byte) error {
	timeout := n.Timeout
	if timeout <= 0 {
		timeout = NotifyTimeout
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	// The configuration directory, where the command starts (design
	// §17.2).
	cmd.Dir = n.Dir
	if n.Guarded != "" {
		cmd.Dir = n.Guarded
	}
	// The worker's environment, less the runtime's own names: the
	// operator's script is a child like any other (gem-agent ADR-0087 §2).
	cmd.Env = sandbox.ChildEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stop := func() error {
		pgid := cmd.Process.Pid
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(NotifyKillGrace):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			<-done
		}
		return errTimeout
	}
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		return stop()
	case <-ctx.Done():
		return stop()
	}
}

// KeepNeverSent forgets the never_starts notice of each runbook not in
// never, the runbooks that never start now: one set right and then
// wrong again is told again, and a runbook gone leaves no record
// (design §17.9).
func (n *Notifier) KeepNeverSent(never map[string]bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	changed := false
	for name := range n.st.NeverSent {
		if !never[name] {
			delete(n.st.NeverSent, name)
			changed = true
		}
	}
	if changed {
		n.save()
	}
}

// Notes is what the heartbeat says of the notifier.
func (n *Notifier) Notes() []string {
	var out []string
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.unreadable {
		out = append(out, "the notifications' record ("+notifyFile+") could not be read and was started afresh")
	}
	if n.st.NotSent > 0 {
		out = append(out, fmt.Sprintf("%d notification(s) could not be sent", n.st.NotSent))
	}
	held := 0
	for _, h := range n.st.Held {
		held += len(h)
	}
	if held > 0 {
		out = append(out, fmt.Sprintf("%d notification(s) are held to go out together", held))
	}
	return out
}

// The vocabulary a notice's reason is closed in (J12): the ends of a run
// and the ledger's reasons a notice names.
var noticeReasons = func() map[string]bool {
	m := map[string]bool{"denied": true, ledger.ReasonIntakeRejected: true, ledger.ReasonEvaluatorUnavailable: true}
	for k := range breakerCounts {
		m[k] = true
	}
	for k := range breakerIgnores {
		m[k] = true
	}
	return m
}()

var exitReason = regexp.MustCompile(`^exit_[0-9]{1,3}$`)

// noticeReason closes a reason in the vocabulary.
func noticeReason(r string) string {
	if r == "" || noticeReasons[r] || exitReason.MatchString(r) {
		return r
	}
	return Unspecified
}

// notify hands a notice to the notifier, closed in its vocabulary: a
// reason it does not know, a runbook the set does not have and an id
// not shaped as one are not carried (J12).
func (d *RunbookDispatcher) notify(x Notice) {
	if d.Notifier == nil {
		return
	}
	x.Reason = noticeReason(x.Reason)
	if x.Runbook != "" {
		if d.set == nil {
			x.Runbook = Unspecified
		} else if _, ok := d.set.Find(x.Runbook); !ok {
			x.Runbook = Unspecified
		}
	}
	if x.ID != "" && !ledger.ValidID(x.ID) {
		x.ID = ""
	}
	d.Notifier.Add(x)
}

// notifyEnd tells of an entry that ended failed with its tries used
// up, or rejected at intake (Q16-4).
func (d *RunbookDispatcher) notifyEnd(ne ledger.Entry) {
	switch {
	case ne.State == ledger.Failed && ne.Terminal():
		d.notify(Notice{Kind: NotifyFailed, ID: ne.ID, Runbook: ne.Runbook, Reason: ne.LastReason})
	case ne.State == ledger.Rejected && ne.LastReason == ledger.ReasonIntakeRejected:
		d.notify(Notice{Kind: NotifyIntakeRejected, ID: ne.ID, Runbook: ne.Runbook, Reason: ne.LastReason})
	case ne.State == ledger.Rejected && ne.LastReason == ledger.ReasonEvaluatorUnavailable:
		d.notify(Notice{Kind: NotifyEvaluatorUnavailable, ID: ne.ID, Runbook: ne.Runbook, Reason: ne.LastReason})
	}
}

// Test shows one test notification in Notification Center, now, so the
// operator can allow Script Editor's notifications there and then
// (design §16.4, J21). It says nothing of whether a banner showed:
// osascript cannot tell.
func (n *Notifier) Test(ctx context.Context, text NoticeText) error {
	run := n.Run
	if run == nil {
		run = n.runDelivery
	}
	return run(ctx, append(append([]string{osascriptPath}, desktopScript...), text.Title, text.Text), nil)
}
