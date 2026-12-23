package worker

import (
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// LedgerCounts is what the ledger holds, as the worker last counted it
// (design §31.4).
type LedgerCounts struct {
	// Counts are the entries per state, every state named.
	Counts map[string]int `json:"counts"`
	// WaitingFor are the entries at review by whom they wait for; nil when
	// there is no runbook set to tell it by.
	WaitingFor map[string]int `json:"waiting_for"`
	// Unreadable are the entries that do not read.
	Unreadable int `json:"unreadable"`
	// Counted is the ledger's mark when it was counted.
	Counted string `json:"counted"`
}

// Limits are the day's limits of the runbook set in use.
type Limits struct {
	Tokens      int64 `json:"tokens"`
	Runs        int64 `json:"runs"`
	Evaluations int64 `json:"evaluations"`
}

// CountStates counts the entries per state, every state named.
func CountStates(all []ledger.Entry) map[string]int {
	out := map[string]int{ledger.Review: 0, ledger.Queued: 0, ledger.Running: 0, ledger.Done: 0, ledger.Failed: 0, ledger.Rejected: 0, ledger.Stopped: 0}
	for _, e := range all {
		out[e.State]++
	}
	return out
}

// CountWaiting counts the entries at review by whom they wait for.
func CountWaiting(set *runbook.Set, held func(string) bool, now time.Time, all func(yield func(ledger.Entry) bool)) map[string]int {
	if set == nil {
		return nil
	}
	out := map[string]int{WaitsForOperator: 0, WaitsForEvaluator: 0, WaitsForRetry: 0}
	for e := range all {
		if who, _ := WaitsFor(set, e, held, now); who != "" {
			out[who]++
		}
	}
	return out
}

// Viewer is implemented by a Dispatcher that keeps a ledger and a runbook
// set, for the heartbeat (design §31.4).
type Viewer interface {
	// View gives the ledger's counts, nil when it could not be counted,
	// and of the set in use how many runbooks it has and its limits, nil
	// without one.
	View(now time.Time) (*LedgerCounts, *int, *Limits)
}

var _ Viewer = (*RunbookDispatcher)(nil)

// View implements Viewer.
func (d *RunbookDispatcher) View(now time.Time) (*LedgerCounts, *int, *Limits) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var lc *LedgerCounts
	if d.listErr == "" && d.counts != nil {
		lc = &LedgerCounts{Counts: d.counts, Unreadable: d.unread, Counted: d.mark,
			WaitingFor: CountWaiting(d.set, d.setHeld, now, func(yield func(ledger.Entry) bool) {
				for _, e := range d.index {
					if !yield(e) {
						return
					}
				}
			})}
	}
	if d.set == nil {
		return lc, nil, nil
	}
	n, b := len(d.set.Runbooks), d.set.Decl.Budget
	return lc, &n, &Limits{Tokens: b.DailyTokens, Runs: int64(b.DailyRuns), Evaluations: int64(b.DailyIntake)}
}

// LedgerUnreadable is the condition of a ledger that a reader could not
// read itself.
func LedgerUnreadable(why string) Condition {
	return newCondition(CondLedgerUnreadable).saying(why)
}

// RunningRun is the run under way, as the worker's records name it.
type RunningRun struct {
	RunID, Runbook, Kind, EntryID string
	StartedAt                     time.Time
	// Usage is what it has spent, nil when it has written nothing yet.
	Usage *Usage
	// Calls are its tool calls, nil for a kind that has no tools, and when
	// there is no record that reads.
	Calls *ToolCalls
}

// ReadRunning reads the run under way, nil when the child the record names
// is not running any more: a worker that was killed leaves its record.
func ReadRunning(dir string) *RunningRun {
	var recs []childRecord
	b, err := readNoFollow(filepath.Join(dir, childrenFile), maxRecordBytes)
	if err != nil || json.Unmarshal(b, &recs) != nil || len(recs) == 0 || !ledger.ValidID(recs[0].RunID) {
		return nil
	}
	r := recs[0]
	runDir := filepath.Join(RunsDir(dir), r.RunID)
	if r.PID == 0 {
		// Recorded before it started: the child names itself.
		info, err := ReadChildInfo(runDir)
		if err != nil {
			return nil
		}
		r.PID, r.Start = info.PID, info.Start
	}
	if t, err := proctree.Snapshot(); err != nil || !t.Alive(proctree.Proc{PID: r.PID, Start: r.Start}) {
		return nil
	}
	out := &RunningRun{RunID: r.RunID, Runbook: r.Runbook, Kind: r.Kind, EntryID: r.EntryID, StartedAt: r.Start}
	if u, err := ReadUsage(runDir); err == nil {
		out.Usage = &u
	}
	if r.Kind != KindIntake {
		out.Calls = ReadToolCalls(runDir)
	}
	return out
}
