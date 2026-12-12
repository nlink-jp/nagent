package worker

// Calls from outside (design §27.4–§27.6; nagent ADR-0007): `nagent
// worker fire` writes worker/calls/<id>.call and signals; the worker
// takes it by renaming it to <id>.taken, judges it on the tick, and
// answers in <id>.state, which it keeps writing until the call reaches
// an end state.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// KindExternal is the trigger kind of a call from outside.
const KindExternal = "external"

// Bounds of the calls (design §27.4).
const (
	callsDirName = "calls"
	handedFile   = "handed.json"
	// MaxPendingCalls is how many calls may wait to be taken: past it
	// the caller refuses without writing.
	MaxPendingCalls = 64
	maxCallBytes    = 1 << 10
	maxStateBytes   = 4 << 10
	// A call that reached an end state is kept this long, and at most
	// keepCallStates of them; one that has not reached it after lostAfter
	// is dropped as lost.
	keepCallsFor   = 24 * time.Hour
	keepCallStates = 256
	lostAfter      = 24 * time.Hour
	// maxCallNames bounds the names of one kind kept from one read of
	// the directory; every entry is read, so a name past it is never
	// hidden by entries of another kind (design §27.17).
	maxCallNames = 1 << 16
	// staleAfter is how old a call may be when it is taken (design
	// §27.5, judgment 0): far past the caller's 10 seconds.
	staleAfter = time.Minute
)

// What a call's .state says (design §27.5, §27.7).
const (
	CallFired   = "fired"
	CallHeld    = "held"
	CallFolded  = "folded"
	CallRefused = "refused"
	CallDropped = "dropped"
	CallStarted = "started"
	CallDone    = "done"
	CallFailed  = "failed"
	CallStopped = "stopped"
)

// Why a call was refused, held or dropped (design §27.5). A runbook's
// heldReason (unconfirmed, model_set_held) and the ledger's codes
// (ledger_full, ledger_error) are used as they are, and so is
// previous_running.
const (
	CallNoSet           = "no_set"
	CallNoRunbook       = "no_runbook"
	CallDisabled        = "disabled"
	CallNotExternal     = "not_external"
	CallPaused          = "paused"
	CallBreaker         = "breaker"
	CallRestarting      = "restarting"
	CallBudget          = "budget"
	CallWaking          = "waking"
	CallMinInterval     = "min_interval"
	CallWorkerRestarted = "worker_restarted"
	CallLost            = "lost"
	CallUnreadable      = "unreadable"
	CallStale           = "stale"
	CallStartFailed     = "start_failed"
	// CallTooMany is the caller's own refusal: too many calls wait.
	CallTooMany = "too_many_calls"
)

var callIDRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

// SourceRE is the shape of a caller's tag (design §27.8): telemetry
// carries metadata only, never free text.
var SourceRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

// ErrTooManyCalls: more than MaxPendingCalls wait to be taken.
var ErrTooManyCalls = errors.New("too many calls wait for the worker")

// Call is what a caller writes: which runbook, under whose tag, when.
// It carries nothing else (RFP I-Q1).
type Call struct {
	Runbook string    `json:"runbook"`
	Source  string    `json:"source,omitempty"`
	At      time.Time `json:"at"`
}

// CallState is the worker's answer to one call, and where it went.
type CallState struct {
	ID      string    `json:"id"`
	Runbook string    `json:"runbook,omitempty"`
	Source  string    `json:"source,omitempty"`
	At      time.Time `json:"at"`
	Status  string    `json:"status"`
	Reason  string    `json:"reason,omitempty"`
	// Kind is the runbook's kind, once the call was handed to Fire.
	Kind    string    `json:"kind,omitempty"`
	RunID   string    `json:"run_id,omitempty"`
	EntryID string    `json:"entry_id,omitempty"`
	Updated time.Time `json:"updated"`
}

// Terminal reports whether the state will not change again.
func (s CallState) Terminal() bool {
	switch s.Status {
	case CallRefused, CallDropped, CallDone, CallFailed, CallStopped:
		return true
	}
	return false
}

// CallEvents is a RunEvents that records calls (trigger.call, design
// §27.8).
type CallEvents interface {
	TriggerCall(id, runbook, source, outcome, reason string)
}

// CallTaker is a Supervisor that takes calls on the tick, after the
// scheduler and before Step (design §27.5).
type CallTaker interface {
	TakeCalls(now time.Time, waking, paused, leaving bool)
}

// CallHolder is a Dispatcher that holds calls from outside, for the
// heartbeat (design §27.9).
type CallHolder interface {
	HeldCalls() []string
}

var _ CallHolder = (*RunbookDispatcher)(nil)

// CallsDir is where calls are handed over.
func CallsDir(workerDir string) string { return filepath.Join(workerDir, callsDirName) }

// ValidCallID reports whether id is the shape of a call's id.
func ValidCallID(id string) bool { return callIDRE.MatchString(id) }

// NewCallID is 16 random hexadecimal digits.
func NewCallID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// PendingCalls counts the calls not yet taken.
func PendingCalls(workerDir string) int {
	n := 0
	for _, name := range callNames(workerDir, ".call") {
		if id, ok := strings.CutSuffix(name, ".call"); ok && ValidCallID(id) {
			n++
		}
	}
	return n
}

// WriteCall hands a call to the worker (design §27.4, step 4).
func WriteCall(workerDir, id string, c Call) error {
	if !ValidCallID(id) {
		return fmt.Errorf("%q is not a call id", id)
	}
	if PendingCalls(workerDir) >= MaxPendingCalls {
		return ErrTooManyCalls
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(CallsDir(workerDir), id+".call"), b, 0o600)
}

// WithdrawCall takes back a call the worker has not taken: true when it
// was still there. Only one of this and the worker's taking succeeds.
func WithdrawCall(workerDir, id string) bool {
	if !ValidCallID(id) {
		return false
	}
	return os.Remove(filepath.Join(CallsDir(workerDir), id+".call")) == nil
}

// ReadCallState reads the worker's answer to a call: false while there
// is none.
func ReadCallState(workerDir, id string) (CallState, bool, error) {
	if !ValidCallID(id) {
		return CallState{}, false, fmt.Errorf("%q is not a call id", id)
	}
	b, err := readNoFollow(filepath.Join(CallsDir(workerDir), id+".state"), maxStateBytes)
	if errors.Is(err, os.ErrNotExist) {
		return CallState{}, false, nil
	}
	if err != nil {
		return CallState{}, false, err
	}
	var s CallState
	if err := json.Unmarshal(b, &s); err != nil {
		return CallState{}, false, err
	}
	return s, true, nil
}

// callNames are the names in the calls directory that end in one of
// suffixes, sorted. The whole directory is read, in parts.
func callNames(workerDir string, suffixes ...string) []string {
	f, err := os.Open(CallsDir(workerDir))
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var names []string
	for len(names) < maxCallNames {
		part, err := f.Readdirnames(1024)
		for _, n := range part {
			for _, s := range suffixes {
				if strings.HasSuffix(n, s) && len(names) < maxCallNames {
					names = append(names, n)
					break
				}
			}
		}
		if err != nil || len(part) == 0 {
			break
		}
	}
	sort.Strings(names)
	return names
}

// readCallFile reads a call as the worker takes it (design §27.4): by
// path without following a link, a regular file that is the one Lstat
// names, at most 1 KiB, with no field it does not know.
func readCallFile(path string) (Call, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Call{}, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return Call{}, fmt.Errorf("%s is not a regular file", path)
	}
	lst, err := os.Lstat(path)
	if err != nil || !os.SameFile(st, lst) {
		return Call{}, fmt.Errorf("%s changed while it was read", path)
	}
	b, more, err := bounded.ReadAll(f, maxCallBytes)
	if err != nil {
		return Call{}, err
	}
	if more {
		return Call{}, fmt.Errorf("%s is larger than %d bytes", path, maxCallBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var c Call
	if err := dec.Decode(&c); err != nil {
		return Call{}, err
	}
	if !runbook.ValidName(c.Runbook) || c.At.IsZero() || (c.Source != "" && !SourceRE.MatchString(c.Source)) {
		return Call{}, fmt.Errorf("%s is not a call", path)
	}
	return c, nil
}

// callSlot is one runbook's held call, and those folded into it
// (design §27.5): it lives only in the worker.
type callSlot struct {
	first  time.Time
	ids    []string
	source string
	reason string // why it is held now
}

type takenCall struct {
	id string
	c  Call
}

// takeNewCalls takes every call waiting, oldest first. A file that does
// not read as a call is recorded as refused, with no answer to write.
func (d *RunbookDispatcher) takeNewCalls() []takenCall {
	dir := CallsDir(d.Dir)
	var out []takenCall
	for _, name := range callNames(d.Dir, ".call") {
		id, ok := strings.CutSuffix(name, ".call")
		if !ok || !ValidCallID(id) {
			continue
		}
		taken := filepath.Join(dir, id+".taken")
		if err := os.Rename(filepath.Join(dir, name), taken); err != nil {
			continue // withdrawn by the caller
		}
		c, err := readCallFile(taken)
		if err != nil {
			// Not a call: not answered, and not kept (design §27.4).
			_ = os.Remove(taken)
			if ce, ok := d.Events.(CallEvents); ok {
				ce.TriggerCall(id, "", "", CallRefused, CallUnreadable)
			}
			continue
		}
		out = append(out, takenCall{id: id, c: c})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].c.At.Equal(out[j].c.At) {
			return out[i].c.At.Before(out[j].c.At)
		}
		return out[i].id < out[j].id
	})
	return out
}

// TakeCalls implements CallTaker: the held calls are looked at again,
// then the new ones judged (design §27.5). paused is the operator's
// desired state, not the breaker's.
func (d *RunbookDispatcher) TakeCalls(now time.Time, waking, paused, leaving bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ensureCalls()
	d.followCalls(now)
	names := make([]string, 0, len(d.slots))
	for name := range d.slots {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		sl := d.slots[name]
		rb, ok := d.findRunbook(name)
		if why := d.callRefusal(rb, ok, paused, leaving, now); why != "" {
			delete(d.slots, name)
			d.endCalls(sl.ids, CallDropped, why)
			continue
		}
		if why := d.callWait(rb, waking, now); why != "" {
			sl.reason = why
			continue
		}
		delete(d.slots, name)
		d.fireCalls(rb, sl, now)
	}
	for _, t := range d.takeNewCalls() {
		cs := &CallState{ID: t.id, Runbook: t.c.Runbook, Source: t.c.Source, At: t.c.At}
		d.calls[t.id] = cs
		if now.Sub(t.c.At) > staleAfter {
			// An old signal is not acted on (design §27.5, judgment 0).
			d.setCalls([]string{t.id}, CallRefused, CallStale, nil)
			continue
		}
		rb, ok := d.findRunbook(t.c.Runbook)
		if why := d.callRefusal(rb, ok, paused, leaving, now); why != "" {
			d.setCalls([]string{t.id}, CallRefused, why, nil)
			continue
		}
		if sl := d.slots[rb.Name]; sl != nil {
			sl.ids = append(sl.ids, t.id)
			d.setCalls([]string{t.id}, CallFolded, "", nil)
			continue
		}
		sl := &callSlot{first: t.c.At, ids: []string{t.id}, source: t.c.Source}
		if why := d.callWait(rb, waking, now); why != "" {
			sl.reason = why
			d.slots[rb.Name] = sl
			d.setCalls([]string{t.id}, CallHeld, why, nil)
			continue
		}
		d.fireCalls(rb, sl, now)
	}
}

// ensureCalls makes the maps a dispatcher built without Init lacks.
func (d *RunbookDispatcher) ensureCalls() {
	if d.slots == nil {
		d.slots = map[string]*callSlot{}
	}
	if d.calls == nil {
		d.calls = map[string]*CallState{}
	}
}

func (d *RunbookDispatcher) findRunbook(name string) (runbook.Runbook, bool) {
	if d.set == nil {
		return runbook.Runbook{}, false
	}
	return d.set.Find(name)
}

// callRefusal is judgments 1 to 8 of design §27.5: why the runbook
// would not start if started now, "" when nothing stops it.
func (d *RunbookDispatcher) callRefusal(rb runbook.Runbook, ok, paused, leaving bool, now time.Time) string {
	switch {
	case d.set == nil:
		return CallNoSet
	case !ok:
		return CallNoRunbook
	case rb.Disabled:
		return CallDisabled
	case !rb.External():
		return CallNotExternal
	case paused:
		return CallPaused
	case d.br.Tripped():
		return CallBreaker
	case leaving:
		return CallRestarting
	}
	if why := d.heldReason(rb); why != "" {
		return why
	}
	if d.overBudget(rb, now) {
		return CallBudget
	}
	return ""
}

// overBudget is judgment 8: the day's budget cannot start the runbook
// now (design §16.2, §17.9, J15). A record that cannot be read counts
// as spent, as Step takes it.
func (d *RunbookDispatcher) overBudget(rb runbook.Runbook, now time.Time) bool {
	b := d.set.Decl.Budget
	tokens := d.tokensToday(now)
	if tokens.Unreadable || tokens.N >= b.DailyTokens {
		return true
	}
	if runs := d.runsToday(now); runs.Unreadable || runs.N >= int64(b.DailyRuns) {
		return true
	}
	if d.set.NeverStarts(rb) {
		return true
	}
	return rb.Head.Kind == runbook.KindTask && rb.Head.Budget.TokensPerRun > b.DailyTokens-tokens.N
}

// callWait is judgment 10: why a call is held rather than started now.
func (d *RunbookDispatcher) callWait(rb runbook.Runbook, waking bool, now time.Time) string {
	switch {
	case waking:
		return CallWaking
	case d.running(rb.Name):
		return ReasonPreviousRunning
	}
	if at, ok := d.handed[rb.Name]; ok && now.Sub(at) < rb.MinInterval {
		return CallMinInterval
	}
	return ""
}

// fireCalls hands a call, or a held one and those folded into it, to
// Fire.
func (d *RunbookDispatcher) fireCalls(rb runbook.Runbook, sl *callSlot, now time.Time) {
	late := now.Sub(sl.first)
	f := Fire{Schedule: rb.Name, Kind: KindExternal, Scheduled: sl.first, At: now, Late: late, Outcome: OutcomeOnTime,
		Calls: sl.ids, Source: sl.source}
	if late > onTimeWithin {
		f.Outcome = OutcomeLate
	}
	d.fire(f)
}

// setCalls writes calls' state; one that reached an end state is no
// longer followed. The outcomes of the judgment and the drops are
// recorded as trigger.call.
func (d *RunbookDispatcher) setCalls(ids []string, status, reason string, mut func(*CallState)) {
	d.ensureCalls()
	for _, id := range ids {
		cs := d.calls[id]
		if cs == nil {
			s, ok, _ := ReadCallState(d.Dir, id)
			if !ok {
				s = CallState{ID: id}
			}
			cs = &s
		}
		if cs.Terminal() {
			// An end state is final (design §27.5): a run that goes on
			// after its call was dropped does not answer it again.
			delete(d.calls, id)
			continue
		}
		d.calls[id] = cs
		cs.Status, cs.Reason, cs.Updated = status, reason, d.now().UTC()
		if mut != nil {
			mut(cs)
		}
		if b, err := json.Marshal(cs); err == nil {
			_ = writeAtomic(filepath.Join(CallsDir(d.Dir), id+".state"), b, 0o600)
		}
		switch status {
		case CallFired, CallHeld, CallFolded, CallRefused, CallDropped:
			if ce, ok := d.Events.(CallEvents); ok {
				ce.TriggerCall(id, cs.Runbook, cs.Source, status, reason)
			}
		}
		if cs.Terminal() {
			delete(d.calls, id)
		}
	}
}

func (d *RunbookDispatcher) endCalls(ids []string, status, reason string) {
	if len(ids) > 0 {
		d.setCalls(ids, status, reason, nil)
	}
}

// endRunCalls settles the calls behind a run that ended.
func (d *RunbookDispatcher) endRunCalls(ids []string, outcome, reason string) {
	status := CallFailed
	switch {
	case outcome == StatusDone:
		status = CallDone
	case reason == ReasonInterrupted || reason == ReasonCancelled || bounce(reason):
		status = CallStopped
	}
	d.endCalls(ids, status, reason)
}

// followCalls moves the calls behind a ledger entry with the entry
// (design §27.5): started when it runs, and its end state when it
// reaches one.
func (d *RunbookDispatcher) followCalls(now time.Time) {
	entries := map[string]*ledger.Entry{}
	ids := make([]string, 0, len(d.calls))
	for id := range d.calls {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		cs := d.calls[id]
		if cs == nil || cs.EntryID == "" {
			continue
		}
		e, seen := entries[cs.EntryID]
		if !seen {
			if got, err := d.Ledger.Get(cs.EntryID); err == nil {
				e = &got
			}
			entries[cs.EntryID] = e
		}
		switch {
		case e == nil:
			if _, err := d.Ledger.Get(cs.EntryID); errors.Is(err, os.ErrNotExist) {
				// Pruned, or never written: nothing more will come of it.
				d.setCalls([]string{id}, CallDropped, CallLost, nil)
			}
		case e.Terminal():
			status := CallStopped
			switch e.State {
			case ledger.Done:
				status = CallDone
			case ledger.Failed:
				status = CallFailed
			}
			d.setCalls([]string{id}, status, e.LastReason, func(s *CallState) { s.RunID = lastRun(*e) })
		case e.State == ledger.Running && cs.Status != CallStarted:
			d.setCalls([]string{id}, CallStarted, "", func(s *CallState) { s.RunID = lastRun(*e) })
		}
	}
}

func lastRun(e ledger.Entry) string {
	if len(e.Runs) == 0 {
		return ""
	}
	return e.Runs[len(e.Runs)-1]
}

// settleCallsAtStart looks at every call the previous worker left
// unsettled (design §27.5): a held call, a fired discovery that never
// started and a call taken with no answer are dropped; a started
// discovery is settled from its run; a task's call keeps following its
// entry. It runs after Cleanup has settled the runs.
func (d *RunbookDispatcher) settleCallsAtStart() {
	d.ensureCalls()
	dir := CallsDir(d.Dir)
	names := callNames(d.Dir, ".state", ".taken")
	have := map[string]bool{}
	for _, name := range names {
		if id, ok := strings.CutSuffix(name, ".state"); ok && ValidCallID(id) {
			have[id] = true
		}
	}
	for _, name := range names {
		if id, ok := strings.CutSuffix(name, ".taken"); ok && ValidCallID(id) && !have[id] {
			c, err := readCallFile(filepath.Join(dir, name))
			if err != nil {
				// Not a call (a directory, say, that could not be
				// removed when it was taken): not answered (design
				// §27.4).
				_ = os.Remove(filepath.Join(dir, name))
				continue
			}
			cs := &CallState{ID: id, Runbook: c.Runbook, Source: c.Source, At: c.At}
			d.calls[id] = cs
			d.setCalls([]string{id}, CallDropped, CallWorkerRestarted, nil)
		}
	}
	for id := range have {
		s, ok, err := ReadCallState(d.Dir, id)
		if err != nil || !ok || s.Terminal() || s.ID != id {
			continue
		}
		d.calls[id] = &s
		switch {
		case s.EntryID != "":
			// Followed on the tick.
		case s.Status == CallStarted && ledger.ValidID(s.RunID):
			status := CallFailed
			if res, ok, _ := ReadResult(filepath.Join(d.runsDir(), s.RunID)); ok && res.Status == StatusDone {
				status = CallDone
			}
			d.setCalls([]string{id}, status, CallWorkerRestarted, nil)
		default:
			d.setCalls([]string{id}, CallDropped, CallWorkerRestarted, nil)
		}
	}
}

// pruneCalls removes the answers of calls that ended more than a day
// ago or past the newest keepCallStates, and drops as lost a call that
// has not ended after a day and that nothing follows any more (design
// §27.4, §27.5): a call still held, waiting, running or behind a ledger
// entry is never cut off by its age.
func (d *RunbookDispatcher) pruneCalls(now time.Time) {
	followed := d.followedCalls()
	for id, cs := range d.calls {
		if !cs.At.IsZero() && now.Sub(cs.At) > lostAfter && !followed[id] {
			d.setCalls([]string{id}, CallDropped, CallLost, nil)
		}
	}
	dir := CallsDir(d.Dir)
	type ended struct {
		id      string
		updated time.Time
	}
	var all []ended
	for _, name := range callNames(d.Dir, ".state") {
		id, ok := strings.CutSuffix(name, ".state")
		if !ok || !ValidCallID(id) {
			continue
		}
		s, ok, err := ReadCallState(d.Dir, id)
		if err != nil || !ok || !s.Terminal() {
			continue
		}
		all = append(all, ended{id, s.Updated})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].updated.After(all[j].updated) })
	for i, e := range all {
		if i >= keepCallStates || now.Sub(e.updated) > keepCallsFor {
			_ = os.Remove(filepath.Join(dir, e.id+".taken"))
			_ = os.Remove(filepath.Join(dir, e.id+".state"))
		}
	}
}

// followedCalls are the calls something still answers: a held slot, a
// waiting fire, the running child, or a ledger entry that still reads
// (followCalls drops one whose entry is gone; one whose entry is there
// but does not read follows nothing, and is cut off by its age).
func (d *RunbookDispatcher) followedCalls() map[string]bool {
	followed := map[string]bool{}
	for _, sl := range d.slots {
		for _, id := range sl.ids {
			followed[id] = true
		}
	}
	for _, f := range d.waiting {
		for _, id := range f.Calls {
			followed[id] = true
		}
	}
	if d.cur != nil {
		for _, id := range d.cur.calls {
			followed[id] = true
		}
	}
	for id, cs := range d.calls {
		if cs.EntryID == "" {
			continue
		}
		if _, err := d.Ledger.Get(cs.EntryID); err == nil {
			followed[id] = true
		}
	}
	return followed
}

// markHanded records when a runbook was last handed to Fire, which
// min_interval counts from (design §27.5): wall time, kept across a
// restart, apart from schedule.json.
func (d *RunbookDispatcher) markHanded(name string, at time.Time) {
	if d.handed == nil {
		d.handed = map[string]time.Time{}
	}
	d.handed[name] = at.UTC()
	d.saveHanded()
}

func (d *RunbookDispatcher) saveHanded() {
	if b, err := json.Marshal(d.handed); err == nil {
		_ = writeAtomic(filepath.Join(d.Dir, handedFile), b, 0o600)
	}
}

// loadHanded reads worker/handed.json; a file that cannot be read
// counts nothing as handed.
func (d *RunbookDispatcher) loadHanded() {
	d.handed = map[string]time.Time{}
	if b, err := readNoFollow(filepath.Join(d.Dir, handedFile), stateCap); err == nil {
		_ = json.Unmarshal(b, &d.handed)
	}
}

// pruneHanded forgets the runbooks the set no longer has.
func (d *RunbookDispatcher) pruneHanded(set *runbook.Set) {
	changed := false
	for name := range d.handed {
		if _, ok := set.Find(name); !ok {
			delete(d.handed, name)
			changed = true
		}
	}
	if changed {
		d.saveHanded()
	}
}

// HeldCalls says, per runbook, the calls it holds, for the heartbeat
// and status (design §27.9).
func (d *RunbookDispatcher) HeldCalls() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	names := make([]string, 0, len(d.slots))
	for name := range d.slots {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, name := range names {
		sl := d.slots[name]
		out = append(out, fmt.Sprintf("%s (%s, %d call(s))", name, sl.reason, len(sl.ids)))
	}
	return out
}
