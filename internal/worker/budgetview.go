package worker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
)

// What `nagent worker status` and the /worker screen read of the budget
// (design §16.6). Read only: nothing here writes.

// DayView is one of the day's counts as a reader sees it.
type DayView struct {
	N int64
	// Unreadable: the count is not known today; N may stand in for it.
	Unreadable bool
}

// ReadDayCounts reads the day's tokens, runs and evaluations.
func ReadDayCounts(dir string, now time.Time) (tokens, runs, intake DayView) {
	v := func(file, key string) DayView {
		c := readDayCount(filepath.Join(dir, file), key, now)
		return DayView{N: c.N, Unreadable: c.Unreadable || c.Taken}
	}
	return v(tokensTodayFile, "tokens"), v(runsTodayFile, "runs"), v(intakeTodayFile, "runs")
}

// RunningUsage is what the child running now has spent so far.
func RunningUsage(dir string) (Usage, bool) {
	var recs []childRecord
	b, err := readNoFollow(filepath.Join(dir, childrenFile), maxRecordBytes)
	if err != nil || json.Unmarshal(b, &recs) != nil || len(recs) == 0 || !ledger.ValidID(recs[0].RunID) {
		return Usage{}, false
	}
	u, err := ReadUsage(filepath.Join(RunsDir(dir), recs[0].RunID))
	return u, err == nil
}

// PastRun is one run's record as status reads it: its usage when the
// meter wrote one, otherwise what names its transcript.
type PastRun struct {
	RunID, Runbook, Kind, Project, SessionID string
	Usage                                    Usage
	HasUsage                                 bool
}

// RecentRuns reads the newest runs' records, at most max of them.
func RecentRuns(dir string, max int) []PastRun {
	f, err := os.Open(RunsDir(dir))
	if err != nil {
		return nil
	}
	names, _ := f.Readdirnames(MaxRuns * 2)
	_ = f.Close()
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	var out []PastRun
	for _, id := range names {
		if len(out) >= max {
			break
		}
		if !ledger.ValidID(id) {
			continue
		}
		runDir := filepath.Join(RunsDir(dir), id)
		r := PastRun{RunID: id}
		if u, err := ReadUsage(runDir); err == nil {
			r.Usage, r.HasUsage, r.Runbook, r.Kind = u, true, u.Runbook, u.Kind
		}
		if r.Runbook == "" {
			// A run from before the meter: its spec names it.
			var spec struct {
				Runbook string `json:"runbook"`
				Kind    string `json:"kind"`
				Project string `json:"project"`
			}
			if b, err := readNoFollow(filepath.Join(runDir, SpecFile), maxSpecBytes); err == nil && json.Unmarshal(b, &spec) == nil {
				r.Runbook, r.Kind, r.Project = spec.Runbook, spec.Kind, spec.Project
			}
		}
		if info, err := ReadChildInfo(runDir); err == nil {
			r.SessionID = info.SessionID
		}
		if r.Runbook == "" || r.Kind == KindIntake {
			continue
		}
		out = append(out, r)
	}
	return out
}
