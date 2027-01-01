package worker

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/sandbox"
)

// ErrLocked is returned when another supervisor holds the lock.
var ErrLocked = errors.New("another nagent worker is running — `nagent worker status` shows it")

// Holder is who holds worker/lock: its pid and that process's start
// time, so a pid reused by another process is never taken for it
// (design §10.3).
type Holder struct {
	PID   int    `json:"pid"`
	Start string `json:"start"`
}

// Lock is the supervisor's exclusive hold on worker/lock.
type Lock struct{ f *os.File }

// ProcStart reports a process's start time as ps prints it, "" when the
// process does not exist. A variable so tests replace it.
var ProcStart = func(pid int) string {
	cmd := exec.Command("/bin/ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	// Fixed locale and zone: ps prints the start time in both, and the
	// worker and a control run from another shell must print the same
	// (pre-release review).
	cmd.Env = append(withoutLocale(sandbox.ChildEnv(os.Environ())), "LC_ALL=C", "TZ=UTC")
	out, _, err := bounded.CombinedOutput(cmd, 256)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func withoutLocale(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == "LANG" || k == "TZ" || strings.HasPrefix(k, "LC_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// AcquireLock takes worker/lock without waiting. When another process
// holds it, it returns ErrLocked and who holds it.
func AcquireLock(dir string) (*Lock, Holder, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, Holder{}, err
	}
	path := dir + "/" + lockFile
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, Holder{}, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			h, _ := ReadHolder(dir)
			return nil, h, ErrLocked
		}
		return nil, Holder{}, err
	}
	h := Holder{PID: os.Getpid(), Start: ProcStart(os.Getpid())}
	b, _ := json.Marshal(h)
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return nil, Holder{}, err
	}
	if _, err := f.WriteAt(append(b, '\n'), 0); err != nil {
		_ = f.Close()
		return nil, Holder{}, err
	}
	return &Lock{f: f}, h, nil
}

// Release lets the lock go.
func (l *Lock) Release() {
	if l != nil && l.f != nil {
		// The holder is cleared first: Held reads the file, not the lock.
		_ = l.f.Truncate(0)
		_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
		_ = l.f.Close()
	}
}

// ReadHolder reads who wrote worker/lock last.
func ReadHolder(dir string) (Holder, error) {
	b, err := readSmall(dir+"/"+lockFile, 256)
	if err != nil {
		return Holder{}, err
	}
	var h Holder
	if err := json.Unmarshal(b, &h); err != nil {
		return Holder{}, fmt.Errorf("worker/lock: %w", err)
	}
	return h, nil
}

// Held reports whether worker/lock is held by a live process: the
// holder's pid still has the start time it wrote, which a reused pid
// cannot. Only then is it safe to signal that pid. It does not touch the
// lock itself: taking it, even for an instant, made a worker starting
// at that moment find it held (pre-release review).
func Held(dir string) (Holder, bool) {
	h, err := ReadHolder(dir)
	if err != nil || h.PID <= 0 || h.Start == "" || ProcStart(h.PID) != h.Start {
		return h, false
	}
	return h, true
}

// Heartbeat is what the supervisor writes on every tick (design §10.3).
type Heartbeat struct {
	PID      int                  `json:"pid"`
	Start    string               `json:"start"`
	At       time.Time            `json:"at"`
	Version  string               `json:"version"`
	Desired  string               `json:"desired"`
	Next     map[string]time.Time `json:"next,omitempty"`
	Children []string             `json:"children,omitempty"`
	// Conditions are what holds now, never null: a heartbeat without the
	// field is of a worker from before them, whose conditions are not known
	// (design §31.4).
	Conditions          []Condition `json:"conditions"`
	ConditionsTruncated bool        `json:"conditions_truncated,omitempty"`
	// Ledger, Runbooks and Limits are what the worker knows of its ledger
	// and its set, so that a reader every few seconds reads neither; nil
	// when it does not.
	Ledger   *LedgerCounts `json:"ledger,omitempty"`
	Runbooks *int          `json:"runbooks,omitempty"`
	Limits   *Limits       `json:"limits,omitempty"`
	// EventsChangedAt is when this worker last wrote an event that
	// `nagent worker events` gives.
	EventsChangedAt time.Time `json:"events_changed_at,omitzero"`
	// Notices and OldHeldCalls are what a worker from before Conditions
	// wrote: read, never written.
	Notices      []string `json:"notices,omitempty"`
	OldHeldCalls []string `json:"held_calls,omitempty"`
	// SetFingerprint is the fingerprint of the runbook set the worker
	// runs, and ReloadError why the last reload failed ("" when it did
	// not): a writer reads them to tell whether its change is in effect
	// (design §12.6, G10).
	SetFingerprint string `json:"set_fingerprint,omitempty"`
	ReloadError    string `json:"reload_error,omitempty"`
	// HeldCalls are the calls from outside the worker holds, per runbook:
	// why, and how many (design §27.9).
	HeldCalls []HeldCall `json:"held,omitempty"`
}

// WriteHeartbeat writes worker/heartbeat.
func WriteHeartbeat(dir string, hb Heartbeat) error {
	var cut bool
	hb.Conditions, cut = boundConditions(hb.Conditions)
	hb.ConditionsTruncated = hb.ConditionsTruncated || cut
	b, err := json.Marshal(hb)
	if err != nil {
		return err
	}
	return writeAtomic(dir+"/"+heartbeatFile, b, 0o600)
}

// ReadHeartbeat reads worker/heartbeat.
func ReadHeartbeat(dir string) (Heartbeat, error) {
	b, err := readSmall(dir+"/"+heartbeatFile, stateCap)
	if err != nil {
		return Heartbeat{}, err
	}
	var hb Heartbeat
	err = json.Unmarshal(b, &hb)
	return hb, err
}

// Current reports whether a heartbeat belongs to the process holding the
// lock: one written by an earlier process is stale whatever its time.
func (hb Heartbeat) Current(h Holder) bool {
	return hb.PID == h.PID && hb.Start == h.Start && hb.PID > 0
}
