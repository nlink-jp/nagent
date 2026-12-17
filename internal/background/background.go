// Package background holds what runs behind the conversation — alarms
// and background jobs — and tells the front end when something
// happens to them (design §20, RFP addendum E). It knows nothing of the
// model or the conversation: when a notice reaches the model is the
// TUI's decision (design §20.4), and what the notice says is fixed
// here, from values the runtime chose.
//
// Times are wall-clock times compared with the monotonic reading
// stripped (Round(0)): Go's monotonic clock stops while the machine
// sleeps (ADR-0002 S1), so a timer would fire late by the length of
// every sleep. A one-second tick compares the wall clock with each
// alarm's time instead, and runs only while something is held.
package background

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Fixed bounds (design §20.7, §20.14): no setting changes them.
const (
	MinAlarm     = 10 * time.Second
	MaxAlarm     = 24 * time.Hour
	MaxMemoRunes = 200
	// DefaultTick is how often the wall clock is compared with what is
	// due. An alarm fires at most about one tick late.
	DefaultTick = time.Second
	// lateWorth is the lateness a notice mentions: a tick's worth is
	// ordinary, a sleep's worth is news. The record keeps it either way.
	lateWorth = 5 * time.Second
)

// DefaultMaxAlarms is how many alarms may be set at once when Options
// gives no number (design §20.7): the default of [background].max_alarms.
const DefaultMaxAlarms = 32

// NoticePrefix opens every runtime notice in the conversation, the same
// words the late return of an abandoned call uses (gem-agent ADR-0065
// §2): to the model, a note from the runtime looks the same wherever it
// comes from.
const NoticePrefix = "note from nagent: "

// NoticeKind is the attachment kind a notice's outside text travels in
// (design §20.3): wrapped as data at send time like every attachment.
const NoticeKind = "notice"

// Operations recorded for each event (design §20.15).
const (
	OpAlarmSet       = "alarm_set"
	OpAlarmFired     = "alarm_fired"
	OpAlarmCancelled = "alarm_cancelled"
)

// Who caused an event (design §20.15).
const (
	ByModel      = "model"
	ByOperator   = "operator"
	BySessionEnd = "session_end"
	ByClear      = "clear"
)

// Event is the metadata of one thing that happened, for the transcript
// and telemetry. It never carries the memo or a command's text
// (design §20.15): those are in the tool call's own record already.
type Event struct {
	Op       string
	ID       string
	By       string
	Late     time.Duration // alarm_fired: how long after its time it fired
	Origin   string        // the session that set it, when it was an earlier one
	Lane     string        // a job's lane
	Exit     *int          // an ended job's exit status
	Duration time.Duration // how long an ended job ran
}

// Alarm reports whether the event is an alarm's rather than a job's.
func (e Event) Alarm() bool {
	return e.Op == OpAlarmSet || e.Op == OpAlarmFired || e.Op == OpAlarmCancelled
}

// Notice is one thing for the model to hear. Text is the runtime's own
// sentence — ids, counts, durations, fixed words — and never anything
// from outside; Detail is the outside text (a memo the model wrote), and
// travels in an attachment wrapped as data (design §20.3). ID is the
// attachment's reference, a value the runtime chose.
type Notice struct {
	ID     string
	Text   string
	Detail string
	// StartsTurn is false for a notice that only rides along with the
	// next turn: the operator's own cancellation (design §20.10).
	StartsTurn bool
}

// Line is the notice as the conversation's message carries it.
func (n Notice) Line() string { return NoticePrefix + n.Text }

// previousConversation opens the text of a notice held across /clear.
const previousConversation = "in the previous conversation, "

// FromPrevious is the notice carried into a new conversation by /clear
// answered "continue" (design §20.11): the new conversation's model has
// never heard of what it names.
func (n Notice) FromPrevious() Notice {
	if !strings.HasPrefix(n.Text, previousConversation) {
		n.Text = previousConversation + n.Text
	}
	return n
}

// AlarmInfo describes an alarm that has not fired.
type AlarmInfo struct {
	ID        string
	Memo      string
	Remaining time.Duration
	Origin    string
}

// Options configures a Manager. Every field may be left zero.
type Options struct {
	// Now reads the wall clock; time.Now when nil.
	Now func() time.Time
	// Tick is the comparison interval; DefaultTick when zero.
	Tick time.Duration
	// Deliver receives what happened in one tick — or in one operator
	// action — as a single batch (RFP addendum E.2: notices arriving
	// together become one turn). It is called without the Manager's
	// lock held.
	Deliver func([]Notice)
	// Observe receives every event, for records and telemetry. It is
	// called without the Manager's lock held.
	Observe func(Event)
	// MaxAlarms is how many alarms may be set at once; DefaultMaxAlarms
	// when zero.
	MaxAlarms int
	// MaxJobs is how many jobs may run at once; DefaultMaxJobs when
	// zero (a session offering none never calls StartJob).
	MaxJobs int
	// JobTimeout is a job's time limit in time awake; DefaultJobTimeout
	// when zero.
	JobTimeout time.Duration
	// Watch is how often a job is looked at; DefaultWatch when zero.
	Watch time.Duration
	// Awake reads time awake: a clock that does not advance while the
	// machine sleeps. Go's monotonic clock since New when nil.
	Awake func() time.Duration
	// RecordDir is where the record of running jobs is kept for the
	// startup sweep (design §20.12); none is kept when empty.
	RecordDir string
}

type alarm struct {
	id     string
	memo   string
	set    time.Time
	at     time.Time
	origin string
}

// Manager holds a session process's alarms and background jobs.
type Manager struct {
	opts Options
	rec  *recorder

	mu      sync.Mutex
	next    int
	alarms  []*alarm
	nextJob int
	jobs    []*job // started order, running and ended
	running bool
	stop    chan struct{}
	done    chan struct{}
	closed  bool

	// watchHook, when set (tests), runs at each look at a job.
	watchHook func(id string)
}

// New returns a Manager. It starts no goroutine until something is held.
func New(opts Options) *Manager {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Tick <= 0 {
		opts.Tick = DefaultTick
	}
	if opts.MaxAlarms <= 0 {
		opts.MaxAlarms = DefaultMaxAlarms
	}
	if opts.MaxJobs <= 0 {
		opts.MaxJobs = DefaultMaxJobs
	}
	if opts.JobTimeout <= 0 {
		opts.JobTimeout = DefaultJobTimeout
	}
	if opts.Watch <= 0 {
		opts.Watch = DefaultWatch
	}
	if opts.Awake == nil {
		// time.Since reads the monotonic clock, which on darwin stops
		// while the machine sleeps (ADR-0002 S1): here that is the point.
		base := time.Now()
		opts.Awake = func() time.Duration { return time.Since(base) }
	}
	return &Manager{opts: opts, rec: newRecorder(opts.RecordDir)}
}

func (m *Manager) awake() time.Duration { return m.opts.Awake() }

// now reads the wall clock without its monotonic reading: comparing two
// time.Now values uses the monotonic clock, which stops during sleep
// (the worker scheduler does the same, internal/worker/scheduler.go).
func (m *Manager) now() time.Time { return m.opts.Now().Round(0) }

// ErrClosed is returned once the session has ended.
var ErrClosed = errors.New("the session is ending; nothing new can be started")

// SetAlarm adds an alarm that fires after d with memo as its detail.
func (m *Manager) SetAlarm(d time.Duration, memo string) (AlarmInfo, error) {
	if d < MinAlarm || d > MaxAlarm {
		return AlarmInfo{}, fmt.Errorf("after_sec must be between %d and %d", int(MinAlarm/time.Second), int(MaxAlarm/time.Second))
	}
	memo = strings.TrimSpace(memo)
	if utf8.RuneCountInString(memo) > MaxMemoRunes {
		return AlarmInfo{}, fmt.Errorf("memo is longer than %d characters", MaxMemoRunes)
	}
	now := m.now()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return AlarmInfo{}, ErrClosed
	}
	if len(m.alarms) >= m.opts.MaxAlarms {
		m.mu.Unlock()
		return AlarmInfo{}, fmt.Errorf("%d alarms are already set, the most at once; list them, and cancel one that is no longer needed", m.opts.MaxAlarms)
	}
	m.next++
	a := &alarm{id: "a" + strconv.Itoa(m.next), memo: memo, set: now, at: now.Add(d)}
	m.alarms = append(m.alarms, a)
	m.startLocked()
	m.mu.Unlock()
	m.observe(Event{Op: OpAlarmSet, ID: a.id, By: ByModel})
	return AlarmInfo{ID: a.id, Memo: memo, Remaining: d}, nil
}

// Alarms lists the alarms that have not fired, in the order they were set.
func (m *Manager) Alarms() []AlarmInfo {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]AlarmInfo, 0, len(m.alarms))
	for _, a := range m.alarms {
		rem := max(a.at.Sub(now), 0)
		out = append(out, AlarmInfo{ID: a.id, Memo: a.memo, Remaining: rem, Origin: a.origin})
	}
	return out
}

// Counts reports how many alarms are set and how many jobs are running
// (the footer, design §20.10).
func (m *Manager) Counts() (alarms, jobs int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.alarms), m.runningLocked()
}

// Busy reports whether anything is held: an alarm or a job.
func (m *Manager) Busy() bool {
	a, j := m.Counts()
	return a+j > 0
}

// ErrUnknownID is returned for an id no held item has.
var ErrUnknownID = errors.New("no such alarm or job in this session")

// CancelAlarm removes an alarm. A cancellation by the model is not told
// back to it — the tool result says so; one by the operator becomes a
// notice that rides with the next turn without starting one
// (design §20.10).
func (m *Manager) CancelAlarm(id, by string) error {
	m.mu.Lock()
	a := m.removeLocked(id)
	m.mu.Unlock()
	if a == nil {
		return fmt.Errorf("%w: %q", ErrUnknownID, id)
	}
	m.observe(Event{Op: OpAlarmCancelled, ID: a.id, By: by, Origin: a.origin})
	if by == ByOperator {
		m.deliver([]Notice{{
			ID:     a.id,
			Text:   fmt.Sprintf("the operator cancelled alarm %s%s; it will not fire.", a.id, originClause(a.origin)),
			Detail: memoDetail(a.memo),
		}})
	}
	return nil
}

// MarkPrevious marks every held item as begun in an earlier
// conversation, origin being that conversation's session id: /clear
// answered "continue" (design §20.11).
func (m *Manager) MarkPrevious(origin string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.alarms {
		if a.origin == "" {
			a.origin = origin
		}
	}
	for _, j := range m.jobs {
		if j.origin == "" {
			j.origin = origin
		}
	}
}

// StopAll cancels every alarm and stops every job, telling no one but
// the record: the session is ending, or /clear was answered "stop"
// (design §20.11, §20.12). It returns once every job is settled.
func (m *Manager) StopAll(by string) {
	m.mu.Lock()
	held := m.alarms
	m.alarms = nil
	m.mu.Unlock()
	for _, a := range held {
		m.observe(Event{Op: OpAlarmCancelled, ID: a.id, By: by, Origin: a.origin})
	}
	m.stopJobs(by)
}

// Close ends the Manager for the session's end: nothing new can be set
// or started, everything held is stopped, the job files are closed, the
// record is removed, and the tick goroutine is gone when it returns.
// Calling it again does nothing more.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.StopAll(BySessionEnd)
	m.closeFiles()
	m.rec.remove()
	m.mu.Lock()
	stop, done := m.stop, m.done
	running := m.running
	m.running = false
	m.mu.Unlock()
	if running {
		close(stop)
		<-done
	}
}

// Tick fires every alarm due at now, delivers them as one batch, and
// reports whether anything is still held. The tick goroutine calls it
// every Tick; tests call it with the time they choose.
func (m *Manager) Tick(now time.Time) bool {
	now = now.Round(0)
	m.mu.Lock()
	var due []*alarm
	kept := m.alarms[:0]
	for _, a := range m.alarms {
		if !now.Before(a.at) {
			due = append(due, a)
		} else {
			kept = append(kept, a)
		}
	}
	m.alarms = kept
	more := len(m.alarms) > 0
	m.mu.Unlock()
	if len(due) == 0 {
		return more
	}
	sort.SliceStable(due, func(i, j int) bool { return due[i].at.Before(due[j].at) })
	notices := make([]Notice, 0, len(due))
	for _, a := range due {
		late := now.Sub(a.at)
		m.observe(Event{Op: OpAlarmFired, ID: a.id, By: ByModel, Late: late, Origin: a.origin})
		notices = append(notices, Notice{
			ID:         a.id,
			Text:       firedText(a, now, late),
			Detail:     memoDetail(a.memo),
			StartsTurn: true,
		})
	}
	m.deliver(notices)
	return more
}

func firedText(a *alarm, now time.Time, late time.Duration) string {
	var b strings.Builder
	fmt.Fprintf(&b, "alarm %s fired", a.id)
	if late >= lateWorth {
		fmt.Fprintf(&b, " %s late", FormatDuration(late))
	}
	fmt.Fprintf(&b, " (set %s ago%s).", FormatDuration(now.Sub(a.set)), originClause(a.origin))
	if a.memo != "" {
		b.WriteString(" Its memo is attached.")
	}
	return b.String()
}

func originClause(origin string) string {
	if origin == "" {
		return ""
	}
	return ", started in the previous conversation"
}

func memoDetail(memo string) string {
	if memo == "" {
		return ""
	}
	return "memo: " + memo
}

// FormatDuration writes d to the second: 45s, 5m0s, 1h12m0s.
func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return d.Round(time.Second).String()
}

func (m *Manager) removeLocked(id string) *alarm {
	for i, a := range m.alarms {
		if a.id == id {
			m.alarms = append(m.alarms[:i], m.alarms[i+1:]...)
			return a
		}
	}
	return nil
}

// startLocked starts the tick goroutine if it is not running.
func (m *Manager) startLocked() {
	if m.running {
		return
	}
	m.running = true
	m.stop = make(chan struct{})
	m.done = make(chan struct{})
	go m.loop(m.stop, m.done)
}

func (m *Manager) loop(stop, done chan struct{}) {
	defer close(done)
	t := time.NewTicker(m.opts.Tick)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			m.Tick(m.opts.Now())
			m.mu.Lock()
			if len(m.alarms) == 0 && !m.closed {
				// Nothing held: the goroutine ends, and the next
				// SetAlarm starts another.
				m.running = false
				m.mu.Unlock()
				return
			}
			m.mu.Unlock()
		}
	}
}

func (m *Manager) observe(e Event) {
	if m.opts.Observe != nil {
		m.opts.Observe(e)
	}
}

func (m *Manager) deliver(n []Notice) {
	if m.opts.Deliver != nil && len(n) > 0 {
		m.opts.Deliver(n)
	}
}
