package tools

// shell_exec's background form (design §20.8): the call is approved,
// judged and confined like any shell_exec call, and then handed to the
// session's background work instead of being waited for. The work
// itself — the process, its watch, its time limit, its notice — is
// internal/background's; this package only says how to build the
// command and where its output goes, since both are the registry's.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"time"

	"github.com/nlink-jp/nagent/internal/sandbox"
)

// JobRequest is one shell command for the background.
type JobRequest struct {
	Command string
	Lane    string
	// Timeout is the model's shorter limit, zero for the session's.
	Timeout time.Duration
	// Build makes the command bound to ctx — the job's own context, not
	// the turn's — in its lane, in the project, hardened like every
	// shell_exec command (its own session, killed by group, WaitDelay).
	Build func(ctx context.Context) *exec.Cmd
	// OpenOutput creates the job's output file in the work directory, named
	// for id, private (0600), open for reading and writing.
	OpenOutput func(id string) (*os.File, string, error)
	// Release gives back the work directory the job holds. Call it once,
	// when the job has ended.
	Release func()
}

// JobStarted is what the call returns to the model.
type JobStarted struct {
	ID      string
	Timeout time.Duration
}

// BackgroundJobs starts background work: internal/background's Manager.
type BackgroundJobs interface {
	StartJob(JobRequest) (JobStarted, error)
}

// Argument names of the background form.
const (
	BackgroundArg = "background"
	JobTimeoutArg = "timeout_sec"
)

// SetBackground offers shell_exec's background form (design §20.8,
// §20.13): the arguments join the declaration and the approval says the
// command runs in the background. Call it before the agent reads the
// declarations — they do not change during a session (addendum C).
// Without it the arguments are not declared, and a call passing them
// is refused.
func (r *Registry) SetBackground(j BackgroundJobs) {
	r.toolsMu.Lock()
	defer r.toolsMu.Unlock()
	r.background = j
	t, ok := r.tools[ShellExecName]
	if !ok {
		return
	}
	params := map[string]any{}
	for k, v := range t.Parameters {
		params[k] = v
	}
	props := map[string]any{}
	if old, ok := params["properties"].(map[string]any); ok {
		for k, v := range old {
			props[k] = v
		}
	}
	props[BackgroundArg] = map[string]any{
		"type": "boolean",
		"description": "true runs the command in the background: the call returns a job id at once and the command keeps running after your turn; " +
			"a note arrives when it ends. Use it for commands that take minutes (builds, long tests, downloads), then END YOUR TURN — do not call tools to wait. " +
			"Not in the operator lane. background_job lists, reads and stops jobs.",
	}
	props[JobTimeoutArg] = map[string]any{
		"type":        "integer",
		"minimum":     1,
		"description": "With background: stop the job after this many seconds (counted while the machine is awake). Only shortens the session's limit.",
	}
	params["properties"] = props
	nt := *t
	nt.Parameters = params
	nt.Annotate = func(args map[string]any) string {
		if on, _ := args[BackgroundArg].(bool); on {
			return "runs in the background: the call returns at once and the command keeps running after this turn"
		}
		return ""
	}
	r.tools[ShellExecName] = &nt
}

// backgroundArgs reads the background form's arguments: whether the
// call asks for it, and the shorter limit. Passing either where the form
// is not offered is refused, like any argument the declaration lacks.
func (r *Registry) backgroundArgs(args map[string]any) (on bool, timeout time.Duration, err error) {
	v, has := args[BackgroundArg]
	_, hasTimeout := args[JobTimeoutArg]
	if !has && !hasTimeout {
		return false, 0, nil
	}
	if r.backgroundJobs() == nil {
		return false, 0, errors.New("background work is not offered in this session; run the command without background")
	}
	if has {
		b, ok := v.(bool)
		if !ok {
			return false, 0, errors.New("background must be true or false")
		}
		on = b
	}
	if hasTimeout {
		if !on {
			return false, 0, errors.New("timeout_sec applies only with background: true")
		}
		f, ok := args[JobTimeoutArg].(float64)
		if !ok || f < 1 || f != math.Trunc(f) || f > math.MaxInt32 {
			return false, 0, errors.New("timeout_sec must be a whole number of seconds, at least 1")
		}
		timeout = time.Duration(f) * time.Second
	}
	return on, timeout, nil
}

func (r *Registry) backgroundJobs() BackgroundJobs {
	if r.parent != nil {
		return r.parent.backgroundJobs()
	}
	r.toolsMu.RLock()
	defer r.toolsMu.RUnlock()
	return r.background
}

// startBackground hands an approved shell_exec call to the background.
// Its output always goes to a file, so it is refused where shell_exec
// never writes output to disk: the operator lane, which may read
// credentials (gem-agent ADR-0085), and an unconfined shell.
func (r *Registry) startBackground(command string, lane sandbox.Lane, timeout time.Duration) (string, error) {
	if lane == sandbox.LaneOperator {
		return "", errors.New("the operator lane cannot run in the background: its output may carry credentials and is never written to disk; run it in the foreground")
	}
	if !r.Confined() {
		return "", errors.New("background work needs the sandbox: unsandboxed output is never written to disk; run the command in the foreground")
	}
	dir, h := r.acquireWorkRoot()
	if h == nil {
		return "", errors.New("background work needs the session work directory, and there is none; run the command in the foreground")
	}
	laneExec, _ := r.laneState()
	var made string // the output file, removed if the job never starts
	req := JobRequest{
		Command: command,
		Lane:    lane.String(),
		Timeout: timeout,
		Build: func(ctx context.Context) *exec.Cmd {
			var cmd *exec.Cmd
			if laneExec != nil {
				cmd = laneExec(ctx, command, lane)
			} else {
				cmd = r.execFn(ctx, command)
			}
			cmd.Dir = r.projectDir
			hardenExec(cmd)
			return cmd
		},
		OpenOutput: func(id string) (*os.File, string, error) {
			var b [4]byte
			if _, err := rand.Read(b[:]); err != nil {
				return nil, "", err
			}
			name := fmt.Sprintf("background-%s-%s-%s.txt", id, time.Now().Format("20060102-150405"), hex.EncodeToString(b[:]))
			// Read and write: the job's output is read back from the same
			// descriptor, which a /clear that moves the file keeps valid.
			f, err := h.root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return nil, "", err
			}
			made = name
			return f, dir + string(os.PathSeparator) + name, nil
		},
		Release: h.release,
	}
	started, err := r.backgroundJobs().StartJob(req)
	if err != nil {
		if made != "" {
			_ = h.root.Remove(made)
		}
		h.release()
		return "", err
	}
	return fmt.Sprintf("started background job %s in the %s lane; it is stopped after %s. "+
		"A note arrives when it ends: END YOUR TURN now rather than calling tools to wait. "+
		"background_job with action output shows its output so far.",
		started.ID, lane, formatSeconds(started.Timeout)), nil
}

func formatSeconds(d time.Duration) string { return d.Round(time.Second).String() }
