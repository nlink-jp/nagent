package worker

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/sandbox"
)

// CaffeinatePath is the system's caffeinate (design §10.5; M1).
const CaffeinatePath = "/usr/bin/caffeinate"

// ExecEnv is a child's environment (design §14.3, D2): the runtime's own
// variables are dropped (sandbox.ChildEnv), and so are GOOGLE_CLOUD_*
// and GOOGLE_VERTEX_BASE_URL, which would change where its Vertex
// client sends. A worker run by hand then gives its children what
// launchd gives them.
func ExecEnv(env []string) []string {
	var out []string
	for _, kv := range sandbox.ChildEnv(env) {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GOOGLE_CLOUD_") || name == "GOOGLE_VERTEX_BASE_URL" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// ExecLauncher starts `nagent worker exec` for a run, in its own process
// group, with caffeinate holding off idle sleep while it runs (design
// §11.5).
type ExecLauncher struct {
	// Binary is the nagent the worker runs as (its stable path).
	Binary string
	// Args replaces "worker exec" in tests; "--spec-hash <h> --spec
	// <file>" is appended.
	Args []string
	// Env is extra environment for the child (tests).
	Env []string
	// NoCaffeinate is for tests.
	NoCaffeinate bool
}

// Launch implements Launcher.
func (l ExecLauncher) Launch(spec Spec, runDir, stdin string) (ChildProc, error) {
	args := l.Args
	if args == nil {
		args = []string{"worker", "exec"}
	}
	// The spec's hash rides the command line, which nothing that writes
	// the state directory can change (C8); the path comes last.
	args = append(append([]string{}, args...), "--spec-hash", SpecHash(spec), "--spec", filepath.Join(runDir, SpecFile))
	cmd := exec.Command(l.Binary, args...)
	cmd.Dir = spec.Project
	cmd.Env = append(ExecEnv(os.Environ()), l.Env...)
	cmd.Stdin = strings.NewReader(stdin)
	out, errOut, err := openChildOutputs(runDir)
	if err != nil {
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = out, errOut
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The child is reaped even if something it started holds its output
	// pipe; Wait stops waiting for the pipe soon after (A12).
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		_ = out.Close()
		_ = errOut.Close()
		return nil, err
	}
	c := &execChild{cmd: cmd, done: make(chan struct{}), start: proctree.StartOf(cmd.Process.Pid)}
	if !l.NoCaffeinate {
		caff := exec.Command(CaffeinatePath, "-i", "-w", strconv.Itoa(cmd.Process.Pid))
		caff.Env = sandbox.ChildEnv(os.Environ())
		caff.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if caff.Start() == nil {
			c.caff = caff
			c.caffStart = proctree.StartOf(caff.Process.Pid)
			go func() { _ = caff.Wait() }()
		}
	}
	go func() {
		err := cmd.Wait()
		_ = out.Close()
		_ = errOut.Close()
		c.mu.Lock()
		c.code = 0
		if err != nil {
			c.code = -1
			if ee, ok := err.(*exec.ExitError); ok {
				c.code = ee.ExitCode()
			}
		}
		c.mu.Unlock()
		close(c.done)
	}()
	return c, nil
}

type execChild struct {
	cmd       *exec.Cmd
	start     time.Time
	caff      *exec.Cmd
	caffStart time.Time
	done      chan struct{}
	mu        sync.Mutex
	code      int
}

func (c *execChild) PID() int              { return c.cmd.Process.Pid }
func (c *execChild) Start() time.Time      { return c.start }
func (c *execChild) Done() <-chan struct{} { return c.done }
func (c *execChild) ExitCode() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.code
}
func (c *execChild) Signal(sig syscall.Signal) {
	select {
	case <-c.done:
		return
	default:
	}
	// Only while the group's leader is still the child: reaped but not
	// yet done, its group id could belong to another process (A12).
	if !c.start.IsZero() && !proctree.StartOf(c.cmd.Process.Pid).Equal(c.start) {
		return
	}
	_ = syscall.Kill(-c.cmd.Process.Pid, sig)
}
func (c *execChild) Companion() (int, time.Time) {
	if c.caff == nil {
		return 0, time.Time{}
	}
	return c.caff.Process.Pid, c.caffStart
}

// openChildOutputs opens a child's stdout and stderr files in its run
// directory, each held to its cap (design §11.5).
func openChildOutputs(runDir string) (out, errOut *cappedFile, err error) {
	out, err = newCappedFile(filepath.Join(runDir, StdoutFile), MaxStdout)
	if err != nil {
		return nil, nil, err
	}
	errOut, err = newCappedFile(filepath.Join(runDir, StderrFile), MaxStderr)
	if err != nil {
		_ = out.Close()
		return nil, nil, err
	}
	return out, errOut, nil
}

// cappedFile writes up to limit bytes to a file and counts the rest.
type cappedFile struct {
	f       *os.File
	limit   int64
	written int64
	dropped int64
}

func newCappedFile(path string, limit int64) (*cappedFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	return &cappedFile{f: f, limit: limit}, nil
}

func (c *cappedFile) Write(p []byte) (int, error) {
	room := c.limit - c.written
	if room <= 0 {
		c.dropped += int64(len(p))
		return len(p), nil
	}
	w := p
	if int64(len(w)) > room {
		w = w[:room]
	}
	n, err := c.f.Write(w)
	c.written += int64(n)
	c.dropped += int64(len(p) - len(w))
	if err != nil {
		return n, err
	}
	return len(p), nil
}

func (c *cappedFile) Close() error {
	if c.dropped > 0 {
		_, _ = io.WriteString(c.f, "\n[nagent: "+strconv.FormatInt(c.dropped, 10)+" more bytes not kept]\n")
	}
	return c.f.Close()
}
