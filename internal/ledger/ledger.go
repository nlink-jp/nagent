// Package ledger is the digital worker's ledger (design §11.9, §11.10):
// one directory per task, holding entry.json, the task's text (body)
// and the evaluation record (eval.jsonl).
//
// Two writers share it — the worker and `nagent worker ledger` — so
// every transition takes the flock of ledger/lock, rereads the entry,
// and writes only if the entry is still in a state the transition may
// leave (F10). A transition the table does not hold is refused.
package ledger

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
)

// The states of an entry (design §11.10).
const (
	Review   = "review"
	Queued   = "queued"
	Running  = "running"
	Done     = "done"
	Failed   = "failed"
	Rejected = "rejected"
	Stopped  = "stopped"
)

// Reason codes the ledger itself writes.
const (
	ReasonApproved        = "approved"
	ReasonRejected        = "rejected"
	ReasonCancelled       = "cancelled"
	ReasonRetry           = "retry"
	ReasonRunbookMissing  = "runbook_missing"
	ReasonRunbookChanged  = "runbook_changed"
	ReasonWorkerRestarted = "worker_restarted"
	ReasonNotReviewed     = "not_reviewed"
	// The child did not run because the model set its runbook names is
	// gone, or sends data elsewhere than when the worker loaded it
	// (design §14.6).
	ReasonModelSetMissing = "model_set_missing"
	ReasonModelSetChanged = "model_set_changed"
	// ReasonInputUnreadable: the entry was put in with inputs, and they
	// do not read (design §29.9). It is never run as if it had none.
	ReasonInputUnreadable = "input_unreadable"
)

// Bounds (design §11.8, §11.9).
const (
	MaxUnfinished = 1000
	MaxFinished   = 5000
	KeepFinished  = 90 * 24 * time.Hour
	MaxBodyBytes  = 16 << 10
	MaxTitleRunes = 200
	MaxKeyBytes   = 256
	MaxHistory    = 100
	maxEntryBytes = 64 << 10
	maxEvalBytes  = 256 << 10
	// maxInputsBytes holds 16 KiB of values however JSON escapes them.
	maxInputsBytes = 128 << 10
	maxEntries     = MaxUnfinished + MaxFinished + 1024
)

// allowed is the transition table (design §11.10).
var allowed = map[string]map[string]bool{
	Review:  {Queued: true, Rejected: true, Stopped: true, Failed: true},
	Queued:  {Running: true, Stopped: true, Review: true, Failed: true},
	Running: {Done: true, Failed: true, Stopped: true, Review: true},
	Failed:  {Queued: true, Review: true},
}

// The caps as the store applies them; tests lower them.
var (
	unfinishedCap = MaxUnfinished
	finishedCap   = MaxFinished
)

// The files of one entry.
const (
	entryFile  = "entry.json"
	bodyFile   = "body"
	evalFile   = "eval.jsonl"
	inputsFile = "inputs.json"
)

// ErrFull is returned when the ledger holds MaxUnfinished unfinished
// entries.
var ErrFull = errors.New("the ledger is full")

// ErrState is returned when an entry is not in a state the transition
// may leave.
var ErrState = errors.New("the entry is not in a state this can change")

// Transition is one line of an entry's history.
type Transition struct {
	At     time.Time `json:"at"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Reason string    `json:"reason,omitempty"`
}

// Entry is entry.json.
type Entry struct {
	ID       string    `json:"id"`
	Runbook  string    `json:"runbook"`
	Source   string    `json:"source,omitempty"`
	Key      string    `json:"key,omitempty"`
	Title    string    `json:"title,omitempty"`
	Ingested time.Time `json:"ingested"`
	State    string    `json:"state"`
	Attempts int       `json:"attempts"`
	// MaxAttempts is the runbook's, fixed at ingest.
	MaxAttempts int `json:"max_attempts"`
	// RunbookHash is the runbook's hash when the entry was put in;
	// ApprovedHash when it was approved (F8).
	RunbookHash  string `json:"runbook_hash"`
	ApprovedHash string `json:"approved_hash,omitempty"`
	// ApprovedBy is who approved it: the operator or the evaluators at
	// intake (design §15.7, I19). "" for an entry approved before step 3.
	ApprovedBy string `json:"approved_by,omitempty"`
	// Discovery and DiscoveryHash are the discovery runbook that found
	// it, and that runbook's fingerprint then (design §15.2, I5).
	Discovery     string `json:"discovery,omitempty"`
	DiscoveryHash string `json:"discovery_hash,omitempty"`
	// Intake is where its evaluation at intake stands (design §15.6).
	Intake IntakeState `json:"intake,omitzero"`
	// Eval names the evaluation record, relative to the entry.
	Eval            string `json:"eval,omitempty"`
	LastReason      string `json:"last_reason,omitempty"`
	CancelRequested bool   `json:"cancel_requested,omitempty"`
	// Timed marks an entry a time trigger or a call from outside put in:
	// only the worker's Fire sets it, never a discovery's report (A10,
	// design §27.5).
	Timed bool `json:"timed,omitempty"`
	// HasInputs says the entry was put in with the inputs of a call from
	// outside, kept apart from the body (design §29.9).
	HasInputs bool         `json:"has_inputs,omitempty"`
	Runs      []string     `json:"runs,omitempty"`
	History   []Transition `json:"history,omitempty"`
	// Finished is when it reached a state it does not leave.
	Finished time.Time `json:"finished,omitempty"`
	// Moved is the last transition the call that returned this entry
	// made, nil if it made none. It is not stored: an entry read from
	// disk does not have it, so a caller reports only its own move (C9).
	Moved *Transition `json:"-"`
}

// Terminal reports whether the entry will not move again.
func (e Entry) Terminal() bool {
	switch e.State {
	case Done, Rejected, Stopped:
		return true
	case Failed:
		return e.Attempts >= e.MaxAttempts
	}
	return false
}

// Decision is one line of eval.jsonl.
type Decision struct {
	At       time.Time `json:"at"`
	Name     string    `json:"name"`
	Approved bool      `json:"approved"`
	Reason   string    `json:"reason,omitempty"`
	// An evaluator's line at intake (design §15.7): the verdict in the
	// shared vocabulary (approved, rejected, none, skipped), its code,
	// the model set and model, which try, and the evaluation's run.
	Verdict  string `json:"verdict,omitempty"`
	Code     string `json:"code,omitempty"`
	ModelSet string `json:"model_set,omitempty"`
	Model    string `json:"model,omitempty"`
	Try      int    `json:"try,omitempty"`
	RunID    string `json:"run_id,omitempty"`
	// Problem says why a verdict is none: the response's finish and block
	// reasons, a timeout, an answer the strict reading refused (pre-
	// release pass 1 of step 3, #3). Written by the runtime from a fixed
	// vocabulary and the provider's reasons, never from the model's words.
	Problem string `json:"problem,omitempty"`
}

// New is what Add needs.
type New struct {
	Runbook     string
	Source      string
	Key         string
	Title       string
	Body        string
	RunbookHash string
	MaxAttempts int
	// State is Review for a discovery, Queued for a time-started task
	// (no ingested text; design §11.10).
	State string
	// Timed is set by a time trigger or a call from outside only: an
	// entry with no text, which no review passes (design §27.5).
	Timed bool
	// Discovery and DiscoveryHash name the discovery runbook (design
	// §15.2, I5).
	Discovery     string
	DiscoveryHash string
	// Inputs are the values a call from outside handed over, checked
	// against the runbook's declaration (design §29.9).
	Inputs map[string]string
}

// Store is a ledger directory.
type Store struct {
	Dir string
	Now func() time.Time
	// wrote says something changed under the lock now held: letting the
	// lock go moves the ledger's mark (design §31.4).
	wrote atomic.Bool
}

// markFile is the ledger's mark: a new value after every change, whoever
// made it. The worker reads it on every tick, so a change made by another
// process is noticed even when its signal did not arrive (design §31.4).
const markFile = "changed"

var markRE = regexp.MustCompile(`^[0-9]{1,19}-[0-9]{1,19}$`)

// Mark reads the ledger's mark, "" for a ledger that has none yet. It is
// compared only for being the same.
func (s *Store) Mark() (string, error) {
	b, err := readSmall(filepath.Join(s.Dir, markFile), 64)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	m := strings.TrimSpace(string(b))
	if !markRE.MatchString(m) {
		return "", errors.New("the ledger's mark does not read")
	}
	return m, nil
}

// moveMark writes the next mark; the caller holds the lock. The time in it
// keeps a mark that could not be read from coming back to an old value.
func (s *Store) moveMark() {
	n := int64(0)
	if m, err := s.Mark(); err == nil && m != "" {
		head, _, _ := strings.Cut(m, "-")
		n, _ = strconv.ParseInt(head, 10, 64)
	}
	_ = writeAtomic(filepath.Join(s.Dir, markFile), fmt.Appendf(nil, "%d-%d\n", n+1, time.Now().UnixNano()))
}

// At opens a ledger to read it: unlike Open it makes nothing, so a reader
// leaves the state directory as it was (design §31.6).
func At(dir string) *Store { return &Store{Dir: dir, Now: time.Now} }

// Open makes the directory if needed.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{Dir: dir, Now: time.Now}, nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

var idRE = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)

const idTime = "20060102T150405Z"

// NewID is a time and a random part, sorting by time.
func NewID(now time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return now.UTC().Format(idTime) + "-" + hex.EncodeToString(b[:])
}

// ValidID guards every path built from an id.
func ValidID(id string) bool { return idRE.MatchString(id) }

func (s *Store) entryDir(id string) string { return filepath.Join(s.Dir, id) }

// lock takes the ledger's flock for one short section.
func (s *Store) lock() (func(), error) {
	f, err := os.OpenFile(filepath.Join(s.Dir, "lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		if s.wrote.Swap(false) {
			s.moveMark()
		}
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// Add puts a new entry in (design §11.8).
func (s *Store) Add(n New) (Entry, error) {
	out, errs, err := s.AddMany([]New{n})
	if err != nil {
		return Entry{}, err
	}
	return out[0], errs[0]
}

// AddMany puts several entries in under one lock and one read of the
// ledger: a discovery's report is ingested at once, not one full read
// per task (A3). errs[i] is entry i's error (ErrFull past the cap).
func (s *Store) AddMany(ns []New) ([]Entry, []error, error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	all, err := s.list()
	if err != nil {
		return nil, nil, err
	}
	unfinished := 0
	for _, e := range all {
		if !e.Terminal() {
			unfinished++
		}
	}
	out := make([]Entry, len(ns))
	errs := make([]error, len(ns))
	for i, n := range ns {
		if unfinished >= unfinishedCap {
			errs[i] = ErrFull
			continue
		}
		out[i], errs[i] = s.add(n)
		if errs[i] == nil {
			unfinished++
		}
	}
	return out, errs, nil
}

// add writes one entry; the caller holds the lock.
func (s *Store) add(n New) (Entry, error) {
	if n.State != Review && n.State != Queued {
		return Entry{}, fmt.Errorf("a new entry starts in review or queued, not %q", n.State)
	}
	if len(n.Body) > MaxBodyBytes || len(n.Key) > MaxKeyBytes {
		return Entry{}, errors.New("the task's body or key is too large")
	}
	var inputs []byte
	if len(n.Inputs) > 0 {
		var err error
		if inputs, err = json.Marshal(n.Inputs); err != nil {
			return Entry{}, err
		}
		if len(inputs) > maxInputsBytes {
			return Entry{}, errors.New("the task's inputs are too large")
		}
	}
	now := s.now()
	e := Entry{
		ID: NewID(now), Runbook: n.Runbook, Source: n.Source, Key: n.Key, Title: n.Title,
		Ingested: now, State: n.State, MaxAttempts: max(n.MaxAttempts, 1), RunbookHash: n.RunbookHash, Timed: n.Timed,
		Discovery: n.Discovery, DiscoveryHash: n.DiscoveryHash, HasInputs: len(n.Inputs) > 0,
		History: []Transition{{At: now, To: n.State}},
	}
	dir := s.entryDir(e.ID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return Entry{}, err
	}
	err := writeAtomic(filepath.Join(dir, bodyFile), []byte(n.Body))
	if err == nil && e.HasInputs {
		err = writeAtomic(filepath.Join(dir, inputsFile), inputs)
	}
	if err == nil {
		err = s.write(e)
	}
	if err != nil {
		// Not left behind: a call with inputs tries again on every tick
		// (design §29.6).
		_ = s.remove(e.ID)
		return Entry{}, err
	}
	return e, nil
}

// Inputs reads the inputs an entry was put in with, nil when it had none.
// Inputs that do not read are an error, never none (design §29.9).
func (s *Store) Inputs(e Entry) (map[string]string, error) {
	if !e.HasInputs {
		return nil, nil
	}
	if !ValidID(e.ID) {
		return nil, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", e.ID)
	}
	b, err := readSmall(filepath.Join(s.entryDir(e.ID), inputsFile), maxInputsBytes)
	if err != nil {
		return nil, err
	}
	var in map[string]string
	if err := json.Unmarshal(b, &in); err != nil || len(in) == 0 {
		return nil, fmt.Errorf("ledger %s: its inputs do not read", e.ID)
	}
	return in, nil
}

// FindKeys finds the entries, ended ones too, whose key is one of keys.
// unread are the entries that are there and do not read: one put in since
// a caller's own key was made may hold it, so the caller does not take the
// key for absent (design §29.7, MadeSince).
func (s *Store) FindKeys(keys map[string]bool) (found map[string]Entry, unread []string, err error) {
	ids, err := s.ids()
	if err != nil {
		return nil, nil, err
	}
	found = map[string]Entry{}
	for _, id := range ids {
		e, err := s.read(id)
		if err != nil {
			if s.leaked(id) {
				continue // a crash before its entry.json: never put in
			}
			unread = append(unread, id)
			continue
		}
		if e.Key != "" && keys[e.Key] {
			found[e.Key] = e
		}
	}
	return found, unread, nil
}

// MadeSince reports whether an entry's id was made at or after t, to the
// second the id holds.
func MadeSince(id string, t time.Time) bool {
	return ValidID(id) && id[:len(idTime)] >= t.UTC().Format(idTime)
}

func (s *Store) write(e Entry) error {
	b, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	s.wrote.Store(true)
	return writeAtomic(filepath.Join(s.entryDir(e.ID), entryFile), b)
}

// Get reads one entry.
func (s *Store) Get(id string) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	return s.read(id)
}

func (s *Store) read(id string) (Entry, error) {
	b, err := readSmall(filepath.Join(s.entryDir(id), entryFile), maxEntryBytes)
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	if err := json.Unmarshal(b, &e); err != nil {
		return Entry{}, fmt.Errorf("ledger %s: %w", id, err)
	}
	if e.ID != id {
		return Entry{}, fmt.Errorf("ledger %s: the entry names %q", id, e.ID)
	}
	return e, nil
}

// Body reads the task's text.
func (s *Store) Body(id string) (string, error) {
	if !ValidID(id) {
		return "", fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	b, err := readSmall(filepath.Join(s.entryDir(id), bodyFile), MaxBodyBytes)
	return string(b), err
}

// List reads every entry, oldest first. An entry that does not read is
// skipped and counted.
func (s *Store) List() ([]Entry, int, error) {
	ids, err := s.ids()
	if err != nil {
		return nil, 0, err
	}
	var out []Entry
	bad := 0
	for _, id := range ids {
		e, err := s.read(id)
		if err != nil {
			bad++
			continue
		}
		out = append(out, e)
	}
	return out, bad, nil
}

func (s *Store) list() ([]Entry, error) {
	all, _, err := s.List()
	return all, err
}

func (s *Store) ids() ([]string, error) {
	d, err := os.Open(s.Dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.Close() }()
	entries, more, err := bounded.ReadDir(d, maxEntries)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("%s holds more than %d entries", s.Dir, maxEntries)
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && ValidID(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// Move changes an entry's state under the lock, if the entry is in one
// of from and the table allows the move (F10). mutate, if not nil, may
// change other fields first.
func (s *Store) Move(id string, from []string, to, reason string, mutate func(*Entry)) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	e, err := s.read(id)
	if err != nil {
		return Entry{}, err
	}
	ok := false
	for _, f := range from {
		if e.State == f {
			ok = true
		}
	}
	if !ok || !allowed[e.State][to] {
		return e, fmt.Errorf("%w: %s is %s", ErrState, id, e.State)
	}
	if mutate != nil {
		mutate(&e)
	}
	s.transition(&e, to, reason)
	return e, s.write(e)
}

func (s *Store) transition(e *Entry, to, reason string) {
	now := s.now()
	tr := Transition{At: now, From: e.State, To: to, Reason: reason}
	e.Moved = &tr
	e.History = append(e.History, tr)
	if len(e.History) > MaxHistory {
		e.History = e.History[len(e.History)-MaxHistory:]
	}
	e.State = to
	if to == Review {
		// Back to review is a new review: no approval stands, and the
		// evaluation at intake starts over (design §15.2).
		e.ApprovedHash, e.ApprovedBy, e.Intake = "", "", IntakeState{}
	}
	if reason != "" {
		e.LastReason = reason
	}
	if e.Terminal() {
		e.Finished = now
	}
}

// Start moves a queued entry to running for a run, counting the attempt.
func (s *Store) Start(id, runID string) (Entry, error) {
	return s.Move(id, []string{Queued}, Running, "", func(e *Entry) {
		e.Attempts++
		e.Runs = append(e.Runs, runID)
		if len(e.Runs) > MaxHistory {
			e.Runs = e.Runs[len(e.Runs)-MaxHistory:]
		}
	})
}

// Finish ends a running entry: done, or failed and back to queued while
// attempts remain. A cancel that was asked for wins (F10).
func (s *Store) Finish(id string, done bool, reason string) (Entry, error) {
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	e, err := s.read(id)
	if err != nil {
		return Entry{}, err
	}
	if e.State != Running {
		return e, fmt.Errorf("%w: %s is %s", ErrState, id, e.State)
	}
	switch {
	case e.CancelRequested:
		s.transition(&e, Stopped, ReasonCancelled)
	case done:
		s.transition(&e, Done, reason)
	default:
		s.transition(&e, Failed, reason)
		if e.Attempts < e.MaxAttempts {
			s.transition(&e, Queued, ReasonRetry)
			e.LastReason = reason
		}
	}
	return e, s.write(e)
}

// BackToReview sends a running entry back to review without counting
// the attempt: its run did not start the work, because where the work's
// data would go is not what was approved (design §14.6, decision Q14-4).
// The approval is dropped; a cancel that was asked for wins.
func (s *Store) BackToReview(id, reason string) (Entry, error) {
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	e, err := s.read(id)
	if err != nil {
		return Entry{}, err
	}
	if e.State != Running {
		return e, fmt.Errorf("%w: %s is %s", ErrState, id, e.State)
	}
	if e.CancelRequested {
		s.transition(&e, Stopped, ReasonCancelled)
		return e, s.write(e)
	}
	if e.Attempts > 0 {
		e.Attempts--
	}
	e.ApprovedHash = ""
	s.transition(&e, Review, reason)
	return e, s.write(e)
}

// Decide records an evaluator's decision on a review entry and moves
// it: approved by every evaluator → queued, any rejection → rejected.
// Until step 3 the one evaluator is the operator (decision Q2).
func (s *Store) Decide(id string, d Decision, hash string) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	e, err := s.read(id)
	if err != nil {
		return Entry{}, err
	}
	if e.State != Review {
		return e, fmt.Errorf("%w: %s is %s, not review", ErrState, id, e.State)
	}
	d.At = s.now()
	if err := s.appendEval(id, d); err != nil {
		return e, err
	}
	e.Eval = evalFile
	if d.Approved {
		e.ApprovedHash, e.ApprovedBy = hash, ApprovedByOperator
		s.transition(&e, Queued, ReasonApproved)
	} else {
		s.transition(&e, Rejected, ReasonRejected)
	}
	return e, s.write(e)
}

func (s *Store) appendEval(id string, d Decision) error {
	s.wrote.Store(true)
	p := filepath.Join(s.entryDir(id), evalFile)
	if st, err := os.Lstat(p); err == nil && st.Size() > maxEvalBytes {
		return errors.New("the evaluation record is full")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(d)
	_, werr := f.Write(append(b, '\n'))
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// Evaluations reads eval.jsonl.
func (s *Store) Evaluations(id string) ([]Decision, error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	b, err := readSmall(filepath.Join(s.entryDir(id), evalFile), maxEvalBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Decision
	for _, line := range strings.Split(string(b), "\n") {
		var d Decision
		if json.Unmarshal([]byte(line), &d) == nil && d.Name != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

// Cancel stops an entry, or asks the worker to (F10): review and queued
// go to stopped at once; running gets cancel_requested, which the
// worker honours on its next tick or in its cleanup at start.
func (s *Store) Cancel(id string) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	e, err := s.read(id)
	if err != nil {
		return Entry{}, err
	}
	switch e.State {
	case Review, Queued:
		s.transition(&e, Stopped, ReasonCancelled)
	case Running:
		e.CancelRequested = true
	default:
		return e, fmt.Errorf("%w: %s is %s", ErrState, id, e.State)
	}
	return e, s.write(e)
}

// Retry puts a terminal failed entry back with one more attempt: in the
// queue if it passed review (or a time trigger put it in), and back to
// review if it never did — a discovered task failed before review (its
// runbook was removed) must not reach the queue by a retry.
func (s *Store) Retry(id string) (Entry, error) {
	if !ValidID(id) {
		return Entry{}, fmt.Errorf("%q is not a ledger id — `nagent worker ledger` lists them", id)
	}
	unlock, err := s.lock()
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	// Decided from the entry as read under the lock, not a copy read
	// before it: another writer may have moved it in between (D1).
	e, err := s.read(id)
	if err != nil {
		return Entry{}, err
	}
	if e.State != Failed {
		return e, fmt.Errorf("%w: %s is %s", ErrState, id, e.State)
	}
	to := Queued
	if !e.Reviewed() {
		to = Review
	}
	if !allowed[e.State][to] {
		return e, fmt.Errorf("%w: %s cannot go from %s to %s", ErrState, id, e.State, to)
	}
	e.MaxAttempts = e.Attempts + 1
	e.Finished = time.Time{}
	s.transition(&e, to, ReasonRetry)
	return e, s.write(e)
}

// Reviewed reports whether the entry may run without review: a time
// trigger put it in (no ingested text), or an evaluation approved it.
func (e Entry) Reviewed() bool { return e.Timed || e.ApprovedHash != "" }

// Prune removes finished entries past KeepFinished, then the oldest
// past MaxFinished (F11). It deletes only the files the ledger writes,
// by name, and then the empty directory.
func (s *Store) Prune() (int, error) {
	unlock, err := s.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	all, err := s.list()
	if err != nil {
		return 0, err
	}
	var finished []Entry
	for _, e := range all {
		if e.Terminal() {
			finished = append(finished, e)
		}
	}
	// An entry directory a crash left behind — no entry.json, or one that
	// is not JSON — is removed once it is a day old (A11). An entry that
	// only failed to read now (a transient error) is not (C7).
	if ids, err := s.ids(); err == nil {
		known := map[string]bool{}
		for _, e := range all {
			known[e.ID] = true
		}
		for _, id := range ids {
			if known[id] || !s.leaked(id) {
				continue
			}
			if st, err := os.Lstat(s.entryDir(id)); err == nil && s.now().Sub(st.ModTime()) > 24*time.Hour {
				_ = s.remove(id)
			}
		}
	}
	sort.Slice(finished, func(i, j int) bool { return finishedAt(finished[i]).Before(finishedAt(finished[j])) })
	cutoff := s.now().Add(-KeepFinished)
	removed := 0
	for i, e := range finished {
		over := len(finished)-i > finishedCap
		if !over && !finishedAt(e).Before(cutoff) {
			break
		}
		if err := s.remove(e.ID); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// leaked reports an entry directory with no entry.json, or one whose
// content is not JSON: what a crash between the directory and the file
// leaves.
func (s *Store) leaked(id string) bool {
	b, err := readSmall(filepath.Join(s.entryDir(id), entryFile), maxEntryBytes)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	return !json.Valid(b)
}

func finishedAt(e Entry) time.Time {
	if !e.Finished.IsZero() {
		return e.Finished
	}
	return e.Ingested
}

func (s *Store) remove(id string) error {
	s.wrote.Store(true)
	dir := s.entryDir(id)
	if err := removeKnown(dir, []string{entryFile, bodyFile, evalFile, inputsFile}); err != nil {
		return err
	}
	return os.Remove(dir)
}

// removeKnown removes the named files of dir and their atomic-write
// temporaries (".<name>.*", left by a crash mid-write; A11) — nothing
// else.
func removeKnown(dir string, names []string) error {
	for _, f := range names {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	entries, _, _ := bounded.ReadDir(d, 64)
	_ = d.Close()
	for _, e := range entries {
		for _, f := range names {
			if strings.HasPrefix(e.Name(), "."+f+".") && !e.IsDir() {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	return nil
}

// RemoveKnown is removeKnown for the worker's run directories.
func RemoveKnown(dir string, names []string) error { return removeKnown(dir, names) }

func readSmall(path string, limit int) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	b, more, err := bounded.ReadAll(f, limit)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, limit)
	}
	return b, nil
}

func writeAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
