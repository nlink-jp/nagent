package worker

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustCron(t *testing.T, s string) *Cron {
	t.Helper()
	c, err := ParseCron(s)
	if err != nil {
		t.Fatal(err)
	}
	return &c
}

func TestParseCron(t *testing.T) {
	for _, bad := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "*/0 * * * *", "5-1 * * * *", "a * * * *", "1,,2 * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("ParseCron(%q) accepted", bad)
		}
	}
	loc := time.UTC
	at := func(s string) time.Time { tt, _ := time.ParseInLocation("2006-01-02 15:04", s, loc); return tt }
	for _, c := range []struct {
		expr     string
		from, to string
		want     []string
	}{
		{"*/20 * * * *", "2026-12-01 10:00", "2026-12-01 11:00", []string{"10:20", "10:40", "11:00"}},
		{"0 9-10 * * *", "2026-12-01 00:00", "2026-12-02 00:00", []string{"09:00", "10:00"}},
		{"30 8 * * 1-5", "2026-12-05 00:00", "2026-12-08 00:00", []string{"12-07 08:30"}},             // Sat, Sun skipped; Mon
		{"0 0 * * 7", "2026-12-05 00:00", "2026-12-07 00:00", []string{"12-06 00:00"}},                // 7 is Sunday
		{"0 0 1 * 1", "2026-12-01 00:01", "2026-12-15 00:00", []string{"12-07 00:00", "12-14 00:00"}}, // dom OR dow
		{"15 * * * *", "2026-12-01 10:15", "2026-12-01 11:15", []string{"11:15"}},                     // from is exclusive
	} {
		got, _, _ := mustCron(t, c.expr).Between(at(c.from), at(c.to), loc)
		var gs []string
		for _, g := range got {
			if strings.Contains(c.want[0], "-") {
				gs = append(gs, g.Format("01-02 15:04"))
			} else {
				gs = append(gs, g.Format("15:04"))
			}
		}
		if strings.Join(gs, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s in (%s, %s] = %v, want %v", c.expr, c.from, c.to, gs, c.want)
		}
	}
}

// A local time the clock skips is reported, not fired; one it repeats
// fires once (design §10.4).
func TestCronDaylightSaving(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tz database")
	}
	c := mustCron(t, "30 2 * * *")
	got, skipped, _ := c.Between(time.Date(2026, 3, 7, 12, 0, 0, 0, ny), time.Date(2026, 3, 9, 12, 0, 0, 0, ny), ny)
	if len(got) != 1 || got[0].Day() != 9 || len(skipped) != 1 {
		t.Errorf("spring forward: fired %v, skipped %v; want the 9th only and one skipped", got, skipped)
	}
	c = mustCron(t, "30 1 * * *")
	got, _, _ = c.Between(time.Date(2026, 11, 1, 0, 0, 0, 0, ny), time.Date(2026, 11, 1, 4, 0, 0, 0, ny), ny)
	if len(got) != 1 {
		t.Errorf("fall back: fired %v, want once", got)
	}
}

type fakeDispatch struct {
	running map[string]bool
	fired   []Fire
}

func (f *fakeDispatch) Running(s string) bool { return f.running[s] }
func (f *fakeDispatch) Fire(x Fire)           { f.fired = append(f.fired, x) }

// clock drives a Scheduler with a wall clock and a monotonic clock that
// can be made to diverge, as sleep does (S1).
type clock struct {
	wall time.Time
	mono time.Duration
}

func (c *clock) awake(d time.Duration) { c.wall = c.wall.Add(d); c.mono += d }
func (c *clock) sleep(d time.Duration) { c.wall = c.wall.Add(d) }

func newSched(schedules ...Schedule) (*Scheduler, *fakeDispatch) {
	d := &fakeDispatch{running: map[string]bool{}}
	return &Scheduler{Schedules: schedules, Loc: time.UTC, State: &State{}, Dispatch: d}, d
}

func start() *clock { return &clock{wall: time.Date(2026, 12, 1, 9, 59, 30, 0, time.UTC)} }

func TestSchedulerFiresOnTimeAndNewSchedulesHaveNoHistory(t *testing.T) {
	s, d := newSched(Schedule{Name: "hourly", Cron: mustCron(t, "0 * * * *")})
	c := start()
	if f, m, _ := s.Tick(c.wall, c.mono, false); len(f)+len(m) != 0 {
		t.Fatalf("first tick of a new schedule: fires %v missed %v", f, m)
	}
	for i := 0; i < 40; i++ {
		c.awake(time.Second)
		s.Tick(c.wall, c.mono, false)
	}
	if len(d.fired) != 1 || d.fired[0].Outcome != OutcomeOnTime || !d.fired[0].Scheduled.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("fired %+v, want one on_time at 10:00", d.fired)
	}
}

// Across a sleep, the times slept through are missed as asleep, one
// catch-up fires late, and not before the worker has been awake for
// the wake gate (design §10.4; S1, S6).
func TestSchedulerAcrossSleep(t *testing.T) {
	s, d := newSched(Schedule{Name: "q", Cron: mustCron(t, "*/15 * * * *")})
	c := start()
	s.Tick(c.wall, c.mono, false)
	c.awake(time.Second)
	s.Tick(c.wall, c.mono, false)
	c.sleep(50 * time.Minute) // 10:00, 10:15, 10:30, 10:45 slept through; awake at 10:49:32
	c.awake(time.Second)
	if f, m, _ := s.Tick(c.wall, c.mono, false); len(f)+len(m) != 0 {
		t.Fatalf("fired inside the wake gate: %v %v", f, m)
	}
	var missed []Missed
	for i := 0; i < 70; i++ {
		c.awake(time.Second)
		_, m, _ := s.Tick(c.wall, c.mono, false)
		missed = append(missed, m...)
	}
	if len(d.fired) != 1 || d.fired[0].Outcome != OutcomeLate {
		t.Fatalf("fired %+v, want one late catch-up", d.fired)
	}
	if len(missed) != 1 || missed[0].Count != 3 || missed[0].Reason != ReasonAsleep {
		t.Fatalf("missed %+v, want 3 asleep", missed)
	}
}

// A span the scheduler did not see (the worker was not running) takes
// its reason from MissReason; with NoCatchUp nothing fires.
func TestSchedulerAfterRestartUsesMissReason(t *testing.T) {
	st := &State{Schedules: map[string]scheduleState{"h": {LastEval: time.Date(2026, 12, 1, 6, 30, 0, 0, time.UTC), Anchor: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}}}
	d := &fakeDispatch{running: map[string]bool{}}
	s := &Scheduler{Schedules: []Schedule{{Name: "h", Cron: mustCron(t, "0 * * * *"), NoCatchUp: true}}, Loc: time.UTC, State: st, Dispatch: d,
		MissReason: func(from, to time.Time) string { return ReasonStopped }}
	c := start()
	_, m, _ := s.Tick(c.wall, c.mono, false)
	if len(d.fired) != 0 {
		t.Fatalf("NoCatchUp fired %+v", d.fired)
	}
	total := 0
	for _, x := range m {
		if x.Reason != ReasonStopped {
			t.Errorf("reason %q, want stopped", x.Reason)
		}
		total += x.Count
	}
	if total != 3 { // 07:00, 08:00, 09:00
		t.Errorf("missed %d, want 3: %+v", total, m)
	}
}

func TestSchedulerPreviousRunningAndPaused(t *testing.T) {
	s, d := newSched(Schedule{Name: "m", Cron: mustCron(t, "* * * * *")})
	c := start()
	s.Tick(c.wall, c.mono, false)
	d.running["m"] = true
	c.awake(time.Minute)
	_, m, _ := s.Tick(c.wall, c.mono, false)
	if len(d.fired) != 0 || len(m) != 1 || m[0].Reason != ReasonPreviousRunning {
		t.Fatalf("previous running: fired %v missed %+v", d.fired, m)
	}
	d.running["m"] = false
	c.awake(time.Minute)
	f, _, _ := s.Tick(c.wall, c.mono, true)
	if len(d.fired) != 0 || len(f) != 1 || f[0].Outcome != OutcomePaused {
		t.Fatalf("paused: dispatched %v, recorded %+v", d.fired, f)
	}
}

// Setting the clock back does not fire a time already fired.
func TestSchedulerClockBackDoesNotFireTwice(t *testing.T) {
	s, d := newSched(Schedule{Name: "m", Cron: mustCron(t, "0 * * * *")})
	c := start()
	s.Tick(c.wall, c.mono, false)
	c.awake(time.Minute) // 10:00:30: fires 10:00
	s.Tick(c.wall, c.mono, false)
	c.wall = c.wall.Add(-10 * time.Minute) // NTP pulls it back to 09:50:30
	for i := 0; i < 15*60; i++ {
		c.awake(time.Second)
		s.Tick(c.wall, c.mono, false)
	}
	if len(d.fired) != 1 {
		t.Fatalf("fired %d times, want once: %+v", len(d.fired), d.fired)
	}
}

// An interval counts wall time, not awake time (S4 is the opposite).
func TestSchedulerIntervalCountsWallTime(t *testing.T) {
	s, d := newSched(Schedule{Name: "6h", Every: 6 * time.Hour})
	c := start()
	s.Tick(c.wall, c.mono, false)
	c.sleep(5*time.Hour + 59*time.Minute)
	c.awake(2 * time.Minute)
	s.Tick(c.wall, c.mono, false) // inside the wake gate
	c.awake(wakeGate)
	s.Tick(c.wall, c.mono, false)
	if len(d.fired) != 1 {
		t.Fatalf("fired %+v, want the 6-hour fire", d.fired)
	}
}

func TestStateRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "worker", "schedule.json")
	st, err := LoadState(p)
	if err != nil || len(st.Schedules) != 0 {
		t.Fatalf("missing file: %v %v", st, err)
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Schedules["a"] = scheduleState{LastEval: now, Anchor: now}
	if err := st.Save(p); err != nil {
		t.Fatal(err)
	}
	back, err := LoadState(p)
	if err != nil || !back.Schedules["a"].LastEval.Equal(now) {
		t.Fatalf("round trip: %v %v", back, err)
	}
}

type heldDispatch struct {
	fakeDispatch
	held map[string]string
}

func (h *heldDispatch) HeldReason(s string) string { return h.held[s] }

// A held runbook's fires are missed with why it is held, asked before
// whether it is running (design §14.13.2, V6).
func TestSchedulerAsksWhyHeldFirst(t *testing.T) {
	d := &heldDispatch{fakeDispatch: fakeDispatch{running: map[string]bool{"m": true}}, held: map[string]string{"m": ReasonUnconfirmed}}
	s := &Scheduler{Schedules: []Schedule{{Name: "m", Cron: mustCron(t, "* * * * *")}}, Loc: time.UTC, State: &State{}, Dispatch: d}
	c := start()
	s.Tick(c.wall, c.mono, false)
	c.awake(time.Minute)
	_, m, _ := s.Tick(c.wall, c.mono, false)
	if len(d.fired) != 0 || len(m) != 1 || m[0].Reason != ReasonUnconfirmed {
		t.Fatalf("fired %v missed %+v", d.fired, m)
	}
	d.held["m"] = ""
	d.running["m"] = false
	c.awake(time.Minute)
	s.Tick(c.wall, c.mono, false)
	if len(d.fired) != 1 {
		t.Fatalf("not fired once released: %v", d.fired)
	}
}
