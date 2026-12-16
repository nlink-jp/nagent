package worker

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
)

// The states the operator can want (design §10.3).
const (
	Running = "running"
	Paused  = "paused"
	Stopped = "stopped"
)

// Files in the worker's directory under the state root.
const (
	desiredFile        = "desired"
	desiredHistoryFile = "desired.log"
	scheduleFile       = "schedule.json"
	heartbeatFile      = "heartbeat"
	lockFile           = "lock"
	childrenFile       = "children"
)

// desiredHistoryKept bounds the history of desired states: enough to
// name why a span was missed, never growing without end.
const desiredHistoryKept = 200

// Desired is what worker/desired says, and whether it could be read.
// When it cannot — missing, empty, an unknown word, unreadable — the
// worker behaves as paused and says so: it never falls to the side of
// starting work (design §10.3).
type Desired struct {
	State    string
	Readable bool
	Problem  string // why it could not be read
}

// ReadDesired reads worker/desired.
func ReadDesired(dir string) Desired {
	b, err := readSmall(filepath.Join(dir, desiredFile), 64)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Desired{State: Paused, Problem: "worker/desired is missing"}
	case err != nil:
		return Desired{State: Paused, Problem: "worker/desired cannot be read: " + err.Error()}
	}
	w := strings.TrimSpace(string(b))
	switch w {
	case Running, Paused, Stopped:
		return Desired{State: w, Readable: true}
	case "":
		return Desired{State: Paused, Problem: "worker/desired is empty"}
	}
	return Desired{State: Paused, Problem: fmt.Sprintf("worker/desired says %q, which is not running, paused or stopped", w)}
}

// WriteDesired sets the desired state and records when it was set, so a
// span missed while stopped can be told apart (design §10.4).
func WriteDesired(dir, state string, now time.Time) error {
	switch state {
	case Running, Paused, Stopped:
	default:
		return fmt.Errorf("unknown desired state %q", state)
	}
	if err := writeAtomic(filepath.Join(dir, desiredFile), []byte(state+"\n"), 0o600); err != nil {
		return err
	}
	return appendHistory(filepath.Join(dir, desiredHistoryFile), now, state)
}

func appendHistory(path string, now time.Time, state string) error {
	// To the nanosecond: a call made just before a pause is told from one
	// made just after (StoppedSince).
	line := now.UTC().Format(time.RFC3339Nano) + " " + state + "\n"
	old, err := readSmall(path, stateCap)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		old = nil // a damaged history is replaced, not trusted
	}
	lines := strings.SplitAfter(string(old), "\n")
	var kept []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			kept = append(kept, l)
		}
	}
	kept = append(kept, line)
	if n := len(kept) - desiredHistoryKept; n > 0 {
		kept = kept[n:]
	}
	return writeAtomic(path, []byte(strings.Join(kept, "")), 0o600)
}

// change is one entry of the desired-state history.
type change struct {
	at    time.Time
	state string
}

// DesiredHistory is the record of desired states over time.
type DesiredHistory []change

// ReadDesiredHistory reads worker/desired.log; lines it cannot read are
// skipped.
func ReadDesiredHistory(dir string) DesiredHistory {
	b, err := readSmall(filepath.Join(dir, desiredHistoryFile), stateCap)
	if err != nil {
		return nil
	}
	var h DesiredHistory
	for _, line := range strings.Split(string(b), "\n") {
		if c, ok := parseChange(line); ok {
			h = append(h, c)
		}
	}
	return h
}

func parseChange(line string) (change, bool) {
	ts, st, ok := strings.Cut(strings.TrimSpace(line), " ")
	t, err := time.Parse(time.RFC3339, ts)
	return change{at: t, state: st}, ok && err == nil
}

// MostlyStopped reports whether the desired state was stopped for at
// least half of [from, to]: a missed span is one record, and it is named
// stopped when stopping is what kept most of it from firing (second
// review — any stop at all named a three-day logout stopped). A span of
// one instant is stopped if it was stopped then.
func (h DesiredHistory) MostlyStopped(from, to time.Time) bool {
	if !to.After(from) {
		s, ok := h.StateAt(from)
		return ok && s == Stopped
	}
	state, _ := h.StateAt(from)
	cur := from
	var stopped time.Duration
	for _, c := range h {
		if !c.at.After(from) {
			continue
		}
		if c.at.After(to) {
			break
		}
		if state == Stopped {
			stopped += c.at.Sub(cur)
		}
		state, cur = c.state, c.at
	}
	if state == Stopped {
		stopped += to.Sub(cur)
	}
	return stopped*2 >= to.Sub(from)
}

// StateAt is the desired state in effect at t, and whether the history
// covers it.
func (h DesiredHistory) StateAt(t time.Time) (string, bool) {
	state, known := "", false
	for _, c := range h {
		if c.at.After(t) {
			break
		}
		state, known = c.state, true
	}
	return state, known
}
