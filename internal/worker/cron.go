// Package worker is Phase 3's resident supervisor: the schedule it keeps
// itself (nagent ADR-0002), the desired state and the controls that work
// from any state, and its registration with launchd (design §10).
package worker

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron is a five-field schedule — minute, hour, day of month, month, day
// of week — evaluated in a location's local time (design §10.4). As in
// cron, when both day fields are restricted a day matching either one
// matches.
type Cron struct {
	src                           string
	minute, hour, dom, month, dow uint64 // bit i set = value i allowed
	domRestricted, dowRestricted  bool
}

var cronFields = []struct {
	name     string
	min, max int
}{
	{"minute", 0, 59},
	{"hour", 0, 23},
	{"day of month", 1, 31},
	{"month", 1, 12},
	{"day of week", 0, 7},
}

// ParseCron reads the five fields. Each is "*", a number, a range "a-b",
// any of them with a step "/n", or a comma list of those. Day of week 7 is
// Sunday, as 0 is.
func ParseCron(s string) (Cron, error) {
	f := strings.Fields(s)
	if len(f) != 5 {
		return Cron{}, fmt.Errorf("cron %q: want 5 fields (minute hour day-of-month month day-of-week), got %d", s, len(f))
	}
	var bits [5]uint64
	for i, field := range f {
		b, err := parseCronField(field, cronFields[i].min, cronFields[i].max)
		if err != nil {
			return Cron{}, fmt.Errorf("cron %q: %s: %w", s, cronFields[i].name, err)
		}
		bits[i] = b
	}
	if bits[4]&(1<<7) != 0 {
		bits[4] |= 1
		bits[4] &^= 1 << 7
	}
	return Cron{
		src: s, minute: bits[0], hour: bits[1], dom: bits[2], month: bits[3], dow: bits[4],
		domRestricted: f[2] != "*", dowRestricted: f[4] != "*",
	}, nil
}

func parseCronField(field string, min, max int) (uint64, error) {
	var bits uint64
	for _, part := range strings.Split(field, ",") {
		if part == "" {
			return 0, fmt.Errorf("empty list item")
		}
		rng, step, hasStep := part, 1, false
		if i := strings.IndexByte(part, '/'); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n < 1 {
				return 0, fmt.Errorf("step %q is not a positive number", part[i+1:])
			}
			if n > max-min+1 {
				return 0, fmt.Errorf("step %d is larger than the field's range %d-%d", n, min, max)
			}
			rng, step, hasStep = part[:i], n, true
		}
		lo, hi := min, max
		if rng != "*" {
			a, b, isRange := strings.Cut(rng, "-")
			x, err := strconv.Atoi(a)
			if err != nil {
				return 0, fmt.Errorf("%q is not a number", a)
			}
			lo, hi = x, x
			if isRange {
				y, err := strconv.Atoi(b)
				if err != nil {
					return 0, fmt.Errorf("%q is not a number", b)
				}
				hi = y
			} else if hasStep {
				hi = max // "5/15" and "5/1" run from 5 to the end, as in cron
			}
		}
		if lo < min || hi > max || lo > hi {
			return 0, fmt.Errorf("%q is outside %d-%d", part, min, max)
		}
		for v := lo; v <= hi; v += step {
			bits |= 1 << v
		}
	}
	return bits, nil
}

func (c Cron) String() string { return c.src }

func (c Cron) dayMatches(t time.Time) bool {
	dom := c.dom&(1<<t.Day()) != 0
	dow := c.dow&(1<<int(t.Weekday())) != 0
	if c.domRestricted && c.dowRestricted {
		return dom || dow
	}
	return dom && dow
}

// cronScanLimit bounds one Between call, in matched minutes: a schedule
// missed over a long sleep is counted, not enumerated without end.
const cronScanLimit = 100000

// Between returns the scheduled times in (from, to], in order, and the
// local times in that span the schedule names but the clock skips (a
// daylight-saving gap): those are recorded as missed with the reason
// no_such_time (design §10.4). A local time that occurs twice is
// returned once, at its first occurrence. more reports that the scan
// stopped at cronScanLimit before reaching to.
func (c Cron) Between(from, to time.Time, loc *time.Location) (times []time.Time, noSuchTime []time.Time, more bool) {
	return c.between(from, to, loc, cronScanLimit)
}

// Next is the first scheduled time after t within a year, and whether
// there is one: it stops at the first match (pre-release review — the
// heartbeat asked for a year of times every second).
func (c Cron) Next(t time.Time, loc *time.Location) (time.Time, bool) {
	d, _, _ := c.between(t, t.Add(366*24*time.Hour), loc, 1)
	if len(d) == 0 {
		return time.Time{}, false
	}
	return d[0], true
}

func (c Cron) between(from, to time.Time, loc *time.Location, limit int) (times []time.Time, noSuchTime []time.Time, more bool) {
	if !to.After(from) {
		return nil, nil, false
	}
	start := from.In(loc).Truncate(time.Minute).Add(time.Minute)
	// Walk the local calendar day by day, building each candidate with
	// time.Date so a skipped local time can be recognised: Go normalises
	// it to another wall reading.
	y, m, d := start.Date()
	end := to.In(loc)
	for day := time.Date(y, m, d, 0, 0, 0, 0, loc); !day.After(end); day = time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, loc) {
		if c.month&(1<<int(day.Month())) == 0 || !c.dayMatches(day) {
			continue
		}
		for h := 0; h < 24; h++ {
			if c.hour&(1<<h) == 0 {
				continue
			}
			for mi := 0; mi < 60; mi++ {
				if c.minute&(1<<mi) == 0 {
					continue
				}
				t := time.Date(day.Year(), day.Month(), day.Day(), h, mi, 0, 0, loc)
				if t.Hour() != h || t.Minute() != mi {
					// The clock skipped this local time; t is where Go put it.
					if t.After(from) && !t.After(to) {
						noSuchTime = append(noSuchTime, t)
					}
					continue
				}
				if t.Before(start) || t.After(to) {
					continue
				}
				times = append(times, t)
				if len(times) >= limit {
					return times, noSuchTime, true
				}
			}
		}
	}
	return times, noSuchTime, false
}
