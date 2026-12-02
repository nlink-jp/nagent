package worker

import (
	"encoding/json"
	"path/filepath"
	"sync"
)

// Usage is usage.json: what a child counted it spent (design §16.2).
type Usage struct {
	// Runbook and Kind name the run, so a reader needs no spec.
	Runbook   string `json:"runbook,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Tokens    int64  `json:"tokens"`
	Calls     int64  `json:"calls"`
	Unmetered int64  `json:"unmetered"`
	WebSearch int64  `json:"web_search"`
	Cap       int64  `json:"cap"`
}

// maxUsageBytes bounds usage.json: one short object.
const maxUsageBytes = 4096

// ReadUsage reads a run's usage.json.
func ReadUsage(runDir string) (Usage, error) {
	var u Usage
	b, err := readNoFollow(filepath.Join(runDir, UsageFile), maxUsageBytes)
	if err != nil {
		return u, err
	}
	if err := json.Unmarshal(b, &u); err != nil {
		return Usage{}, err
	}
	if u.Tokens < 0 || u.Calls < 0 || u.Unmetered < 0 || u.WebSearch < 0 {
		return Usage{}, errNegativeUsage
	}
	return u, nil
}

type usageError string

func (e usageError) Error() string { return string(e) }

const errNegativeUsage = usageError("usage.json holds a negative count")

// ChildRecord is child.json as the child itself writes it: every
// rewrite goes through one lock, so the meter, the denial count and the
// session's own notes never lose each other's update (design §16.2, J19).
type ChildRecord struct {
	mu     sync.Mutex
	runDir string
}

// NewChildRecord is the run's child.json.
func NewChildRecord(runDir string) *ChildRecord { return &ChildRecord{runDir: runDir} }

// Update reads child.json, applies fn and writes it back.
func (r *ChildRecord) Update(fn func(*ChildInfo)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	info, _ := ReadChildInfo(r.runDir)
	fn(&info)
	return WriteChildInfo(r.runDir, info)
}

// Meter counts a child's model calls against its cap (design §16.2). It
// is handed every call's spend as the client saw it return, apart from
// the usage records.
type Meter struct {
	mu        sync.Mutex
	runDir    string
	u         Usage
	capReason string
	record    *ChildRecord
	stop      func()
	stopped   bool
}

// NewMeter is a run's meter, from its spec; stop ends the child, once,
// after the reason is in child.json.
func NewMeter(runDir string, spec Spec, record *ChildRecord, stop func()) *Meter {
	capReason := spec.CapReason
	if capReason == "" {
		capReason = ReasonTokenCap
	}
	m := &Meter{runDir: runDir, u: Usage{Runbook: spec.Runbook, Kind: spec.Kind, Cap: spec.TokenCap}, capReason: capReason, record: record, stop: stop}
	m.write()
	return m
}

// Add counts one call: amount tokens; local says the destination is this
// machine; webSearch a grounded search.
func (m *Meter) Add(amount int64, local, webSearch bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.u.Calls++
	if webSearch {
		m.u.WebSearch++
	}
	m.u.Tokens += max(amount, 0)
	reason := ""
	switch {
	case amount <= 0 && local:
		// A server on this machine that says nothing of its spend costs
		// nothing: counted and said (Q16-6).
		m.u.Unmetered++
	case amount <= 0:
		// Outside, it may cost money: nothing is spent on what cannot be
		// counted (Q16-6).
		reason = ReasonUnmetered
	case m.u.Tokens >= m.u.Cap:
		reason = m.capReason
	}
	m.write()
	if reason != "" {
		m.stopWith(reason)
	}
}

// Refuse stops the child before any call when its cap is not positive
// (J18): a spec from a worker that set no cap is not uncapped.
func (m *Meter) Refuse() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.u.Cap > 0 {
		return false
	}
	m.stopWith(ReasonTokenCap)
	return true
}

// Stopped says whether the meter stopped the child.
func (m *Meter) Stopped() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopped
}

// stopWith records reason and stops the child, once. m.mu is held.
func (m *Meter) stopWith(reason string) {
	if m.stopped {
		return
	}
	m.stopped = true
	_ = m.record.Update(func(c *ChildInfo) { c.Stopped = reason })
	if m.stop != nil {
		m.stop()
	}
}

func (m *Meter) write() {
	b, _ := json.Marshal(m.u)
	_ = writeAtomic(filepath.Join(m.runDir, UsageFile), b, 0o600)
}
