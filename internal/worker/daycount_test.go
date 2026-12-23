package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadDayCount(t *testing.T) {
	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		name, body string
		want       dayCount
	}{
		{"today", `{"day":"2026-12-02","runs":4}`, dayCount{Day: "2026-12-02", N: 4}},
		{"an earlier day", `{"day":"2026-12-01","runs":4}`, dayCount{Day: "2026-12-02"}},
		// The clock went back: the later day is still being counted (J16).
		{"a later day", `{"day":"2026-12-03","runs":4}`, dayCount{Day: "2026-12-03", N: 4}},
		// Far ahead: a clock that ran ahead, not a time zone (K6).
		{"two days ahead", `{"day":"2026-12-04","runs":4}`, dayCount{Day: "2026-12-02", Unreadable: true}},
		{"years ahead", `{"day":"2031-01-01","runs":4}`, dayCount{Day: "2026-12-02", Unreadable: true}},
		{"broken", `{"day":"2026-12-02","runs":`, dayCount{Day: "2026-12-02", Unreadable: true}},
		{"no count", `{"day":"2026-12-02"}`, dayCount{Day: "2026-12-02", Unreadable: true}},
		{"no day", `{"runs":4}`, dayCount{Day: "2026-12-02", Unreadable: true}},
		{"a count of another key", `{"day":"2026-12-02","tokens":4}`, dayCount{Day: "2026-12-02", Unreadable: true}},
		{"a string count", `{"day":"2026-12-02","runs":"4"}`, dayCount{Day: "2026-12-02", Unreadable: true}},
		{"a negative count", `{"day":"2026-12-02","runs":-1}`, dayCount{Day: "2026-12-02", Unreadable: true}},
		{"a day not a date", `{"day":"tomorrow","runs":4}`, dayCount{Day: "2026-12-02", Unreadable: true}},
		{"too large", `{"day":"2026-12-02","runs":4,"x":"` + strings.Repeat("x", dayCountMax) + `"}`, dayCount{Day: "2026-12-02", Unreadable: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "c.json")
			if err := os.WriteFile(p, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := readDayCount(p, "runs", now); got != tc.want {
				t.Fatalf("%+v, want %+v", got, tc.want)
			}
		})
	}
	t.Run("missing", func(t *testing.T) {
		if got := readDayCount(filepath.Join(t.TempDir(), "c.json"), "runs", now); got != (dayCount{Day: "2026-12-02"}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("a link", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "t.json")
		_ = os.WriteFile(target, []byte(`{"day":"2026-12-02","runs":0}`), 0o600)
		p := filepath.Join(dir, "c.json")
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		if got := readDayCount(p, "runs", now); !got.Unreadable {
			t.Fatalf("a link was followed: %+v", got)
		}
	})
	t.Run("a directory", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "c.json")
		_ = os.Mkdir(p, 0o700)
		if got := readDayCount(p, "runs", now); !got.Unreadable {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("written and read back", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "c.json")
		if err := writeDayCount(p, "tokens", dayCount{Day: "2026-12-02", N: 1234567890123}); err != nil {
			t.Fatal(err)
		}
		if got := readDayCount(p, "tokens", now); got != (dayCount{Day: "2026-12-02", N: 1234567890123}) {
			t.Fatalf("%+v", got)
		}
		if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode())
		}
	})
}

// A count file that cannot be read stops the day's runs, is written as
// used up, and the next day counts afresh (§16.2, J15).
func TestAnUnreadableRunCountFailsClosed(t *testing.T) {
	h, f := newFakeHarness(t, 5, rbTask("label", "x"))
	h.queue("label", "")
	p := filepath.Join(h.dir, runsTodayFile)
	if err := os.WriteFile(p, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if len(f.started) != 0 || !strings.Contains(notes, "could not be read") {
		t.Fatalf("started %d: %s", len(f.started), notes)
	}
	if c := h.d.runsToday(h.now); c.Unreadable || c.N != 5 {
		t.Fatalf("not written as used up: %+v", c)
	}
	h.now = h.now.Add(24 * time.Hour)
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatalf("started %d the next day", len(f.started))
	}
}

// A clock set back does not give the day's runs back (§16.2, J16).
func TestAClockSetBackKeepsTheDaysRuns(t *testing.T) {
	h, f := newFakeHarness(t, 2, rbTask("label", "x"))
	h.queue("label", "")
	h.queue("label", "")
	h.step(false, false)
	f.end(t, h, StatusDone)
	h.step(false, false)
	f.end(t, h, StatusDone)
	h.queue("label", "")
	// West by a day's worth of hours: the same day is not counted afresh.
	h.now = h.now.Add(-24 * time.Hour)
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if len(f.started) != 2 || !strings.Contains(notes, "daily_runs") {
		t.Fatalf("started %d after the clock went back: %s", len(f.started), notes)
	}
	// Two days on from the set-back time, it is a new day.
	h.now = h.now.Add(48 * time.Hour)
	h.step(false, false)
	if len(f.started) != 3 {
		t.Fatalf("started %d on the next day", len(f.started))
	}
}

// The same for the day's evaluations (§16.2, J15).
func TestAnUnreadableIntakeCountFailsClosed(t *testing.T) {
	h, f := intakeHarness(t)
	h.d.Reload()
	h.found("find")
	if err := os.WriteFile(filepath.Join(h.dir, intakeTodayFile), []byte(`{"day":"2026-12-02","runs":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if len(f.started) != 0 || !strings.Contains(notes, "could not be read") {
		t.Fatalf("started %d: %s", len(f.started), notes)
	}
	if c := h.d.intakeToday(h.now); c.Unreadable || c.N != int64(h.set.Decl.Budget.DailyIntake) {
		t.Fatalf("not written as used up: %+v", c)
	}
	h.now = h.now.Add(24 * time.Hour)
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatalf("started %d the next day", len(f.started))
	}
}

// A bounced run is given back to the day it was counted on, a later one
// when the clock went back (§16.2, J16).
func TestABounceGivesBackToTheDayCounted(t *testing.T) {
	h, f := newFakeHarness(t, 5, rbTask("label", "x"))
	h.set.Fingerprint = "set-1"
	h.d.Reload()
	tomorrow := h.now.Add(24 * time.Hour).Local().Format(dayLayout)
	if err := writeDayCount(filepath.Join(h.dir, runsTodayFile), "runs", dayCount{Day: tomorrow, N: 1}); err != nil {
		t.Fatal(err)
	}
	h.queue("label", "")
	h.step(false, false)
	if c := h.d.runsToday(h.now); c.Day != tomorrow || c.N != 2 {
		t.Fatalf("%+v", c)
	}
	_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[0].RunID), ChildInfo{PID: 1, Stopped: ReasonModelSetMissing})
	f.end(t, h, "")
	if c := h.d.runsToday(h.now); c.Day != tomorrow || c.N != 1 {
		t.Fatalf("the bounce was not given back: %+v", c)
	}
}

// The day in the record is a day of this machine's zone: across every
// moment of a day, tomorrow's record is kept and the day after's is not
// (pre-release pass 2, L6). A date read as another zone's would cross
// the boundary at some moment of the day wherever the machine is, but
// UTC itself.
func TestTheDayAheadIsJudgedInTheMachinesZone(t *testing.T) {
	dir := t.TempDir()
	next := filepath.Join(dir, "next.json")
	after := filepath.Join(dir, "after.json")
	_ = os.WriteFile(next, []byte(`{"day":"2026-12-03","runs":4}`), 0o600)
	_ = os.WriteFile(after, []byte(`{"day":"2026-12-04","runs":4}`), 0o600)
	start := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	for m := 0; m < 24*60; m += 15 {
		now := start.Add(time.Duration(m) * time.Minute)
		if got := readDayCount(next, "runs", now); got != (dayCount{Day: "2026-12-03", N: 4}) {
			t.Fatalf("%s: tomorrow's %+v", now, got)
		}
		if got := readDayCount(after, "runs", now); !got.Unreadable {
			t.Fatalf("%s: the day after's %+v", now, got)
		}
	}
}
