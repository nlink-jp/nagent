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
	"maps"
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
	// maxCallBytes holds 16 KiB of inputs however JSON escapes them
	// (design §29.5).
	maxCallBytes  = 128 << 10
	maxStateBytes = 4 << 10
	// MaxHeldInputs is how many held calls with inputs one runbook may
	// have waiting (design §29.6).
	MaxHeldInputs = 32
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
// (ReasonLedgerFull, ReasonLedgerError) are used as they are, and so is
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
	// CallTooManyHeld: MaxHeldInputs calls with inputs already wait for
	// this runbook. A value that does not fit its declaration is refused
	// with runbook.InputUndeclared and the like (design §29.4).
	CallTooManyHeld = "too_many_held"
	// CallTooMany is the caller's own refusal: too many calls wait.
	CallTooMany = "too_many_calls"
)

var callIDRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

// SourceRE is the shape of a caller's tag (design §27.8): telemetry
// carries metadata only, never free text.
var SourceRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

// ErrTooManyCalls: more than MaxPendingCalls wait to be taken.
var ErrTooManyCalls = errors.New("too many calls wait for the worker — try again later; `nagent worker status` shows what waits")

// Call is what a caller writes: which runbook, under whose tag, when, and
// the inputs the runbook declares (RFP addendum K). A call without inputs
// is written as it was before there were any.
type Call struct {
	Runbook string            `json:"runbook"`
	Source  string            `json:"source,omitempty"`
	At      time.Time         `json:"at"`
	Inputs  map[string]string `json:"inputs,omitempty"`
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
	// Inputs is how many inputs the call carried and InputBytes how large
	// they were together: never a name or a value.
	Inputs     int `json:"inputs,omitempty"`
	InputBytes int `json:"input_bytes,omitempty"`
	// Retaken: judged by a worker after the one that took it, when its
	// caller may have gone without an answer (design §29.10).
	Retaken bool `json:"retaken,omitempty"`
	// Into is the call a folded one was folded into, kept once it starts
	// with it (design §29.7, row 1).
	Into string `json:"into,omitempty"`
	// unsaved: the state as it is now is not on disk.
	unsaved bool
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
// §27.8). inputs is how many inputs the call carried and inputBytes how
// large they were together, never a name or a value (design §29.12).
type CallEvents interface {
	TriggerCall(id, runbook, source, outcome, reason string, inputs, inputBytes int)
}

// CallTaker is a Supervisor that takes calls on the tick, after the
// scheduler and before Step (design §27.5).
type CallTaker interface {
	TakeCalls(now time.Time, waking, paused, leaving bool)
}

// CallHolder is a Dispatcher that holds calls from outside, for the
// heartbeat (design §27.9).
type CallHolder interface {
	HeldCalls() []HeldCall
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
// names, at most maxCallBytes, with no field it does not know.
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

// callSlot is one held call, and those folded into it because their inputs
// are the same (design §27.5, §29.6). It lives in the worker; one with
// inputs is made again from its .taken after a restart (§29.7).
type callSlot struct {
	first  time.Time
	ids    []string
	source string
	reason string // why it is held now
	inputs map[string]string
	// front: it has come to the front of its queue; handed is the
	// runbook's last start then, which min_interval counts from.
	front     bool
	handed    time.Time
	wasHanded bool
}

type takenCall struct {
	id string
	c  Call
	// retaken: the last worker took it and did not judge it.
	retaken bool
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
				ce.TriggerCall(id, "", "", CallRefused, CallUnreadable, 0, 0)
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
// then the new ones judged (design §27.5, §29.6). paused is the operator's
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
		d.lookAtHeld(name, now, waking, paused, leaving)
	}
	// What the last worker took and did not judge comes before what is
	// taken now (design §29.7, row 6).
	taken := append(d.retaken, d.takeNewCalls()...)
	d.retaken = nil
	for _, t := range taken {
		d.judgeCall(t, now, waking, paused, leaving)
	}
}

// lookAtHeld looks at one runbook's held calls again: whether one is
// dropped is asked of each, whether one starts of the first alone (design
// §29.6).
func (d *RunbookDispatcher) lookAtHeld(name string, now time.Time, waking, paused, leaving bool) {
	rb, ok := d.findRunbook(name)
	var kept []*callSlot
	var waits []string
	for _, sl := range d.slots[name] {
		drop, wait := d.heldFate(rb, ok, sl, paused, leaving, now)
		if drop == "" && StoppedSince(d.Dir, sl.first) {
			// Paused and resumed between two looks: paused says only what
			// holds now, and the rest was not to start (design §29.6).
			drop = CallPaused
		}
		if drop != "" {
			d.endCalls(sl.ids, CallDropped, drop)
			continue
		}
		kept, waits = append(kept, sl), append(waits, wait)
	}
	d.setSlots(name, kept)
	// At most one is handed on: the runbook is running then, and the next
	// one, at the front now, waits from that start on (design §29.6).
	for i, sl := range kept {
		why := waits[i]
		if why == "" {
			why = d.callWait(rb, sl, waking, now)
		}
		if why == "" {
			why = d.fireCalls(rb, sl, now)
		}
		if why != "" {
			sl.reason = why
			return
		}
		d.setSlots(name, kept[i+1:])
	}
}

// setSlots keeps a runbook's queue, or forgets one that is empty.
func (d *RunbookDispatcher) setSlots(name string, q []*callSlot) {
	if len(q) == 0 {
		delete(d.slots, name)
		return
	}
	d.slots[name] = q
}

// judgeCall judges one call just taken (design §27.5, §29.6).
func (d *RunbookDispatcher) judgeCall(t takenCall, now time.Time, waking, paused, leaving bool) {
	d.calls[t.id] = newCallState(t.id, t.c)
	d.calls[t.id].Retaken = t.retaken
	refuse := func(why string) { d.endCalls([]string{t.id}, CallRefused, why) }
	if now.Sub(t.c.At) > staleAfter {
		// An old signal is not acted on (design §27.5, judgment 0).
		refuse(CallStale)
		return
	}
	rb, ok := d.findRunbook(t.c.Runbook)
	if why := d.callRefusal(rb, ok, paused, leaving); why != "" {
		refuse(why)
		return
	}
	inputs, problem := rb.CheckInputs(t.c.Inputs)
	if problem != nil {
		refuse(problem.Code)
		return
	}
	if d.overBudget(rb, now) {
		refuse(CallBudget)
		return
	}
	q := d.slots[rb.Name]
	withInputs := 0
	for _, sl := range q {
		if maps.Equal(sl.inputs, inputs) {
			sl.ids = append(sl.ids, t.id)
			_ = d.setCalls([]string{t.id}, CallFolded, "", func(s *CallState) { s.Into = sl.ids[0] })
			return
		}
		if len(sl.inputs) > 0 {
			withInputs++
		}
	}
	if len(inputs) > 0 && withInputs >= MaxHeldInputs {
		refuse(CallTooManyHeld)
		return
	}
	sl := &callSlot{first: t.c.At, ids: []string{t.id}, source: t.c.Source, inputs: inputs}
	why := ""
	if len(q) > 0 {
		// Behind the ones that came first, whatever they wait for.
		if why = d.callWait(rb, nil, waking, now); why == "" {
			why = q[0].reason
		}
	} else if why = d.callWait(rb, sl, waking, now); why == "" {
		if why = d.fireCalls(rb, sl, now); why == "" {
			return
		}
	}
	sl.reason = why
	d.slots[rb.Name] = append(q, sl)
	_ = d.setCalls([]string{t.id}, CallHeld, why, nil)
}

func newCallState(id string, c Call) *CallState {
	cs := &CallState{ID: id, Runbook: c.Runbook, Source: c.Source, At: c.At, Inputs: len(c.Inputs)}
	for _, v := range c.Inputs {
		cs.InputBytes += len(v)
	}
	return cs
}

// ensureCalls makes the maps a dispatcher built without Init lacks.
func (d *RunbookDispatcher) ensureCalls() {
	if d.slots == nil {
		d.slots = map[string][]*callSlot{}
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

// callRefusal is judgments 1 to 7 of design §27.5: why the runbook would
// not start if started now, "" when nothing stops it.
func (d *RunbookDispatcher) callRefusal(rb runbook.Runbook, ok, paused, leaving bool) string {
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
	return d.heldReason(rb)
}

// heldFate is whether a held call is dropped, or waits whatever
// callWait says. One without inputs is dropped on whatever would refuse a
// new one (design §27.5). One with inputs carries its material and does
// not grow old by waiting, so it waits out what passes by itself: a set
// not read yet, a change of version, the day's budget (design §29.6). What
// the operator did — a pause first of all — drops it.
func (d *RunbookDispatcher) heldFate(rb runbook.Runbook, ok bool, sl *callSlot, paused, leaving bool, now time.Time) (drop, wait string) {
	if len(sl.inputs) == 0 {
		if why := d.callRefusal(rb, ok, paused, leaving); why != "" {
			return why, ""
		}
		if d.overBudget(rb, now) {
			return CallBudget, ""
		}
		return "", ""
	}
	switch {
	case paused:
		return CallPaused, ""
	case d.br.Tripped():
		return CallBreaker, ""
	case d.set == nil:
		return "", CallNoSet
	}
	if why := d.callRefusal(rb, ok, false, false); why != "" {
		return why, ""
	}
	switch {
	case d.set.NeverStarts(rb):
		return CallBudget, ""
	case leaving:
		return "", CallRestarting
	case d.overBudget(rb, now):
		return "", CallBudget
	}
	return "", ""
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

// callWait is judgment 10: why a call is held rather than started now. sl
// is the first in its runbook's queue, nil for a call behind one.
// min_interval counts from the runbook's last start as it stood when the
// call came to the front: a schedule shorter than min_interval would
// otherwise put the call off at each of its fires, for ever (design
// §29.6).
func (d *RunbookDispatcher) callWait(rb runbook.Runbook, sl *callSlot, waking bool, now time.Time) string {
	from, handed := d.handed[rb.Name]
	if sl != nil {
		if !sl.front {
			sl.front, sl.handed, sl.wasHanded = true, from, handed
		}
		from, handed = sl.handed, sl.wasHanded
	}
	switch {
	case waking:
		return CallWaking
	case d.running(rb.Name):
		return ReasonPreviousRunning
	case handed && now.Sub(from) < rb.MinInterval:
		return CallMinInterval
	}
	return ""
}

// fireCalls hands a held call, and those folded into it, to Fire, and
// says why it stays held instead, "" when it was handed on or dropped.
// Its inputs are held to the runbook as it is now (design §29.6).
func (d *RunbookDispatcher) fireCalls(rb runbook.Runbook, sl *callSlot, now time.Time) string {
	inputs, problem := rb.CheckInputs(sl.inputs)
	if problem != nil {
		d.endCalls(sl.ids, CallDropped, problem.Code)
		return ""
	}
	if len(inputs) > 0 && !d.savedCalls(sl.ids) {
		// A folded call whose answer is not on disk would be judged anew
		// after a restart, and start a second run (design §29.7).
		return ReasonLedgerError
	}
	late := now.Sub(sl.first)
	f := Fire{Schedule: rb.Name, Kind: KindExternal, Scheduled: sl.first, At: now, Late: late, Outcome: OutcomeOnTime,
		Calls: sl.ids, Source: sl.source, Inputs: inputs}
	if late > onTimeWithin {
		f.Outcome = OutcomeLate
	}
	return d.fire(f)
}

// savedCalls writes again the answers that could not be written, and
// reports whether every one is on disk now.
func (d *RunbookDispatcher) savedCalls(ids []string) bool {
	for _, id := range ids {
		if cs := d.calls[id]; cs != nil && cs.unsaved && d.saveCall(cs, false) != nil {
			return false
		}
	}
	return true
}

// saveCall writes a call's state; sync waits for the disk.
func (d *RunbookDispatcher) saveCall(cs *CallState, sync bool) error {
	b, err := json.Marshal(cs)
	if err == nil {
		p := filepath.Join(CallsDir(d.Dir), cs.ID+".state")
		if sync {
			err = writeSynced(p, b, 0o600)
		} else {
			err = writeAtomic(p, b, 0o600)
		}
	}
	cs.unsaved = err != nil
	return err
}

// setCalls writes calls' state, and returns the first that could not be
// written; one that reached an end state is no longer followed, and its
// .taken, with whatever inputs it holds, goes as soon as that is on disk
// (design §29.7). The outcomes of the judgment and the drops are recorded
// as trigger.call.
func (d *RunbookDispatcher) setCalls(ids []string, status, reason string, mut func(*CallState)) error {
	d.ensureCalls()
	var first error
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
		err := d.saveCall(cs, false)
		if err != nil && first == nil {
			first = err
		}
		switch status {
		case CallFired, CallHeld, CallFolded, CallRefused, CallDropped:
			if ce, ok := d.Events.(CallEvents); ok {
				ce.TriggerCall(id, cs.Runbook, cs.Source, status, reason, cs.Inputs, cs.InputBytes)
			}
		}
		if cs.Terminal() {
			delete(d.calls, id)
			if err == nil {
				_ = os.Remove(filepath.Join(CallsDir(d.Dir), id+".taken"))
			}
		}
	}
	return first
}

// startedCalls records calls as started by a run before its child is
// launched, on the disk itself: a worker that dies in between then finds
// a run it cannot vouch for, and never starts a second one (design
// §29.7). When one cannot be written none is started.
func (d *RunbookDispatcher) startedCalls(ids []string, runID string) error {
	d.ensureCalls()
	type was struct {
		cs  *CallState
		old CallState
	}
	var done []was
	for _, id := range ids {
		cs := d.calls[id]
		if cs == nil {
			continue // ended meanwhile
		}
		done = append(done, was{cs, *cs})
		cs.Status, cs.Reason, cs.RunID, cs.Updated = CallStarted, "", runID, d.now().UTC()
		if err := d.saveCall(cs, true); err != nil {
			for _, w := range done {
				*w.cs = w.old
				_ = d.saveCall(w.cs, false)
			}
			return err
		}
	}
	return nil
}

func (d *RunbookDispatcher) endCalls(ids []string, status, reason string) {
	if len(ids) > 0 {
		_ = d.setCalls(ids, status, reason, nil)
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
				_ = d.setCalls([]string{id}, CallDropped, CallLost, nil)
			}
		case e.Terminal():
			status, reason := CallStopped, e.LastReason
			switch e.State {
			case ledger.Done:
				// What an earlier try failed on is not why this one ended.
				status, reason = CallDone, ""
			case ledger.Failed:
				status = CallFailed
			}
			_ = d.setCalls([]string{id}, status, reason, func(s *CallState) { s.RunID = lastRun(*e) })
		case e.State == ledger.Running && cs.Status != CallStarted:
			_ = d.setCalls([]string{id}, CallStarted, "", func(s *CallState) { s.RunID = lastRun(*e) })
		}
	}
}

func lastRun(e ledger.Entry) string {
	if len(e.Runs) == 0 {
		return ""
	}
	return e.Runs[len(e.Runs)-1]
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
			_ = d.setCalls([]string{id}, CallDropped, CallLost, nil)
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
	for _, q := range d.slots {
		for _, sl := range q {
			for _, id := range sl.ids {
				followed[id] = true
			}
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
// and status (design §27.9, §29.10): why the first waits, how many starts
// wait when there is more than one, and the calls they stand for.
func (d *RunbookDispatcher) HeldCalls() []HeldCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]HeldCall, 0, len(d.slots))
	for _, name := range sortedNames(d.slots) {
		q, n := d.slots[name], 0
		for _, sl := range q {
			n += len(sl.ids)
		}
		out = append(out, HeldCall{Runbook: name, Reason: q[0].reason, Starts: len(q), Calls: n})
	}
	return out
}

// HeldCall is what the worker holds of one runbook's calls.
type HeldCall struct {
	Runbook string `json:"runbook"`
	Reason  string `json:"reason"`
	Starts  int    `json:"starts"`
	Calls   int    `json:"calls"`
}

func (h HeldCall) String() string {
	starts := ""
	if h.Starts > 1 {
		starts = fmt.Sprintf("%d starts waiting, ", h.Starts)
	}
	return fmt.Sprintf("%s (%s, %s%d call(s))", h.Runbook, h.Reason, starts, h.Calls)
}
