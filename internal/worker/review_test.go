package worker

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Findings of the pre-release review, each pinned.

func TestParseCronStepEdges(t *testing.T) {
	if _, err := ParseCron("1/9223372036854775807 * * * *"); err == nil {
		t.Error("an overflowing step was accepted (it panicked before)")
	}
	if _, err := ParseCron("*/61 * * * *"); err == nil {
		t.Error("a step larger than the field was accepted")
	}
	c := mustCron(t, "5/1 * * * *") // cron reads it as 5-59
	got, _, _ := c.Between(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC), time.UTC)
	if len(got) != 55 {
		t.Errorf(`"5/1" fired %d times an hour, want 55`, len(got))
	}
}

func TestCronNextStopsAtTheFirst(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 30, 0, time.UTC)
	if n, ok := mustCron(t, "* * * * *").Next(at, time.UTC); !ok || !n.Equal(time.Date(2026, 12, 1, 10, 1, 0, 0, time.UTC)) {
		t.Errorf("Next = %v %v", n, ok)
	}
	if n, ok := mustCron(t, "0 0 29 2 *").Next(at, time.UTC); ok {
		t.Errorf("Feb 29 is more than a year from Dec 2026, yet Next = %v", n)
	}
	// The cost the review measured: Next must not build a year of times.
	c := mustCron(t, "* * * * *")
	if a := testing.AllocsPerRun(20, func() { c.Next(at, time.UTC) }); a > 20 {
		t.Errorf("Next allocates %.0f times per call", a)
	}
}

// A long outage is counted in full across ticks, and the catch-up is the
// latest time, not one cut off at the scan limit.
func TestSchedulerCountsALongOutageInFull(t *testing.T) {
	c := start()
	st := &State{Schedules: map[string]scheduleState{"m": {LastEval: c.wall.Add(-100 * 24 * time.Hour), Anchor: c.wall.Add(-200 * 24 * time.Hour)}}}
	d := &fakeDispatch{running: map[string]bool{}}
	s := &Scheduler{Schedules: []Schedule{{Name: "m", Cron: mustCron(t, "* * * * *")}}, Loc: time.UTC, State: st, Dispatch: d}
	total := 0
	for i := 0; i < 10 && len(d.fired) == 0; i++ {
		_, m, _ := s.Tick(c.wall, c.mono, false)
		for _, x := range m {
			total += x.Count
		}
		c.awake(time.Second)
	}
	if len(d.fired) != 1 {
		t.Fatalf("fired %+v", d.fired)
	}
	want := 100*24*60 - 1 // every minute in the 100 days but the one caught up
	if total != want || !d.fired[0].Scheduled.Equal(c.wall.Add(-time.Second).Truncate(time.Minute)) {
		t.Errorf("missed %d (want %d); caught up %v", total, want, d.fired[0].Scheduled)
	}
}

// The wake gate holds fires for exactly 60 s, and a fire it held is
// late however close to its time (design §10.4).
func TestWakeGateLengthAndHeldFiresAreLate(t *testing.T) {
	s, d := newSched(Schedule{Name: "m", Cron: mustCron(t, "* * * * *")})
	c := start() // 09:59:30
	s.Tick(c.wall, c.mono, false)
	c.awake(time.Second)
	s.Tick(c.wall, c.mono, false)
	c.sleep(10 * time.Second) // wakes at 09:59:41, gate until 10:00:41
	c.awake(time.Second)
	s.Tick(c.wall, c.mono, false)
	for i := 0; i < 58; i++ {
		c.awake(time.Second)
		s.Tick(c.wall, c.mono, false)
	}
	if len(d.fired) != 0 {
		t.Fatalf("fired inside the gate: %+v", d.fired)
	}
	c.awake(2 * time.Second)
	s.Tick(c.wall, c.mono, false)
	if len(d.fired) != 1 || d.fired[0].Outcome != OutcomeLate {
		t.Fatalf("after the gate: %+v, want one late fire", d.fired)
	}
}

func TestGateAtStart(t *testing.T) {
	s, d := newSched(Schedule{Name: "m", Cron: mustCron(t, "* * * * *")})
	s.GateAtStart = true
	c := start()
	s.State.Schedules = map[string]scheduleState{"m": {LastEval: c.wall.Add(-5 * time.Minute), Anchor: c.wall.Add(-time.Hour)}}
	s.Tick(c.wall, c.mono, false)
	if len(d.fired) != 0 {
		t.Fatal("a worker started just after waking fired at once")
	}
	c.awake(wakeGate)
	s.Tick(c.wall, c.mono, false)
	if len(d.fired) != 1 {
		t.Fatalf("after the gate: %+v", d.fired)
	}
}

// A gap the kernel did not sleep through is a clock set forward; a clock
// set back is reported as Behind.
func TestClockChanges(t *testing.T) {
	s, _ := newSched(Schedule{Name: "h", Cron: mustCron(t, "0 * * * *")})
	s.Slept = func(from, to time.Time) bool { return false }
	c := start()
	s.Tick(c.wall, c.mono, false)
	c.wall = c.wall.Add(5 * time.Hour) // set forward
	c.awake(time.Second)
	var missed []Missed
	for i := 0; i < 70; i++ {
		_, m, _ := s.Tick(c.wall, c.mono, false)
		missed = append(missed, m...)
		c.awake(time.Second)
	}
	if len(missed) == 0 || missed[0].Reason != ReasonClockChanged {
		t.Errorf("missed %+v, want clock_changed", missed)
	}
	c.wall = c.wall.Add(-5 * time.Hour) // set back
	s.Tick(c.wall, c.mono, false)
	if s.Behind < 4*time.Hour {
		t.Errorf("Behind = %v after the clock went back 5 h", s.Behind)
	}
}

func TestScheduleValidate(t *testing.T) {
	for _, bad := range []Schedule{{}, {Name: "a"}, {Name: "a", Every: time.Second}, {Name: "a", Every: time.Hour, Cron: mustCron(t, "* * * * *")}} {
		if bad.Validate() == nil {
			t.Errorf("%+v passed", bad)
		}
	}
	s, d := newSched(Schedule{Name: "fast", Every: time.Millisecond})
	c := start()
	for i := 0; i < 5; i++ {
		s.Tick(c.wall, c.mono, false)
		c.awake(time.Minute)
	}
	if len(d.fired) != 0 {
		t.Error("an interval below a minute fired")
	}
}

// A local time the clock skips is recorded through Tick, not only Between.
func TestTickRecordsNoSuchTime(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tz database")
	}
	s, _ := newSched(Schedule{Name: "n", Cron: mustCron(t, "30 2 * * *")})
	s.Loc = ny
	wall := time.Date(2026, 3, 8, 1, 0, 0, 0, ny)
	s.Tick(wall, 0, false)
	_, m, _ := s.Tick(time.Date(2026, 3, 8, 4, 0, 0, 0, ny), 3*time.Hour, false)
	found := false
	for _, x := range m {
		if x.Reason == ReasonNoSuchTime {
			found = true
		}
	}
	if !found {
		t.Errorf("missed %+v, want no_such_time", m)
	}
}

func TestStoppedDuringAndNext(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	_ = WriteDesired(dir, Running, t0)
	_ = WriteDesired(dir, Stopped, t0.Add(2*time.Hour))
	h := ReadDesiredHistory(dir)
	// Stopped from +2 h: [+1 h, +3 h] is half stopped; [+1 h, +5 h]
	// mostly; [+0, +2 h] not; a three-day span with a stop only at its
	// end is not (second review).
	if !h.MostlyStopped(t0.Add(time.Hour), t0.Add(3*time.Hour)) || !h.MostlyStopped(t0.Add(time.Hour), t0.Add(5*time.Hour)) || h.MostlyStopped(t0, t0.Add(2*time.Hour)) {
		t.Error("MostlyStopped misjudges a span")
	}
	_ = WriteDesired(dir, Running, t0.Add(73*time.Hour))
	if ReadDesiredHistory(dir).MostlyStopped(t0.Add(-72*time.Hour+2*time.Hour), t0.Add(2*time.Hour+time.Minute)) {
		t.Error("a long span with a stop only at its end was named stopped")
	}
	s, _ := newSched(Schedule{Name: "h", Cron: mustCron(t, "0 * * * *")}, Schedule{Name: "i", Every: 6 * time.Hour})
	c := start()
	s.Tick(c.wall, c.mono, false)
	n := s.Next(c.wall)
	if !n["h"].Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) || !n["i"].Equal(c.wall.Add(6*time.Hour)) {
		t.Errorf("Next = %v", n)
	}
}

// A schedule the scheduler cannot keep is named in the heartbeat, and
// has no next time (second review).
func TestInvalidScheduleIsNamed(t *testing.T) {
	dir := t.TempDir()
	_ = WriteDesired(dir, Running, time.Now())
	code := runFor(t, &Runner{Dir: dir, Schedules: []Schedule{{Name: "fast", Every: 30 * time.Second}}}, func(_ chan<- time.Time, sig chan<- os.Signal) {
		waitFor(t, func() bool {
			hb, _ := ReadHeartbeat(dir)
			return strings.Contains(strings.Join(hb.Notices, " "), "not kept: schedule fast")
		})
		if hb, _ := ReadHeartbeat(dir); len(hb.Next) != 0 {
			t.Errorf("an invalid schedule has a next time: %v", hb.Next)
		}
		sig <- syscall.SIGTERM
	})
	_ = code
}
