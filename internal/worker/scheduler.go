package worker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
)

// Schedule is one time trigger: set times (Cron) or an interval of wall
// time (Every). Exactly one is set (design §10.4).
type Schedule struct {
	Name  string
	Cron  *Cron
	Every time.Duration
	// NoCatchUp turns off the one catch-up fire after a miss (decision
	// P2 makes catching up the default; a runbook may choose in step 2).
	NoCatchUp bool
}

// Kind is the trigger kind telemetry names (RFP §2); step 2 adds state
// and discovery triggers.
const KindTime = "time"

// Outcomes of a fire and reasons for a miss (design §10.4, §10.10).
const (
	OutcomeOnTime = "on_time"
	OutcomeLate   = "late"
	OutcomePaused = "paused"

	ReasonAsleep          = "asleep"
	ReasonNotRunning      = "not_running"
	ReasonStopped         = "stopped"
	ReasonPreviousRunning = "previous_running"
	ReasonNoSuchTime      = "no_such_time"
)

// onTimeWithin is how late a fire may be and still be on time.
const onTimeWithin = time.Minute

// wakeGate is how long the worker must have been awake, without a
// break, after a sleep before it starts a fire: a short DarkWake must not
// start work and then sleep with it (S6; the value is an inference,
// remeasured when implementing step 2).
const wakeGate = 60 * time.Second

// sleepSlack is how far the wall clock may run ahead of the monotonic
// clock between two ticks before the difference is read as sleep (Go's
// monotonic clock stops in sleep; S1).
const sleepSlack = 2 * time.Second

// Fire is one schedule firing.
type Fire struct {
	Schedule  string
	Kind      string
	Scheduled time.Time
	At        time.Time
	Late      time.Duration
	Outcome   string
}

// Missed is a run of scheduled times that did not fire.
type Missed struct {
	Schedule string
	Kind     string
	Count    int
	From, To time.Time
	Reason   string
}

// Dispatcher starts what a fire starts. Step 1's only records; step 2
// starts a runbook's child (design §10.1).
type Dispatcher interface {
	// Running reports whether the schedule's previous fire is still
	// at work.
	Running(schedule string) bool
	Fire(f Fire)
}

// scheduleState is what the worker keeps per schedule across restarts.
type scheduleState struct {
	// LastEval is the wall time the schedule was last evaluated up to.
	LastEval time.Time `json:"last_eval"`
	// LastFired is the scheduled time last fired (or recorded as
	// paused or previous_running): nothing at or before it fires again,
	// so a clock set back does not fire twice.
	LastFired time.Time `json:"last_fired,omitempty"`
	// Anchor is where an interval schedule counts from until it first
	// fires: when it first appeared.
	Anchor time.Time `json:"anchor"`
}

// State is the saved schedule state, worker/schedule.json.
type State struct {
	Schedules map[string]scheduleState `json:"schedules"`
}

// LoadState reads the state file. A missing file is an empty state; an
// unreadable one is an error, so the worker says so instead of
// counting every schedule as new.
func LoadState(path string) (*State, error) {
	st := &State{Schedules: map[string]scheduleState{}}
	b, err := readSmall(path, stateCap)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if st.Schedules == nil {
		st.Schedules = map[string]scheduleState{}
	}
	return st, nil
}

// Save writes the state through a temporary file and a rename.
func (s *State) Save(path string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, b, 0o600)
}

// stateCap bounds a worker file read back: these files are the worker's
// own and small, and a larger one is not read.
const stateCap = 1 << 20

// readSmall reads a worker state file, refusing one past limit.
func readSmall(path string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, more, err := bounded.ReadAll(f, limit)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, limit)
	}
	return b, nil
}

func writeAtomic(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Scheduler decides fires from the wall clock on every tick (nagent
// ADR-0002). It is pure apart from the Dispatcher: the caller supplies
// the clocks and saves the state.
type Scheduler struct {
	Schedules []Schedule
	Loc       *time.Location
	State     *State
	Dispatch  Dispatcher
	// MissReason names why a span was missed when the scheduler itself
	// did not see it asleep — at startup, after the worker was not
	// running: stopped, asleep or not_running (design §10.4).
	MissReason func(from, to time.Time) string

	started    bool
	lastWall   time.Time
	lastMono   time.Duration
	sleptFrom  time.Time
	sleptTo    time.Time
	awakeSince time.Duration
	gated      bool
}

// Tick evaluates every schedule up to wall. mono is the monotonic time
// since the worker started; paused records fires without starting them.
// It returns what fired and what was missed, and whether the state
// changed enough to save.
func (s *Scheduler) Tick(wall time.Time, mono time.Duration, paused bool) (fires []Fire, missed []Missed, save bool) {
	wall = wall.Round(0)
	if s.started {
		if gap := wall.Sub(s.lastWall) - (mono - s.lastMono); gap > sleepSlack {
			s.sleptFrom, s.sleptTo = s.lastWall, wall
			s.awakeSince = mono
			s.gated = true
		}
	}
	s.started = true
	if s.gated && mono-s.awakeSince >= wakeGate {
		s.gated = false
	}
	prevWall := s.lastWall
	s.lastWall, s.lastMono = wall, mono

	if s.State.Schedules == nil {
		s.State.Schedules = map[string]scheduleState{}
	}
	loc := s.Loc
	if loc == nil {
		loc = time.Local
	}
	for _, sc := range s.Schedules {
		st, known := s.State.Schedules[sc.Name]
		if !known {
			// A new schedule counts from now: the time before it was
			// installed is not missed.
			s.State.Schedules[sc.Name] = scheduleState{LastEval: wall, Anchor: wall}
			save = true
			continue
		}
		from := st.LastEval
		if st.LastFired.After(from) {
			from = st.LastFired
		}
		if !wall.After(from) {
			continue // the clock went back: nothing fires twice
		}
		if s.gated {
			continue // pending until awake long enough; LastEval stays
		}
		dues, noSuch := s.dues(sc, st, from, wall, loc)
		if len(noSuch) > 0 {
			missed = append(missed, Missed{Schedule: sc.Name, Kind: KindTime, Count: len(noSuch), From: noSuch[0], To: noSuch[len(noSuch)-1], Reason: ReasonNoSuchTime})
		}
		if prevWall.IsZero() || wall.Truncate(time.Minute) != prevWall.Truncate(time.Minute) {
			save = true
		}
		st.LastEval = wall
		if len(dues) == 0 {
			s.State.Schedules[sc.Name] = st
			continue
		}
		save = true
		last := dues[len(dues)-1]
		if n := len(dues) - 1; n > 0 {
			missed = append(missed, Missed{Schedule: sc.Name, Kind: KindTime, Count: n, From: dues[0], To: dues[n-1], Reason: s.reason(dues[0], dues[n-1])})
		}
		late := wall.Sub(last)
		switch {
		case paused:
			fires = append(fires, Fire{Schedule: sc.Name, Kind: KindTime, Scheduled: last, At: wall, Late: late, Outcome: OutcomePaused})
		case s.Dispatch != nil && s.Dispatch.Running(sc.Name):
			missed = append(missed, Missed{Schedule: sc.Name, Kind: KindTime, Count: 1, From: last, To: last, Reason: ReasonPreviousRunning})
		case late > onTimeWithin && sc.NoCatchUp:
			missed = append(missed, Missed{Schedule: sc.Name, Kind: KindTime, Count: 1, From: last, To: last, Reason: s.reason(last, last)})
		default:
			out := OutcomeOnTime
			if late > onTimeWithin {
				out = OutcomeLate
			}
			f := Fire{Schedule: sc.Name, Kind: KindTime, Scheduled: last, At: wall, Late: late, Outcome: out}
			fires = append(fires, f)
			if s.Dispatch != nil {
				s.Dispatch.Fire(f)
			}
		}
		st.LastFired = last
		s.State.Schedules[sc.Name] = st
	}
	return fires, missed, save
}

// reason names why scheduled times between from and to were missed:
// asleep when this scheduler saw the sleep, otherwise what MissReason
// says (not_running by default).
func (s *Scheduler) reason(from, to time.Time) string {
	if !s.sleptFrom.IsZero() && !from.Before(s.sleptFrom) && !to.After(s.sleptTo) {
		return ReasonAsleep
	}
	if s.MissReason != nil {
		return s.MissReason(from, to)
	}
	return ReasonNotRunning
}

// intervalScanLimit bounds the interval times enumerated in one tick.
const intervalScanLimit = 100000

func (s *Scheduler) dues(sc Schedule, st scheduleState, from, to time.Time, loc *time.Location) (dues, noSuch []time.Time) {
	if sc.Cron != nil {
		d, n, _ := sc.Cron.Between(from, to, loc)
		return d, n
	}
	if sc.Every <= 0 {
		return nil, nil
	}
	base := st.LastFired
	if base.IsZero() {
		base = st.Anchor
	}
	k := int64(from.Sub(base)/sc.Every) + 1
	if k < 1 {
		k = 1
	}
	for i := 0; i < intervalScanLimit; i++ {
		t := base.Add(time.Duration(k+int64(i)) * sc.Every)
		if t.After(to) {
			break
		}
		if t.After(from) {
			dues = append(dues, t)
		}
	}
	return dues, nil
}

// Next reports each schedule's next scheduled time after wall, for the
// heartbeat and status.
func (s *Scheduler) Next(wall time.Time) map[string]time.Time {
	out := map[string]time.Time{}
	loc := s.Loc
	if loc == nil {
		loc = time.Local
	}
	for _, sc := range s.Schedules {
		st := s.State.Schedules[sc.Name]
		switch {
		case sc.Cron != nil:
			if d, _, _ := sc.Cron.Between(wall, wall.Add(400*24*time.Hour), loc); len(d) > 0 {
				out[sc.Name] = d[0]
			}
		case sc.Every > 0:
			base := st.LastFired
			if base.IsZero() {
				base = st.Anchor
			}
			if base.IsZero() {
				base = wall
			}
			k := int64(1)
			if wall.After(base) {
				k = int64(wall.Sub(base)/sc.Every) + 1
			}
			out[sc.Name] = base.Add(time.Duration(k) * sc.Every)
		}
	}
	return out
}

// SortedNames returns the schedule names in order, for stable output.
func SortedNames(m map[string]time.Time) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
