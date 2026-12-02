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
	"slices"
	"sort"
	"strings"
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
	NotSent    int                  `json:"not_sent,omitempty"`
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
	// UID is whose a command must be (os.Getuid() when 0 and unset).
	UID int
	// Guarded is nagent's configuration directory: the one place a
	// command the operator wrote may live (design §16.4, J2).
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
		if err := n.checkCommand(); err != nil {
			n.outcome(ctx, x, "command", errRefused)
			return
		}
		stdin, _ := json.Marshal(map[string]any{
			"version": 1, "kind": x.Kind, "at": x.At.Format(time.RFC3339), "lang": n.Lang,
			"text": t.Text, "next": t.Next, "id": x.ID, "runbook": x.Runbook, "reason": x.Reason, "count": x.Count,
		})
		n.outcome(ctx, x, "command", run(ctx, n.Command, stdin))
	}
}

var (
	errRefused = errors.New("the notification command's placement was refused")
	errTimeout = errors.New("the notification timed out")
)

func (n *Notifier) outcome(ctx context.Context, x Notice, channel string, err error) {
	if ctx.Err() != nil {
		return
	}
	outcome := "sent"
	switch {
	case errors.Is(err, errRefused):
		outcome = "refused"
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
	// The guarded directory, where a relative argument was judged (J2).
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

// checkCommand checks where the command and the files it names live
// (design §16.4, J2).
func (n *Notifier) checkCommand() error {
	uid := n.UID
	if uid == 0 {
		uid = os.Getuid()
	}
	return CheckNotifyCommand(n.Command, uid, n.Guarded)
}

// CheckNotifyCommand is the placement check of a notification command
// (design §16.4, J2). The worker runs it outside the sandbox with the
// operator's rights, at a time an attacker can choose, so what it runs
// must be where no model can write: the program, and every argument that
// names a file or directory by an absolute path, lies inside guarded —
// nagent's configuration directory, whose writes every session refuses
// (§12.7) — and is uid's and writable by no one else all the way up to
// it; or it is a system file uid cannot write at all, root's and
// writable by no one else up to "/". Anything else is refused: the
// places a model may write cannot be listed (a session may run in any
// directory), so they are not.
func CheckNotifyCommand(argv []string, uid int, guarded string) error {
	if len(argv) == 0 || argv[0] == "" {
		return errors.New("the command is empty")
	}
	if !filepath.IsAbs(argv[0]) {
		return fmt.Errorf("%s is not an absolute path", argv[0])
	}
	for i, a := range argv {
		if i == 0 || filepath.IsAbs(a) {
			// A path is judged step by step up its spelling, so that
			// spelling must be the one the kernel walks: no "..", no
			// "." and no doubled slash (J2).
			if filepath.Clean(a) != a {
				return fmt.Errorf("%s is not a clean path; write it without \"..\", \".\" or a doubled slash", a)
			}
		} else if slices.Contains(strings.Split(a, "/"), "..") {
			return fmt.Errorf("%s climbs out with \"..\"", a)
		}
		p := a
		if !filepath.IsAbs(p) {
			// A relative argument names what is in the directory the
			// command starts in: the guarded one.
			if guarded == "" || a == "" {
				continue
			}
			p = filepath.Join(guarded, a)
		}
		st, err := os.Lstat(p)
		if i > 0 && errors.Is(err, os.ErrNotExist) {
			if !filepath.IsAbs(a) {
				continue
			}
			// It may be made later: where it would be made is judged,
			// by its nearest directory that is there (J2).
			if err := placedDir(nearestExisting(p), uid, guarded); err != nil {
				return fmt.Errorf("%s does not exist, and %w", a, err)
			}
			continue
		}
		if err != nil {
			return err
		}
		switch {
		case st.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%s is a link; name what it points to", a)
		case i == 0 && !st.Mode().IsRegular():
			return fmt.Errorf("%s is not a regular file", a)
		}
		if err := placed(p, uid, guarded); err != nil {
			return err
		}
	}
	return nil
}

// nearestExisting is p's nearest ancestor that exists.
func nearestExisting(p string) string {
	for {
		if _, err := os.Lstat(p); err == nil || p == filepath.Dir(p) {
			return p
		}
		p = filepath.Dir(p)
	}
}

// placed says whether path is inside guarded and uid's, or a system
// file uid cannot write.
func placed(path string, uid int, guarded string) error {
	if insideGuarded(path, uid, guarded) {
		// A second name elsewhere — a hard link from a project — would
		// let whoever can write there change what runs (pre-release pass
		// 1, K3). A system file is root's and cannot be changed, whatever
		// its names.
		st, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			// What a program finds inside a directory — files with other
			// names, links out — is not judged here: name its files one by
			// one (a commit security review of 80fb654).
			return fmt.Errorf("%s is a directory inside %s; name the files the command uses one by one", path, guarded)
		}
		if sys, ok := st.Sys().(*syscall.Stat_t); !ok || sys.Nlink != 1 {
			return fmt.Errorf("%s has another name elsewhere (a hard link); keep one copy in %s", path, guarded)
		}
		return nil
	}
	if systemFile(path) {
		// A system directory may hold what uid can write (a home, a
		// package manager's tree): its files are named one by one too
		// (pre-release pass 2, L3).
		if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("%s is a directory or not a regular file; name the files the command uses one by one", path)
		}
		return nil
	}
	if guarded == "" {
		return fmt.Errorf("%s is not a system file, and nagent's configuration directory is not known", path)
	}
	return fmt.Errorf("%s is neither inside %s (yours, and writable by no one else) nor a system file you cannot write", path, guarded)
}

// placedDir is where a path not made yet would be made: inside guarded
// and uid's, or in a system directory uid cannot write.
func placedDir(dir string, uid int, guarded string) error {
	if insideGuarded(dir, uid, guarded) || systemFile(dir) {
		return nil
	}
	return fmt.Errorf("%s is neither inside %s (yours, and writable by no one else) nor a system directory you cannot write", dir, guarded)
}

// insideGuarded walks from path up to guarded: every step uid's and
// writable by no one else, and guarded reached — judged by what each
// step is (device and inode), not by its spelling: the disk does not
// tell case apart, and a link may name a directory another way.
func insideGuarded(path string, uid int, guarded string) bool {
	g, ok := statID(guarded)
	if !ok {
		return false
	}
	for p := path; ; p = filepath.Dir(p) {
		id, sys, perm, ok := stepOf(p)
		if !ok || int(sys) != uid || perm&0o022 != 0 {
			return false
		}
		if id == g {
			return true
		}
		if p == filepath.Dir(p) {
			return false
		}
	}
}

// systemFile says whether path and every directory above it are root's
// and writable by no one else: a file uid cannot change.
func systemFile(path string) bool {
	for p := path; ; p = filepath.Dir(p) {
		_, owner, perm, ok := stepOf(p)
		if !ok || owner != 0 || perm&0o022 != 0 {
			return false
		}
		if p == filepath.Dir(p) {
			return true
		}
	}
}

// stepOf is what p is, its owner and its permission bits; a link at
// any step is not a step (J2): what a check follows a link to, a writer
// of the link's directory can point elsewhere after the check.
func stepOf(p string) (fileID, uint32, os.FileMode, bool) {
	st, err := os.Lstat(p)
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return fileID{}, 0, 0, false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, 0, 0, false
	}
	return fileID{sys.Dev, sys.Ino}, sys.Uid, st.Mode().Perm(), true
}

type fileID struct {
	dev int32
	ino uint64
}

func statID(p string) (fileID, bool) {
	if p == "" {
		return fileID{}, false
	}
	st, err := os.Stat(p)
	if err != nil {
		return fileID{}, false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{sys.Dev, sys.Ino}, true
}

// Notes is what the heartbeat says of the notifier.
func (n *Notifier) Notes() []string {
	var out []string
	if len(n.Command) > 0 {
		if err := n.checkCommand(); err != nil {
			out = append(out, "the notification command is not used: "+err.Error())
		}
	}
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

// CommandProblem says why the notification command would not be used,
// nil when it would (or there is none).
func (n *Notifier) CommandProblem() error {
	if len(n.Command) == 0 {
		return nil
	}
	return n.checkCommand()
}
