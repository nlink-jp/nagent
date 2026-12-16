package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/pathid"
	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// The files of one run, in worker/runs/<run-id>/ (design §11.5).
const (
	SpecFile        = "spec.json"
	ResultFile      = "result.json"
	TasksFile       = "tasks.jsonl"
	ChildFile       = "child.json"
	DescendantsFile = "descendants.json"
	IngestedFile    = "ingested"
	// UsageFile is what the child counted it spent (design §16.2), and
	// CountedFile the worker's mark of having added it to the day's
	// tokens (J6).
	UsageFile   = "usage.json"
	CountedFile = "counted"
	StdoutFile  = "stdout"
	StderrFile  = "stderr"
)

// Bounds of a run's files.
const (
	MaxStdout      = 1 << 20
	MaxStderr      = 256 << 10
	MaxSummary     = 2 << 10
	maxRecordBytes = 256 << 10
	// maxSpecBytes holds a runbook's body and the inputs however JSON
	// escapes them (design §29.8).
	maxSpecBytes   = 1 << 20
	maxResultBytes = 8 << 10
	maxTasksBytes  = 4 << 20
	maxDescendants = 1000
)

// RunsDir is where runs live under the worker's directory.
func RunsDir(workerDir string) string { return filepath.Join(workerDir, "runs") }

// Spec is what the worker hands its child (design §11.5): a copy of the
// runbook as it was loaded, so a rewrite on disk does not reach the run.
type Spec struct {
	RunID    string   `json:"run_id"`
	Runbook  string   `json:"runbook"`
	Kind     string   `json:"kind"`
	Body     string   `json:"body"`
	Hash     string   `json:"hash"`
	Criteria string   `json:"criteria,omitempty"`
	Project  string   `json:"project"`
	AddDirs  []string `json:"add_dirs,omitempty"`
	ReadDirs []string `json:"read_dirs,omitempty"`
	Tools    []string `json:"tools"`
	// ShellLane is the lane the child's shell is held to (design §12.2,
	// G3): "read" refuses a command that declares a wider lane.
	ShellLane string   `json:"shell_lane,omitempty"`
	Feeds     []string `json:"feeds,omitempty"`
	MaxTasks  int      `json:"max_tasks,omitempty"`
	MaxTurns  int      `json:"max_turns"`
	EntryID   string   `json:"entry_id,omitempty"`
	// Config is the configuration file the worker loaded ("" for the
	// default), so the child reads the same one.
	Config string `json:"config,omitempty"`
	// ModelSet is the model set the child runs on, and Dests its uses
	// as the worker loaded them: the child stops, calling no backend, if
	// the configuration now sends data elsewhere (design §14.6).
	ModelSet string            `json:"model_set,omitempty"`
	Dests    []runbook.UseDest `json:"dests,omitempty"`
	// MCPDefs is, per named MCP server, the hash of its definitions as
	// the worker loaded them: the child compares (design §14.13.3).
	MCPDefs map[string]string `json:"mcp_defs,omitempty"`
	// TokenCap is the tokens the child may spend (design §16.2), and
	// CapReason what set it: ReasonTokenCap for the runbook's
	// tokens_per_run, ReasonDailyTokens for what was left of the day. A
	// cap of 0 or less stops the child before any call (J18).
	TokenCap  int64  `json:"token_cap"`
	CapReason string `json:"cap_reason,omitempty"`
	// Intake is an evaluation child's (design §15.2): the perspectives,
	// the task as taken in and the two runbooks.
	Intake *IntakeSpec `json:"intake,omitempty"`
	// Inputs are every input the runbook declares, with the value of each
	// one the run was called with (design §29.8).
	Inputs []SpecInput `json:"inputs,omitempty"`
}

// SpecInput is one declared input of a run: the name, type and
// description are the runbook's, the value the caller's.
type SpecInput struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Given       bool   `json:"given"`
	Value       string `json:"value,omitempty"`
}

func specInputs(rb runbook.Runbook, given map[string]string) []SpecInput {
	var out []SpecInput
	for _, in := range rb.Head.Trigger.Input {
		v, ok := given[in.Name]
		out = append(out, SpecInput{Name: in.Name, Type: in.Type, Description: in.Description, Given: ok, Value: v})
	}
	return out
}

// Result is result.json, written by report_result (design §11.7).
type Result struct {
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

// The statuses report_result takes.
const (
	StatusDone   = "done"
	StatusFailed = "failed"
)

// ChildInfo is child.json: what the child says about itself once it
// has started.
type ChildInfo struct {
	// PID and Start are written first thing, so a worker that dies before
	// recording the child can still find and stop it (A6).
	PID       int       `json:"pid,omitempty"`
	Start     time.Time `json:"start,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
	Missing   []string  `json:"missing,omitempty"`
	// Stopped is a reason the child stopped short: max_turns (design
	// §11.5, A7).
	Stopped string `json:"stopped,omitempty"`
	// Denials is how many calls were denied during the run: by a hook,
	// the ceiling or the approval gate (design §16.3).
	Denials int `json:"denials,omitempty"`
	// Perspective names the perspective whose own model set an
	// evaluation child stopped on, "" for the taking runbook's (design
	// §15.6, I10).
	Perspective string `json:"perspective,omitempty"`
}

// specBytes is spec.json as written: the same bytes every time for the
// same spec, so the worker can hand the child their hash.
func specBytes(s Spec) []byte {
	b, _ := json.MarshalIndent(s, "", "  ")
	return b
}

// SpecHash is the hash of spec.json as WriteSpec writes it. The worker
// passes it on the child's command line, out of reach of whatever could
// write the state directory, and the child refuses a spec that does not
// hash to it — any field, not only the body (B7, C8).
func SpecHash(s Spec) string {
	sum := sha256.Sum256(specBytes(s))
	return hex.EncodeToString(sum[:])
}

// WriteSpec creates the run's directory and its spec.
func WriteSpec(runsDir string, s Spec) (string, error) {
	if err := os.MkdirAll(runsDir, 0o700); err != nil {
		return "", err
	}
	dir := filepath.Join(runsDir, s.RunID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	return dir, writeAtomic(filepath.Join(dir, SpecFile), specBytes(s), 0o600)
}

// ReadSpec reads a spec, accepting only one the user owns, mode 0600, as
// a regular file in a run directory under runsDir; with wantHash, only
// one whose bytes hash to it (a child always passes it).
func ReadSpec(path, runsDir, wantHash string) (Spec, error) {
	real, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return Spec{}, err
	}
	runs, err := filepath.EvalSymlinks(runsDir)
	if err != nil {
		return Spec{}, err
	}
	if filepath.Base(path) != SpecFile || !pathid.Same(filepath.Dir(real), runs) {
		return Spec{}, fmt.Errorf("%s is not a run's spec under %s", path, runsDir)
	}
	f, err := os.OpenFile(filepath.Join(real, SpecFile), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Spec{}, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return Spec{}, err
	}
	sys, _ := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0o600 || sys == nil || int(sys.Uid) != os.Getuid() {
		return Spec{}, fmt.Errorf("%s must be a regular file of yours with mode 0600", path)
	}
	b, more, err := bounded.ReadAll(f, maxSpecBytes)
	if err != nil {
		return Spec{}, err
	}
	if more {
		return Spec{}, fmt.Errorf("%s is larger than %d bytes", path, maxSpecBytes)
	}
	if wantHash != "" {
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != wantHash {
			return Spec{}, fmt.Errorf("%s does not match the hash the worker passed: it was changed after the worker wrote it", path)
		}
	}
	var s Spec
	if err := json.Unmarshal(b, &s); err != nil {
		return Spec{}, err
	}
	if s.RunID != filepath.Base(real) {
		return Spec{}, fmt.Errorf("%s names run %q", path, s.RunID)
	}
	return s, nil
}

// WriteResult writes result.json. Only the first report counts: a run
// reports once.
func WriteResult(runDir string, r Result) error {
	if r.Status != StatusDone && r.Status != StatusFailed {
		return fmt.Errorf("status must be %q or %q", StatusDone, StatusFailed)
	}
	if len(r.Summary) > MaxSummary {
		return fmt.Errorf("summary is longer than %d bytes", MaxSummary)
	}
	p := filepath.Join(runDir, ResultFile)
	if _, err := os.Lstat(p); err == nil {
		return errors.New("the result was already reported")
	}
	b, _ := json.Marshal(r)
	return writeAtomic(p, b, 0o600)
}

// ReadResult reads result.json; ok is false when there is none.
func ReadResult(runDir string) (r Result, ok bool, err error) {
	b, err := readNoFollow(filepath.Join(runDir, ResultFile), maxResultBytes)
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return Result{}, false, err
	}
	if r.Status != StatusDone && r.Status != StatusFailed {
		return Result{}, false, fmt.Errorf("result.json has status %q", r.Status)
	}
	return r, true, nil
}

// AppendTask adds one submission line to tasks.jsonl.
func AppendTask(runDir string, line []byte) error {
	p := filepath.Join(runDir, TasksFile)
	if st, err := os.Lstat(p); err == nil && st.Size()+int64(len(line)) > maxTasksBytes {
		return errors.New("this run has reported too much")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// ReadTasks reads tasks.jsonl, bounded; each line is checked again by
// the caller (F14).
func ReadTasks(runDir string) ([]string, error) {
	b, err := readNoFollow(filepath.Join(runDir, TasksFile), maxTasksBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out, nil
}

// WriteChildInfo writes child.json.
func WriteChildInfo(runDir string, c ChildInfo) error {
	b, _ := json.Marshal(c)
	return writeAtomic(filepath.Join(runDir, ChildFile), b, 0o600)
}

// ReadChildInfo reads child.json.
func ReadChildInfo(runDir string) (ChildInfo, error) {
	var c ChildInfo
	b, err := readNoFollow(filepath.Join(runDir, ChildFile), maxResultBytes)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// Descendants keeps descendants.json: what this process has started, as
// the worker's SIGKILL backstop (F4, M3b). A shell command is added the
// moment it starts (C2), and the whole tree is looked at every interval;
// a record is kept while its process, or a leader's group, lives (A2).
type Descendants struct {
	runDir string
	mu     sync.Mutex
	seen   []proctree.Proc
}

// NewDescendants records into runDir.
func NewDescendants(runDir string) *Descendants { return &Descendants{runDir: runDir} }

// Add records pid (a shell command just started) and what is below it.
func (d *Descendants) Add(pid int) {
	t, err := proctree.Snapshot()
	if err != nil {
		return
	}
	now := append([]proctree.Proc{}, t.Descendants(pid)...)
	if p, ok := t[pid]; ok {
		now = append(now, p)
	}
	d.record(now, t)
}

func (d *Descendants) look() {
	t, err := proctree.Snapshot()
	if err != nil {
		return
	}
	d.record(t.Descendants(os.Getpid()), t)
}

func (d *Descendants) record(now []proctree.Proc, t proctree.Table) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen = proctree.Merge(d.seen, now, t)
	if len(d.seen) > maxDescendants {
		d.seen = d.seen[:maxDescendants]
	}
	b, _ := json.Marshal(d.seen)
	_ = writeAtomic(filepath.Join(d.runDir, DescendantsFile), b, 0o600)
}

// Watch looks at the tree every interval until ctx ends.
func (d *Descendants) Watch(ctx context.Context, every time.Duration) {
	d.look()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			d.look()
		}
	}
}

// ReadDescendants reads descendants.json.
func ReadDescendants(runDir string) []proctree.Proc {
	b, err := readNoFollow(filepath.Join(runDir, DescendantsFile), maxRecordBytes)
	if err != nil {
		return nil
	}
	var out []proctree.Proc
	_ = json.Unmarshal(b, &out)
	return out
}

func readNoFollow(path string, limit int) ([]byte, error) {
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
