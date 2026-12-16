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
	// Kind is the trigger kind its fires and misses are reported under:
	// time, or discovery for a discovery runbook (design §11.13).
	Kind string
}

func (sc Schedule) kind() string {
	if sc.Kind != "" {
		return sc.Kind
	}
	return KindTime
}

// Kind is the trigger kind telemetry names (RFP §2); step 2 adds state
// and discovery triggers.
const (
	KindTime      = "time"
	KindDiscovery = "discovery"
	KindState     = "state"
)

// Waking reports whether the wake gate holds: the worker woke, or
// started just after a wake, less than wakeGate ago (design §27.6).
func (s *Scheduler) Waking() bool { return s.gated }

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
	// ReasonClockChanged: the wall clock ran ahead of the monotonic one
	// but the kernel did not sleep — the clock was set forward
	// (pre-release review).
	ReasonClockChanged = "clock_changed"
)

// MinEvery is the shortest interval a schedule may have.
const MinEvery = time.Minute

// Validate reports a schedule the scheduler cannot keep.
func (s Schedule) Validate() error {
	switch {
	case s.Name == "":
		return fmt.Errorf("a schedule needs a name")
	case (s.Cron == nil) == (s.Every == 0):
		return fmt.Errorf("schedule %s: give either a cron expression or an interval", s.Name)
	case s.Cron == nil && s.Every < MinEvery:
		return fmt.Errorf("schedule %s: the interval %s is shorter than %s", s.Name, s.Every, MinEvery)
	}
	return nil
}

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
	// Calls are the calls from outside behind a fire of kind external,
	// a held one's folded calls included, and Source the first one's
	// tag (design §27.5); empty for any other fire.
	Calls  []string
	Source string
	// Inputs are the values the calls handed over, as the declaration
	// takes them (design §29.6); empty for any other fire.
	Inputs map[string]string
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

// HeldReporter is a Dispatcher that can say why a schedule's fire would
// be held: asked before Running, so a held runbook's misses say why
// rather than previous_running (design §14.13.2, V6).
type HeldReporter interface {
	HeldReason(schedule string) string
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
	return write(path, b, mode, false)
}

// writeSynced is writeAtomic that returns once the bytes and the name are
// on the disk, for a record that must outlive a power loss.
func writeSynced(path string, b []byte, mode os.FileMode) error {
	return write(path, b, mode, true)
}

func write(path string, b []byte, mode os.FileMode, sync bool) error {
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
	if sync {
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil || !sync {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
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
	// Slept confirms with the kernel that the machine slept between two
	// wall times; without it a gap the clocks show is taken for sleep.
	Slept func(from, to time.Time) bool
	// GateAtStart holds fires for the wake gate from the first tick: the
	// worker started just after a wake, as in a DarkWake (S6).
	GateAtStart bool
	// Behind is how far the wall clock is behind the latest time a
	// schedule already reached (a clock set back): nothing fires until
	// it catches up, and the worker says so.
	Behind time.Duration

	started    bool
	lastWall   time.Time
	lastMono   time.Duration
	sleptFrom  time.Time
	sleptTo    time.Time
	gapReason  string
	awakeSince time.Duration
	gated      bool
	heldSince  time.Time // wall time the wake gate began holding fires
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
			s.gapReason = ReasonAsleep
			if s.Slept != nil && !s.Slept(s.lastWall, wall) {
				s.gapReason = ReasonClockChanged
			}
			s.awakeSince = mono
			s.gated = true
			s.heldSince = s.lastWall
		}
	} else if s.GateAtStart {
		s.awakeSince = mono
		s.gated = true
		s.heldSince = wall
	}
	s.started = true
	releasing := false
	if s.gated && mono-s.awakeSince >= wakeGate {
		s.gated = false
		releasing = true
	}
	s.Behind = 0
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
			// The clock went back: nothing fires twice, and the worker
			// says how long the schedules wait.
			if b := from.Sub(wall); b > time.Minute && b > s.Behind {
				s.Behind = b
			}
			continue
		}
		if sc.Validate() != nil {
			continue
		}
		if s.gated {
			continue // pending until awake long enough; LastEval stays
		}
		dues, noSuch, more := s.dues(sc, st, from, wall, loc)
		if more {
			// A long outage: count this chunk as missed and carry on from
			// its end on the next tick, so every time is counted and the
			// catch-up is the latest one (pre-release review).
			if len(noSuch) > 0 {
				missed = append(missed, Missed{Schedule: sc.Name, Kind: sc.kind(), Count: len(noSuch), From: noSuch[0], To: noSuch[len(noSuch)-1], Reason: ReasonNoSuchTime})
			}
			missed = append(missed, Missed{Schedule: sc.Name, Kind: sc.kind(), Count: len(dues), From: dues[0], To: dues[len(dues)-1], Reason: s.reason(dues[0], dues[len(dues)-1])})
			st.LastEval = dues[len(dues)-1]
			s.State.Schedules[sc.Name] = st
			save = true
			continue
		}
		if len(noSuch) > 0 {
			missed = append(missed, Missed{Schedule: sc.Name, Kind: sc.kind(), Count: len(noSuch), From: noSuch[0], To: noSuch[len(noSuch)-1], Reason: ReasonNoSuchTime})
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
			missed = append(missed, Missed{Schedule: sc.Name, Kind: sc.kind(), Count: n, From: dues[0], To: dues[n-1], Reason: s.reason(dues[0], dues[n-1])})
		}
		late := wall.Sub(last)
		// A fire the wake gate held is late however near its time it now
		// is (design §10.4).
		held := releasing && !s.heldSince.IsZero() && !last.Before(s.heldSince)
		// Why the runbook is held, asked once (pre-release pass 2, #9).
		holds := s.heldReason(sc.Name)
		switch {
		case paused:
			fires = append(fires, Fire{Schedule: sc.Name, Kind: sc.kind(), Scheduled: last, At: wall, Late: late, Outcome: OutcomePaused})
		case holds != "":
			missed = append(missed, Missed{Schedule: sc.Name, Kind: sc.kind(), Count: 1, From: last, To: last, Reason: holds})
		case s.Dispatch != nil && s.Dispatch.Running(sc.Name):
			missed = append(missed, Missed{Schedule: sc.Name, Kind: sc.kind(), Count: 1, From: last, To: last, Reason: ReasonPreviousRunning})
		case late > onTimeWithin && sc.NoCatchUp:
			missed = append(missed, Missed{Schedule: sc.Name, Kind: sc.kind(), Count: 1, From: last, To: last, Reason: s.reason(last, last)})
		default:
			out := OutcomeOnTime
			if late > onTimeWithin || held {
				out = OutcomeLate
			}
			f := Fire{Schedule: sc.Name, Kind: sc.kind(), Scheduled: last, At: wall, Late: late, Outcome: out}
			fires = append(fires, f)
			if s.Dispatch != nil {
				s.Dispatch.Fire(f)
			}
		}
		st.LastFired = last
		s.State.Schedules[sc.Name] = st
	}
	if releasing {
		s.heldSince = time.Time{}
	}
	return fires, missed, save
}

func (s *Scheduler) heldReason(name string) string {
	if h, ok := s.Dispatch.(HeldReporter); ok {
		return h.HeldReason(name)
	}
	return ""
}

// reason names why scheduled times between from and to were missed:
// asleep when this scheduler saw the sleep, otherwise what MissReason
// says (not_running by default).
func (s *Scheduler) reason(from, to time.Time) string {
	if !s.sleptFrom.IsZero() && !from.Before(s.sleptFrom) && !to.After(s.sleptTo) {
		return s.gapReason
	}
	if s.MissReason != nil {
		return s.MissReason(from, to)
	}
	return ReasonNotRunning
}

// intervalScanLimit bounds the interval times enumerated in one tick.
const intervalScanLimit = 100000

func (s *Scheduler) dues(sc Schedule, st scheduleState, from, to time.Time, loc *time.Location) (dues, noSuch []time.Time, more bool) {
	if sc.Cron != nil {
		return sc.Cron.Between(from, to, loc)
	}
	if sc.Every <= 0 {
		return nil, nil, false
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
			return dues, nil, false
		}
		if t.After(from) {
			dues = append(dues, t)
		}
	}
	return dues, nil, len(dues) > 0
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
		if sc.Validate() != nil {
			continue
		}
		st := s.State.Schedules[sc.Name]
		switch {
		case sc.Cron != nil:
			if n, ok := sc.Cron.Next(wall, loc); ok {
				out[sc.Name] = n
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
