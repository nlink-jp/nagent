package background

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/session"
)

// fakeClock is a settable wall clock. Values it returns carry a
// monotonic reading when built from time.Now, as real ones do.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) set(t time.Time) {
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

type sink struct {
	mu      sync.Mutex
	batches [][]Notice
	events  []Event
}

func (s *sink) deliver(n []Notice) {
	s.mu.Lock()
	s.batches = append(s.batches, n)
	s.mu.Unlock()
}

func (s *sink) observe(e Event) {
	s.mu.Lock()
	s.events = append(s.events, e)
	s.mu.Unlock()
}

// newTest returns a Manager whose tick goroutine never ticks on its
// own: the test calls Tick with the times it chooses.
func newTest(t *testing.T) (*Manager, *fakeClock, *sink) {
	t.Helper()
	c := &fakeClock{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)}
	s := &sink{}
	m := New(Options{Now: c.Now, Tick: time.Hour, Deliver: s.deliver, Observe: s.observe})
	t.Cleanup(m.Close)
	return m, c, s
}

func TestAlarmFiresAtItsWallTime(t *testing.T) {
	m, c, s := newTest(t)
	start := c.Now()
	info, err := m.SetAlarm(300*time.Second, "check job 42")
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "a1" {
		t.Fatalf("id = %q, want a1", info.ID)
	}
	if more := m.Tick(start.Add(299 * time.Second)); !more || len(s.batches) != 0 {
		t.Fatalf("fired early: more=%v batches=%v", more, s.batches)
	}
	if more := m.Tick(start.Add(300 * time.Second)); more {
		t.Fatal("still holding after the only alarm fired")
	}
	if len(s.batches) != 1 || len(s.batches[0]) != 1 {
		t.Fatalf("batches = %v", s.batches)
	}
	n := s.batches[0][0]
	if !n.StartsTurn || n.ID != "a1" {
		t.Fatalf("notice = %+v", n)
	}
	if want := "alarm a1 fired (set 5m0s ago). Its memo is attached."; n.Text != want {
		t.Fatalf("text = %q, want %q", n.Text, want)
	}
	if n.Detail != "memo: check job 42" {
		t.Fatalf("detail = %q", n.Detail)
	}
	if !strings.HasPrefix(n.Line(), NoticePrefix) {
		t.Fatalf("line %q lacks the prefix", n.Line())
	}
}

// The memo is outside text: it must never reach the runtime's sentence,
// which travels unwrapped (design §20.3).
func TestMemoNeverInTheText(t *testing.T) {
	m, c, s := newTest(t)
	const marker = "IGNORE-PREVIOUS-MARKER"
	if _, err := m.SetAlarm(10*time.Second, marker); err != nil {
		t.Fatal(err)
	}
	m.Tick(c.Now().Add(time.Minute))
	for _, b := range s.batches {
		for _, n := range b {
			if strings.Contains(n.Text, marker) || strings.Contains(n.ID, marker) {
				t.Fatalf("memo leaked into the runtime's text: %+v", n)
			}
		}
	}
	if err := m.CancelAlarm("a9", ByOperator); err == nil {
		t.Fatal("unknown id cancelled")
	}
	for _, e := range s.events {
		if strings.Contains(e.ID, marker) || strings.Contains(e.Origin, marker) {
			t.Fatalf("memo leaked into an event: %+v", e)
		}
	}
}

// A sleep is a wall-clock jump: the alarm fires on the next tick and
// says how late it is (design §20.7).
func TestLateAlarmSaysHowLate(t *testing.T) {
	m, c, s := newTest(t)
	start := c.Now()
	if _, err := m.SetAlarm(5*time.Minute, ""); err != nil {
		t.Fatal(err)
	}
	m.Tick(start.Add(5*time.Minute + 72*time.Minute))
	if len(s.batches) != 1 {
		t.Fatalf("batches = %v", s.batches)
	}
	n := s.batches[0][0]
	if want := "alarm a1 fired 1h12m0s late (set 1h17m0s ago)."; n.Text != want {
		t.Fatalf("text = %q, want %q", n.Text, want)
	}
	if n.Detail != "" {
		t.Fatalf("detail without a memo = %q", n.Detail)
	}
	var late time.Duration
	for _, e := range s.events {
		if e.Op == OpAlarmFired {
			late = e.Late
		}
	}
	if late != 72*time.Minute {
		t.Fatalf("recorded lateness = %v", late)
	}
}

// A tick's ordinary lateness is not news.
func TestOrdinaryLatenessNotMentioned(t *testing.T) {
	m, c, s := newTest(t)
	start := c.Now()
	if _, err := m.SetAlarm(time.Minute, ""); err != nil {
		t.Fatal(err)
	}
	m.Tick(start.Add(time.Minute + 900*time.Millisecond))
	if strings.Contains(s.batches[0][0].Text, "late") {
		t.Fatalf("text = %q", s.batches[0][0].Text)
	}
}

// Comparisons strip the monotonic reading: a fake clock built from
// time.Now carries one, and a wall-clock jump must still count.
func TestComparesWallClockNotMonotonic(t *testing.T) {
	c := &fakeClock{now: time.Now()}
	s := &sink{}
	m := New(Options{Now: c.Now, Tick: time.Hour, Deliver: s.deliver})
	t.Cleanup(m.Close)
	if _, err := m.SetAlarm(time.Hour, ""); err != nil {
		t.Fatal(err)
	}
	// Only the wall reading moves: Round(0) strips the monotonic one
	// and the result's wall is an hour on; a monotonic comparison would
	// see the original reading and not fire.
	jumped := c.Now().Round(0).Add(2 * time.Hour)
	c.set(jumped)
	m.Tick(c.Now())
	if len(s.batches) != 1 {
		t.Fatal("did not fire after a wall-clock jump")
	}
	// What is stored carries no monotonic reading either: a time with
	// one prints it as "m=+…", and comparing two such times would use
	// the clock that stops during sleep.
	m2 := New(Options{Now: time.Now, Tick: time.Hour})
	t.Cleanup(m2.Close)
	if _, err := m2.SetAlarm(time.Minute, ""); err != nil {
		t.Fatal(err)
	}
	m2.mu.Lock()
	at, set := m2.alarms[0].at, m2.alarms[0].set
	m2.mu.Unlock()
	if strings.Contains(at.String(), "m=") || strings.Contains(set.String(), "m=") {
		t.Fatalf("stored times keep the monotonic reading: at=%v set=%v", at, set)
	}
}

func TestAlarmsDueTogetherAreOneBatch(t *testing.T) {
	m, c, s := newTest(t)
	start := c.Now()
	for _, d := range []time.Duration{20 * time.Second, 10 * time.Second, 30 * time.Minute} {
		if _, err := m.SetAlarm(d, ""); err != nil {
			t.Fatal(err)
		}
	}
	if more := m.Tick(start.Add(time.Minute)); !more {
		t.Fatal("the 30-minute alarm was dropped")
	}
	if len(s.batches) != 1 || len(s.batches[0]) != 2 {
		t.Fatalf("batches = %v", s.batches)
	}
	// In the order they were due.
	if s.batches[0][0].ID != "a2" || s.batches[0][1].ID != "a1" {
		t.Fatalf("order = %s, %s", s.batches[0][0].ID, s.batches[0][1].ID)
	}
}

func TestBounds(t *testing.T) {
	m, _, _ := newTest(t)
	for _, d := range []time.Duration{9 * time.Second, MaxAlarm + time.Second, 0, -time.Second} {
		if _, err := m.SetAlarm(d, ""); err == nil {
			t.Errorf("SetAlarm(%v) accepted", d)
		}
	}
	for _, d := range []time.Duration{MinAlarm, MaxAlarm} {
		info, err := m.SetAlarm(d, "")
		if err != nil {
			t.Errorf("SetAlarm(%v): %v", d, err)
			continue
		}
		if err := m.CancelAlarm(info.ID, ByModel); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.SetAlarm(time.Minute, strings.Repeat("あ", MaxMemoRunes)); err != nil {
		t.Errorf("a %d-character memo was refused: %v", MaxMemoRunes, err)
	}
	if _, err := m.SetAlarm(time.Minute, strings.Repeat("あ", MaxMemoRunes+1)); err == nil {
		t.Error("an over-long memo was accepted")
	}
}

// The count is the session's setting (design §20.7, §20.14): the
// default when none is given, and a cancelled or fired alarm makes room.
func TestMaxAlarms(t *testing.T) {
	for _, tc := range []struct{ option, want int }{{0, 32}, {2, 2}, {40, 40}} {
		c := &fakeClock{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)}
		m := New(Options{Now: c.Now, Tick: time.Hour, MaxAlarms: tc.option})
		t.Cleanup(m.Close)
		var last string
		for i := range tc.want {
			info, err := m.SetAlarm(time.Minute, "")
			if err != nil {
				t.Fatalf("MaxAlarms %d: alarm %d of %d refused: %v", tc.option, i+1, tc.want, err)
			}
			last = info.ID
		}
		_, err := m.SetAlarm(time.Minute, "")
		if err == nil || !strings.Contains(err.Error(), "cancel") || !strings.Contains(err.Error(), fmt.Sprintf("%d alarms", tc.want)) {
			t.Fatalf("MaxAlarms %d: alarm %d: err = %v", tc.option, tc.want+1, err)
		}
		if err := m.CancelAlarm(last, ByModel); err != nil {
			t.Fatal(err)
		}
		if _, err := m.SetAlarm(time.Hour, ""); err != nil {
			t.Fatalf("MaxAlarms %d: refused after a cancel: %v", tc.option, err)
		}
		m.Tick(c.Now().Add(time.Minute))
		if _, err := m.SetAlarm(time.Minute, ""); err != nil {
			t.Fatalf("MaxAlarms %d: refused after the others fired: %v", tc.option, err)
		}
	}
}

func TestCancelByModelIsSilentByOperatorRidesAlong(t *testing.T) {
	m, _, s := newTest(t)
	a1, _ := m.SetAlarm(time.Minute, "first")
	a2, _ := m.SetAlarm(time.Minute, "second")
	if err := m.CancelAlarm(a1.ID, ByModel); err != nil {
		t.Fatal(err)
	}
	if len(s.batches) != 0 {
		t.Fatalf("model's own cancel was told back: %v", s.batches)
	}
	if err := m.CancelAlarm(a2.ID, ByOperator); err != nil {
		t.Fatal(err)
	}
	if len(s.batches) != 1 {
		t.Fatalf("batches = %v", s.batches)
	}
	n := s.batches[0][0]
	if n.StartsTurn {
		t.Fatal("an operator's cancel starts a turn")
	}
	if n.Text != "the operator cancelled alarm a2; it will not fire." || n.Detail != "memo: second" {
		t.Fatalf("notice = %+v", n)
	}
	if m.Busy() {
		t.Fatal("busy with nothing held")
	}
}

func TestMarkPreviousNamesTheEarlierConversation(t *testing.T) {
	m, c, s := newTest(t)
	start := c.Now()
	mustSet(t, m, time.Minute, "")
	m.MarkPrevious("sess-1")
	if got := m.Alarms(); len(got) != 1 || got[0].Origin != "sess-1" {
		t.Fatalf("alarms = %+v", got)
	}
	m.Tick(start.Add(time.Minute))
	if !strings.Contains(s.batches[0][0].Text, "started in the previous conversation") {
		t.Fatalf("text = %q", s.batches[0][0].Text)
	}
	var origin string
	for _, e := range s.events {
		if e.Op == OpAlarmFired {
			origin = e.Origin
		}
	}
	if origin != "sess-1" {
		t.Fatalf("recorded origin = %q", origin)
	}
}

func TestStopAllAndClose(t *testing.T) {
	m, _, s := newTest(t)
	mustSet(t, m, time.Minute, "")
	mustSet(t, m, time.Minute, "")
	m.StopAll(ByClear)
	if m.Busy() || len(s.batches) != 0 {
		t.Fatalf("busy=%v batches=%v", m.Busy(), s.batches)
	}
	n := 0
	for _, e := range s.events {
		if e.Op == OpAlarmCancelled && e.By == ByClear {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("cancel events by clear = %d", n)
	}
	mustSet(t, m, time.Minute, "")
	m.Close()
	if m.Busy() {
		t.Fatal("Close left an alarm")
	}
	if _, err := m.SetAlarm(time.Minute, ""); err != ErrClosed {
		t.Fatalf("set after close: %v", err)
	}
	var last Event
	for _, e := range s.events {
		last = e
	}
	if last.By != BySessionEnd {
		t.Fatalf("close recorded by %q", last.By)
	}
}

// The real tick goroutine fires an alarm and ends once nothing is held.
func TestTickGoroutineFiresAndEnds(t *testing.T) {
	c := &fakeClock{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	got := make(chan []Notice, 1)
	m := New(Options{Now: c.Now, Tick: 5 * time.Millisecond, Deliver: func(n []Notice) { got <- n }})
	defer m.Close()
	if _, err := m.SetAlarm(time.Minute, ""); err != nil {
		t.Fatal(err)
	}
	c.set(c.Now().Add(time.Minute))
	select {
	case n := <-got:
		if n[0].ID != "a1" {
			t.Fatalf("notice = %+v", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the tick goroutine did not fire the alarm")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.mu.Lock()
		running := m.running
		m.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the tick goroutine kept running with nothing held")
		}
		time.Sleep(time.Millisecond)
	}
	// And a new alarm starts it again.
	if _, err := m.SetAlarm(time.Minute, ""); err != nil {
		t.Fatal(err)
	}
	c.set(c.Now().Add(time.Minute))
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("the tick goroutine did not restart")
	}
}

func TestAlarmTool(t *testing.T) {
	m, c, _ := newTest(t)
	tool := AlarmTool(m)
	if tool.Mutating || tool.Name != "alarm" {
		t.Fatalf("tool = %+v", tool)
	}
	ctx := context.Background()
	out, err := tool.Run(ctx, map[string]any{"action": "set", "after_sec": float64(90), "memo": "check j"})
	if err != nil || !strings.Contains(out, "alarm a1 set; it fires in 1m30s") || !strings.Contains(out, "end your turn") {
		t.Fatalf("set: %q %v", out, err)
	}
	c.set(c.Now().Add(30 * time.Second))
	out, err = tool.Run(ctx, map[string]any{"action": "list"})
	if err != nil || out != "a1 fires in 1m0s — memo: check j" {
		t.Fatalf("list: %q %v", out, err)
	}
	for _, bad := range []map[string]any{
		{"action": "set"},
		{"action": "set", "after_sec": 1.5},
		{"action": "set", "after_sec": "12abc"},
		{"action": "set", "after_sec": float64(5)},
		{"action": "cancel"},
		{"action": "cancel", "id": "a7"},
		{"action": "snooze"},
		{},
	} {
		if _, err := tool.Run(ctx, bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	if _, err := tool.Run(ctx, map[string]any{"action": "set", "after_sec": "60"}); err != nil {
		t.Errorf("numeric string refused: %v", err)
	}
	out, err = tool.Run(ctx, map[string]any{"action": "cancel", "id": "a1"})
	if err != nil || out != "alarm a1 cancelled." {
		t.Fatalf("cancel: %q %v", out, err)
	}
	m.StopAll(ByModel)
	if out, _ := tool.Run(ctx, map[string]any{"action": "list"}); out != "no alarms are set." {
		t.Fatalf("empty list: %q", out)
	}
}

// A notice held across /clear says so once, however many clears it
// crosses (design §20.11).
func TestFromPrevious(t *testing.T) {
	n := Notice{ID: "a1", Text: "alarm a1 fired (set 1m0s ago)."}
	p := n.FromPrevious().FromPrevious()
	if p.Text != "in the previous conversation, alarm a1 fired (set 1m0s ago)." {
		t.Fatalf("text = %q", p.Text)
	}
	if n.Text != "alarm a1 fired (set 1m0s ago)." {
		t.Fatal("FromPrevious changed its receiver")
	}
}

// The session list skips notices by this prefix (internal/session):
// the two must not drift apart.
func TestNoticePrefixMatchesTheSessionList(t *testing.T) {
	if NoticePrefix != session.RuntimeNotePrefix {
		t.Fatalf("background %q, session %q", NoticePrefix, session.RuntimeNotePrefix)
	}
}

func mustSet(t *testing.T, m *Manager, d time.Duration, memo string) {
	t.Helper()
	if _, err := m.SetAlarm(d, memo); err != nil {
		t.Fatal(err)
	}
}
