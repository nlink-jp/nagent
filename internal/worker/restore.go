package worker

// What becomes of the calls a worker left unsettled (design §27.5,
// §29.7). A call taken with inputs carries its material: it outlives a
// restart, and makes at most one run. Where a worker cannot tell whether
// it already did, it fails the call rather than start it again.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
)

// leftCall is one call found at start: what its .taken said, if it reads,
// and the state as last written, if there is one.
type leftCall struct {
	id       string
	call     *Call
	answered bool
	cs       *CallState
}

// leftCalls are the calls that did not reach an end state, oldest first.
func (d *RunbookDispatcher) leftCalls() []leftCall {
	dir := CallsDir(d.Dir)
	byID := map[string]*leftCall{}
	for _, name := range callNames(d.Dir, ".state", ".taken") {
		id, ext, _ := strings.Cut(name, ".")
		if !ValidCallID(id) || (ext != "state" && ext != "taken") {
			continue
		}
		byID[id] = &leftCall{id: id}
	}
	var out []leftCall
	for id, l := range byID {
		taken := filepath.Join(dir, id+".taken")
		if c, err := readCallFile(taken); err == nil {
			l.call = &c
		}
		s, ok, err := ReadCallState(d.Dir, id)
		switch {
		case err != nil || (ok && s.ID != id):
			if l.call == nil || len(l.call.Inputs) == 0 {
				continue
			}
			// Whether it started cannot be told: below, it fails.
			l.answered, l.cs = true, newCallState(id, *l.call)
			l.cs.Status = CallStarted
		case ok && s.Terminal():
			// It ended; a worker that died before it removed the .taken
			// leaves its inputs no longer than that.
			_ = os.Remove(taken)
			continue
		case ok:
			l.answered, l.cs = true, &s
		case l.call == nil:
			// Not a call (a directory, say, that could not be removed
			// when it was taken): not answered (design §27.4).
			_ = os.Remove(taken)
			continue
		default:
			l.cs = newCallState(id, *l.call)
		}
		out = append(out, *l)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].cs.At.Equal(out[j].cs.At) {
			return out[i].cs.At.Before(out[j].cs.At)
		}
		return out[i].id < out[j].id
	})
	return out
}

// settleCallsAtStart looks at every call the previous worker left
// unsettled. It runs after Cleanup has settled the runs.
func (d *RunbookDispatcher) settleCallsAtStart() {
	d.ensureCalls()
	left := d.leftCalls()
	var plain, first, folded []leftCall
	keys := map[string]bool{}
	for _, l := range left {
		switch {
		case l.cs.Inputs == 0:
			plain = append(plain, l)
		case l.cs.Into != "":
			folded = append(folded, l)
		default:
			first = append(first, l)
			keys[callKey(l.id)] = true
		}
	}
	for _, l := range plain {
		d.calls[l.id] = l.cs
		switch {
		case l.cs.EntryID != "":
			// Followed on the tick.
		case l.cs.Status == CallStarted && ledger.ValidID(l.cs.RunID):
			d.settleStarted(l.cs)
		default:
			// A held call, a fired discovery that never started and one
			// taken with no answer carry nothing: the caller calls again.
			d.endCalls([]string{l.id}, CallDropped, CallWorkerRestarted)
		}
	}
	if len(first)+len(folded) == 0 {
		return
	}
	entries, unread, err := d.Ledger.FindKeys(keys)
	for _, l := range first {
		d.calls[l.id] = l.cs
		e, entered := entries[callKey(l.id)]
		switch {
		case l.cs.EntryID != "":
			// Row 2: followed on the tick.
		case entered:
			// Put in, and the worker died before it said so.
			_ = d.setCalls([]string{l.id}, CallFired, "", func(s *CallState) { s.EntryID = e.ID })
		case l.answered && l.cs.Status == CallStarted:
			d.settleStarted(l.cs) // row 3
		case err != nil || madeSince(unread, l.cs.At):
			// The ledger may hold its entry and does not say.
			d.failAtStart([]string{l.id})
		case StoppedSince(d.Dir, l.cs.At):
			d.endCalls([]string{l.id}, CallDropped, CallPaused) // row 4
		case !l.answered:
			d.retaken = append(d.retaken, takenCall{id: l.id, c: *l.call, retaken: true}) // row 6
		case l.call == nil || (l.cs.Status != CallHeld && l.cs.Status != CallFired):
			d.endCalls([]string{l.id}, CallDropped, CallWorkerRestarted)
		default:
			d.holdAgain(l) // row 5
		}
	}
	for _, l := range folded {
		d.calls[l.id] = l.cs
		d.followInto(l) // row 1
	}
}

func callKey(id string) string { return KindExternal + ":" + id }

// CallTag is the tag the caller gave of the call that put an entry in, ""
// when it gave none or the call is no longer kept.
func CallTag(workerDir string, e ledger.Entry) string {
	id, ok := strings.CutPrefix(e.Key, callKey(""))
	if !ok || !e.Timed {
		return ""
	}
	s, _, err := ReadCallState(workerDir, id)
	if err != nil {
		return ""
	}
	return s.Source
}

func madeSince(ids []string, t time.Time) bool {
	for _, id := range ids {
		if ledger.MadeSince(id, t) {
			return true
		}
	}
	return false
}

// settleStarted ends a call whose run the previous worker started, from
// what the run recorded; a run with no result is not run again.
func (d *RunbookDispatcher) settleStarted(cs *CallState) {
	if ledger.ValidID(cs.RunID) {
		if res, ok, _ := ReadResult(filepath.Join(d.runsDir(), cs.RunID)); ok && res.Status == StatusDone {
			d.endCalls([]string{cs.ID}, CallDone, CallWorkerRestarted)
			return
		}
	}
	d.failAtStart([]string{cs.ID})
}

// failAtStart fails calls nothing else will report: no run of this worker
// ends with them, so the failure is recorded here (design §29.10).
func (d *RunbookDispatcher) failAtStart(ids []string) {
	for _, id := range ids {
		cs := d.calls[id]
		d.endCalls([]string{id}, CallFailed, CallWorkerRestarted)
		if ce, ok := d.Events.(CallEvents); ok && cs != nil {
			ce.TriggerCall(id, cs.Runbook, cs.Source, CallFailed, CallWorkerRestarted, cs.Inputs, cs.InputBytes)
		}
	}
}

// holdAgain puts a call back in its runbook's queue. Calls come oldest
// first, so the queue is in the order it was.
func (d *RunbookDispatcher) holdAgain(l leftCall) {
	sl := &callSlot{first: l.cs.At, ids: []string{l.id}, source: l.cs.Source, reason: l.cs.Reason, inputs: l.call.Inputs}
	if rb, ok := d.findRunbook(l.cs.Runbook); ok {
		// As the declaration takes them, to compare with the calls to
		// come; ones that no longer fit are dropped when they are to
		// start.
		if in, problem := rb.CheckInputs(l.call.Inputs); problem == nil {
			sl.inputs = in
		}
	}
	if l.cs.Status != CallHeld {
		sl.reason = CallRestarting
		_ = d.setCalls([]string{l.id}, CallHeld, CallRestarting, nil)
	}
	d.slots[l.cs.Runbook] = append(d.slots[l.cs.Runbook], sl)
}

// followInto gives a folded call what became of the one it was folded
// into: its place in the queue, its entry, or its end.
func (d *RunbookDispatcher) followInto(l leftCall) {
	id, into := l.id, l.cs.Into
	if l.cs.EntryID != "" {
		return // followed on the tick
	}
	for _, sl := range d.slots[l.cs.Runbook] {
		if sl.ids[0] == into {
			sl.ids = append(sl.ids, id)
			if l.cs.Status != CallFolded {
				_ = d.setCalls([]string{id}, CallFolded, "", nil)
			}
			return
		}
	}
	to, ok := CallState{}, false
	if cs := d.calls[into]; cs != nil {
		to, ok = *cs, true
	} else if ValidCallID(into) {
		to, ok, _ = ReadCallState(d.Dir, into)
	}
	switch {
	case ok && to.EntryID != "":
		_ = d.setCalls([]string{id}, CallFired, "", func(s *CallState) { s.Kind, s.EntryID = to.Kind, to.EntryID })
	case ok && to.Terminal() && to.Status != CallFailed:
		_ = d.setCalls([]string{id}, to.Status, to.Reason, func(s *CallState) { s.Kind, s.RunID = to.Kind, to.RunID })
	default:
		d.failAtStart([]string{id})
	}
}

// StoppedSince reports whether the operator paused or stopped the worker
// at or after t (worker/desired.log), running or not. A history that is
// there and does not read counts as if they had: what a pause drops must
// not start because the record of it was lost (design §29.7, row 4).
func StoppedSince(dir string, t time.Time) bool {
	b, err := readSmall(filepath.Join(dir, desiredHistoryFile), stateCap)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		c, ok := parseChange(lines[i])
		switch {
		case !ok:
			return true
		case c.at.Before(t):
			return false
		case c.state != Running:
			return true
		}
	}
	return false
}

// CallsLeft reports whether a call is there that a worker would take up:
// one not taken yet, or one whose end is not recorded.
func CallsLeft(dir string) bool { return len(callNames(dir, ".call", ".taken")) > 0 }

// UndoneInputs says, per runbook and reason, how many calls that carried
// inputs ended in the last day and were not done, by name: what they
// handed over is gone, and status's few recent lines do not show it. A
// refused one is left out, since its caller was told, unless the worker
// that took it ended before it answered (design §29.10).
func UndoneInputs(dir string, now time.Time) []UndoneInput {
	counts := map[UndoneInput]int{}
	for _, name := range callNames(dir, ".state") {
		id, ok := strings.CutSuffix(name, ".state")
		if !ok || !ValidCallID(id) {
			continue
		}
		s, ok, err := ReadCallState(dir, id)
		if err != nil || !ok || s.Inputs == 0 || now.Sub(s.Updated) > keepCallsFor {
			continue
		}
		switch s.Status {
		case CallDropped, CallFailed, CallStopped:
		case CallRefused:
			if !s.Retaken {
				continue
			}
		default:
			continue
		}
		counts[UndoneInput{Runbook: s.Runbook, Status: s.Status, Reason: s.Reason}]++
	}
	out := make([]UndoneInput, 0, len(counts))
	for u, n := range counts {
		u.Count = n
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b UndoneInput) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// UndoneInput is a runbook's calls with inputs that ended the same way
// without being done.
type UndoneInput struct {
	Runbook, Status, Reason string
	Count                   int
}

func (u UndoneInput) String() string {
	return fmt.Sprintf("%s ×%d", strings.TrimSpace(u.Runbook+" "+u.Status+" "+u.Reason), u.Count)
}

// JoinUndone puts them on one line.
func JoinUndone(us []UndoneInput) string {
	s := make([]string, len(us))
	for i, u := range us {
		s[i] = u.String()
	}
	return strings.Join(s, "; ")
}

// DropLeftCalls ends the calls with inputs that wait, with no worker
// running, and removes what they carried: `nagent worker uninstall` is the
// operator's word that they are not to start, and an install months later
// must not bring them back (design §29.7). What is in the ledger stays, as
// it does for every entry. The caller holds the worker's lock.
func DropLeftCalls(dir string, led *ledger.Store, events RunEvents, now func() time.Time) int {
	calls := CallsDir(dir)
	for _, name := range callNames(dir, ".call") {
		if id, ok := strings.CutSuffix(name, ".call"); ok && ValidCallID(id) {
			_ = os.Rename(filepath.Join(calls, name), filepath.Join(calls, id+".taken"))
		}
	}
	d := &RunbookDispatcher{Dir: dir, Ledger: led, Events: events, Now: now}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.settleCallsAtStart()
	n := 0
	drop := func(ids []string) {
		n += len(ids)
		d.endCalls(ids, CallDropped, CallPaused)
	}
	for _, q := range d.slots {
		for _, sl := range q {
			drop(sl.ids)
		}
	}
	for _, t := range d.retaken {
		drop([]string{t.id})
	}
	return n
}
