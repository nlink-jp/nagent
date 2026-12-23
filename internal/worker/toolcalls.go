package worker

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// ToolCallsFile is a run's record of its tool calls (design §31.8): names,
// times and outcomes, never an argument or a purpose. It is for display:
// the audit log is the record.
const ToolCallsFile = "toolcalls.json"

const (
	maxToolCalls     = 100
	maxToolCallBytes = 64 << 10
	maxToolName      = 200
)

// ToolCall is one call; without an outcome it is under way.
type ToolCall struct {
	// Tool is nil for a name no registered tool has: that text is the
	// model's.
	Tool      *string    `json:"tool"`
	StartedAt *time.Time `json:"started_at"`
	MS        *int64     `json:"ms,omitempty"`
	Outcome   *string    `json:"outcome,omitempty"`
}

// ToolCalls are a run's calls: how many in all, and the latest of them,
// oldest first.
type ToolCalls struct {
	Count int64      `json:"total"`
	Items []ToolCall `json:"items"`
}

// CallLog writes ToolCallsFile. One that cannot be written stops nothing.
type CallLog struct {
	mu     sync.Mutex
	runDir string
	c      ToolCalls
	now    func() time.Time
}

// NewCallLog is a run's; its file is there from the start, so a run
// without a call is told from one of a version that kept none.
func NewCallLog(runDir string) *CallLog {
	l := &CallLog{runDir: runDir, c: ToolCalls{Items: []ToolCall{}}, now: time.Now}
	l.write()
	return l
}

// Start records a call that begins; tool is "" for a name no registered
// tool has.
func (l *CallLog) Start(tool string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := l.now().UTC()
	c := ToolCall{StartedAt: &at}
	if tool != "" {
		c.Tool = &tool
	}
	l.c.Count++
	l.c.Items = append(l.c.Items, c)
	if n := len(l.c.Items); n > maxToolCalls {
		l.c.Items = append([]ToolCall(nil), l.c.Items[n-maxToolCalls:]...)
	}
	l.write()
}

// End records how the call begun last ended. A call given up on ends then:
// what comes back later changes nothing.
func (l *CallLog) End(outcome string, took time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := len(l.c.Items); n > 0 && l.c.Items[n-1].Outcome == nil {
		ms := took.Milliseconds()
		l.c.Items[n-1].Outcome, l.c.Items[n-1].MS = &outcome, &ms
		l.write()
	}
}

func (l *CallLog) write() {
	b, _ := json.Marshal(l.c)
	_ = writeAtomic(filepath.Join(l.runDir, ToolCallsFile), b, 0o600)
}

// ToolOutcomes are how a call ends, in the audit log's words.
var ToolOutcomes = map[string]bool{"ok": true, "error": true, "denied": true, "interrupted": true, "abandoned": true, "skipped": true}

var toolNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// ReadToolCalls reads a run's record, nil when there is none that reads.
// What the run started can write in its directory, so nothing is passed on
// that is not of the form CallLog writes: a field is nil, or, where that
// would say something else, the whole record.
func ReadToolCalls(runDir string) *ToolCalls {
	b, err := readNoFollow(filepath.Join(runDir, ToolCallsFile), maxToolCallBytes)
	if err != nil {
		return nil
	}
	var c ToolCalls
	if json.Unmarshal(b, &c) != nil || c.Count < 0 {
		return nil
	}
	if n := len(c.Items); n > maxToolCalls {
		c.Items = c.Items[n-maxToolCalls:]
	}
	if c.Count < int64(len(c.Items)) {
		return nil
	}
	if c.Items == nil {
		c.Items = []ToolCall{}
	}
	for i := range c.Items {
		t := &c.Items[i]
		if t.Tool != nil && (len(*t.Tool) > maxToolName || !toolNameRE.MatchString(*t.Tool)) {
			t.Tool = nil
		}
		if t.Outcome != nil && !ToolOutcomes[*t.Outcome] {
			// Without an outcome the call would read as under way.
			return nil
		}
		if t.MS != nil && *t.MS < 0 {
			t.MS = nil
		}
		if t.StartedAt != nil && (t.StartedAt.Year() < 2000 || t.StartedAt.Year() > 9999) {
			t.StartedAt = nil
		}
	}
	return &c
}
