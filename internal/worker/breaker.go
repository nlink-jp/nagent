package worker

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// The breaker (design §16.3): each runbook's failures in a row are
// counted, and when one runbook's count reaches the limit the whole
// worker holds as paused until `nagent worker resume`. Only the worker
// writes breaker.json; resume leaves a request the worker reads.

const (
	breakerFile      = "breaker.json"
	breakerResetFile = "breaker-reset"
	// DefaultBreakerConsecutive is [breaker] consecutive when left out.
	DefaultBreakerConsecutive = 3
	maxBreakerBytes           = 256 << 10
)

// Strike is one counted end of a run.
type Strike struct {
	At      time.Time `json:"at"`
	RunID   string    `json:"run_id"`
	Reason  string    `json:"reason"`
	Denials int       `json:"denials,omitempty"`
}

// BreakerCount is one runbook's failures in a row.
type BreakerCount struct {
	Count   int      `json:"count"`
	Strikes []Strike `json:"strikes,omitempty"`
}

// BreakerState is breaker.json.
type BreakerState struct {
	Runbooks  map[string]*BreakerCount `json:"runbooks,omitempty"`
	TrippedAt time.Time                `json:"tripped_at,omitzero"`
	TrippedBy string                   `json:"tripped_by,omitempty"`
	// Unreadable says the file could not be read: the worker holds as
	// tripped (failing closed) until resume clears it. Never written.
	Unreadable bool `json:"-"`
}

// Tripped says whether the breaker holds the worker.
func (b BreakerState) Tripped() bool { return !b.TrippedAt.IsZero() || b.Unreadable }

// ReadBreaker reads breaker.json; a missing file is a breaker at rest.
func ReadBreaker(dir string) BreakerState {
	raw, err := readNoFollow(filepath.Join(dir, breakerFile), maxBreakerBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return BreakerState{}
	}
	var b BreakerState
	if err != nil || json.Unmarshal(raw, &b) != nil {
		return BreakerState{Unreadable: true}
	}
	for _, c := range b.Runbooks {
		if c == nil || c.Count < 0 {
			return BreakerState{Unreadable: true}
		}
	}
	return b
}

func writeBreaker(dir string, b BreakerState) error {
	raw, _ := json.Marshal(b)
	return writeAtomic(filepath.Join(dir, breakerFile), raw, 0o600)
}

// RequestBreakerReset leaves the request resume makes: the worker clears
// the breaker when it reads it, on its next tick or SIGUSR1, or when it
// next starts.
func RequestBreakerReset(dir string, now time.Time) error {
	return writeAtomic(filepath.Join(dir, breakerResetFile), []byte(now.UTC().Format(time.RFC3339)), 0o600)
}

// The ends of a run the breaker counts as failures (design §16.3).
var breakerCounts = map[string]bool{
	"reported_failed": true, ReasonNoResult: true, ReasonAwakeCap: true, "max_turns": true,
	ReasonTokenCap: true, ReasonUnmetered: true, "start_failed": true,
}

// ... and the ends it neither counts nor resets on: what the operator or
// the worker stopped, a bounce, the day's remainder.
var breakerIgnores = map[string]bool{
	ReasonCancelled: true, ReasonInterrupted: true, ledger.ReasonWorkerRestarted: true,
	ReasonModelSetMissing: true, ReasonModelSetChanged: true, ReasonMCPChanged: true,
	ReasonDailyTokens: true,
}

// breakerVerdict says what one run's end does to its runbook's count:
// "count", "reset" or "" (neither). An exit code counts; a reason not
// known counts too, since child.json can be rewritten (failing closed).
func breakerVerdict(outcome, reason string, denials int, binaryMissing bool) string {
	switch {
	case outcome == StatusDone && denials == 0:
		return "reset"
	case outcome == StatusDone:
		return "count"
	case reason == "start_failed" && binaryMissing:
		// The binary is being swapped (design §10.9): not the run's fault.
		return ""
	case breakerIgnores[reason]:
		return ""
	}
	// A failure (breakerCounts, an exit code) or a reason not known.
	return "count"
}

// strike settles one run's end against the breaker and says whether it
// tripped now.
func (d *RunbookDispatcher) strike(rb, runID, outcome, reason string, denials int) bool {
	verdict := breakerVerdict(outcome, reason, denials, d.binaryMissing())
	if verdict == "" || d.set == nil {
		return false
	}
	b := d.br
	if b.Runbooks == nil {
		b.Runbooks = map[string]*BreakerCount{}
	}
	c := b.Runbooks[rb]
	if c == nil {
		c = &BreakerCount{}
		b.Runbooks[rb] = c
	}
	if verdict == "reset" {
		if c.Count == 0 {
			return false
		}
		c.Count, c.Strikes = 0, nil
		d.breakerEvent(rb, 0, "success", false)
	} else {
		if reason == "" {
			reason = "denied"
		}
		c.Count++
		// At most [breaker] consecutive strikes (20 at most) gather: at
		// the limit the worker holds and no run ends until resume.
		c.Strikes = append(c.Strikes, Strike{At: d.now().UTC(), RunID: runID, Reason: reason, Denials: denials})
		d.breakerEvent(rb, c.Count, reason, false)
	}
	tripped := false
	if !b.Tripped() && c.Count >= d.breakerLimit() {
		b.TrippedAt, b.TrippedBy, tripped = d.now().UTC(), rb, true
		d.breakerChange = "tripped"
		d.breakerEvent(rb, c.Count, reason, true)
		d.notify(Notice{Kind: NotifyBreaker, Runbook: rb, Reason: reason})
	}
	d.br = b
	_ = writeBreaker(d.Dir, b)
	return tripped
}

func (d *RunbookDispatcher) breakerLimit() int {
	if d.set != nil && d.set.Decl.Breaker.Consecutive > 0 {
		return d.set.Decl.Breaker.Consecutive
	}
	return DefaultBreakerConsecutive
}

func (d *RunbookDispatcher) binaryMissing() bool { return d.binMissing }

func (d *RunbookDispatcher) breakerEvent(rb string, count int, reason string, tripped bool) {
	if d.Events == nil {
		return
	}
	if be, ok := d.Events.(BreakerEvents); ok {
		be.BreakerState(rb, count, d.breakerLimit(), reason, tripped)
	}
}

// BreakerEvents is implemented by RunEvents that record the breaker's
// changes (design §16.7).
type BreakerEvents interface {
	BreakerState(runbook string, count, limit int, reason string, tripped bool)
}

// BreakerHolder is implemented by a Dispatcher with a breaker: on each
// tick it takes a pending reset, and says whether the worker is held and
// what changed since the last tick ("tripped", "cleared" or "").
type BreakerHolder interface {
	BreakerTick() (tripped bool, change string)
}

var _ BreakerHolder = (*RunbookDispatcher)(nil)

// BreakerTick implements BreakerHolder.
func (d *RunbookDispatcher) BreakerTick() (bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	reset := filepath.Join(d.Dir, breakerResetFile)
	if _, err := os.Lstat(reset); err == nil {
		was := d.br.Tripped()
		d.br = BreakerState{}
		_ = writeBreaker(d.Dir, d.br)
		_ = os.Remove(reset)
		if was {
			if d.breakerChange == "tripped" {
				// A trip worker.state has not said yet — a restart held
				// from before, with resume asked while it was down: it
				// never held, so worker.state says nothing (pre-release
				// pass 2, L4). breaker.state still records both.
				d.breakerChange = ""
			} else {
				d.breakerChange = "cleared"
			}
			d.breakerEvent("", 0, "resume", false)
		}
	}
	change := d.breakerChange
	d.breakerChange = ""
	return d.br.Tripped(), change
}

// breakerNotes is what the heartbeat says of the breaker: a trip first,
// then each runbook short of one.
func (d *RunbookDispatcher) breakerNotes() []Condition {
	return breakerConditions(d.br, num(d.breakerLimit()))
}

// breakerConditions are the breaker's, which a reader of breaker.json can
// tell without the worker; limit is nil when it is not known.
func breakerConditions(b BreakerState, limit *int64) []Condition {
	var out []Condition
	switch {
	case b.Unreadable:
		out = append(out, newCondition(CondBreakerUnreadable))
	case b.Tripped():
		c := newCondition(CondBreakerTripped).on(SubjectRunbook, b.TrippedBy)
		v := Values{Limit: limit}
		if n := b.Runbooks[b.TrippedBy]; n != nil {
			v.Failures = n.Strikes
		}
		c.Since = b.TrippedAt.UTC()
		out = append(out, c.with(v))
	}
	for _, n := range sortedNames(b.Runbooks) {
		if c := b.Runbooks[n]; c.Count > 0 && (!b.Tripped() || n != b.TrippedBy) {
			out = append(out, newCondition(CondFailuresInARow).on(SubjectRunbook, n).with(Values{Count: num(c.Count), Limit: limit}))
		}
	}
	return out
}

// pruneBreaker drops the counts of runbooks no longer in the set.
func (d *RunbookDispatcher) pruneBreaker(set *runbook.Set) {
	changed := false
	for n := range d.br.Runbooks {
		if _, ok := set.Find(n); !ok {
			delete(d.br.Runbooks, n)
			changed = true
		}
	}
	if changed {
		_ = writeBreaker(d.Dir, d.br)
	}
}
