package tools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/sandbox"
)

// fakeJobs takes the request as the Manager would: it makes the output
// file and builds the command, and runs nothing.
type fakeJobs struct {
	req  JobRequest
	cmd  *exec.Cmd
	file *os.File
	path string
	err  error
}

func (f *fakeJobs) StartJob(req JobRequest) (JobStarted, error) {
	f.req = req
	var err error
	f.file, f.path, err = req.OpenOutput("j1")
	if err != nil {
		return JobStarted{}, err
	}
	f.cmd = req.Build(context.Background())
	if f.err != nil {
		_ = f.file.Close()
		return JobStarted{}, f.err
	}
	t := req.Timeout
	if t == 0 {
		t = time.Hour
	}
	return JobStarted{ID: "j1", Timeout: t}, nil
}

func shellProps(t *testing.T, r *Registry) map[string]any {
	t.Helper()
	tool, ok := r.Get(ShellExecName)
	if !ok {
		t.Fatal("no shell_exec")
	}
	return tool.Parameters["properties"].(map[string]any)
}

func TestBackgroundIsNotOfferedByDefault(t *testing.T) {
	r, work := registryWithWorkDir(t)
	props := shellProps(t, r)
	if _, ok := props[BackgroundArg]; ok {
		t.Fatal("background is declared without SetBackground")
	}
	for _, args := range []map[string]any{
		{"command": "true", "background": true},
		{"command": "true", "background": false},
		{"command": "true", "timeout_sec": float64(5)},
	} {
		if _, err := run(t, r, ShellExecName, args); err == nil || !strings.Contains(err.Error(), "not offered") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if entries, _ := os.ReadDir(work); len(entries) != 0 {
		t.Fatal("a refused call left a file")
	}
}

func TestSetBackgroundDeclaresTheForm(t *testing.T) {
	r := newRegistry(t)
	before, _ := r.Get(ShellExecName)
	r.SetBackground(&fakeJobs{})
	props := shellProps(t, r)
	if props[BackgroundArg].(map[string]any)["type"] != "boolean" || props[JobTimeoutArg].(map[string]any)["type"] != "integer" {
		t.Fatalf("%+v", props)
	}
	if _, ok := props["command"]; !ok {
		t.Fatal("the existing arguments were lost")
	}
	// The declaration the registry held before is not changed under a
	// reader that copied it.
	if _, ok := before.Parameters["properties"].(map[string]any)[BackgroundArg]; ok {
		t.Fatal("the earlier declaration was changed in place")
	}
	tool, _ := r.Get(ShellExecName)
	if note := tool.Annotate(map[string]any{"command": "x", "background": true}); !strings.Contains(note, "runs in the background") {
		t.Fatalf("%q", note)
	}
	if note := tool.Annotate(map[string]any{"command": "x"}); note != "" {
		t.Fatalf("%q", note)
	}
}

var startedRe = regexp.MustCompile(`^started background job j1 in the write lane; it is stopped after 1m0s\. .*END YOUR TURN`)

func TestBackgroundHandsTheCallOver(t *testing.T) {
	r, work := registryWithWorkDir(t)
	var lanes []sandbox.Lane
	r.SetLaneExec(func(ctx context.Context, command string, lane sandbox.Lane) *exec.Cmd {
		lanes = append(lanes, lane)
		return exec.CommandContext(ctx, "/bin/sh", "-c", command)
	}, sandbox.Enforcement{Confined: true, ReadLane: true})
	jobs := &fakeJobs{}
	r.SetBackground(jobs)
	out, err := run(t, r, ShellExecName, map[string]any{"command": "make all", "access": "write", "background": true, "timeout_sec": float64(60)})
	if err != nil {
		t.Fatal(err)
	}
	if !startedRe.MatchString(out) {
		t.Fatalf("%q", out)
	}
	if jobs.req.Command != "make all" || jobs.req.Lane != "write" || jobs.req.Timeout != time.Minute {
		t.Fatalf("%+v", jobs.req)
	}
	// Built in its lane, in the project, hardened like every call.
	if len(lanes) != 1 || lanes[0] != sandbox.LaneWrite {
		t.Fatalf("lanes %v", lanes)
	}
	if jobs.cmd.Dir != r.ProjectDir() || !jobs.cmd.SysProcAttr.Setsid || jobs.cmd.WaitDelay != ShellWaitDelay || jobs.cmd.Cancel == nil {
		t.Fatalf("%+v", jobs.cmd)
	}
	// The output file: in the work directory, private, readable back.
	defer func() { _ = jobs.file.Close() }()
	if filepath.Dir(jobs.path) != work || !strings.HasPrefix(filepath.Base(jobs.path), "background-j1-") {
		t.Fatalf("%s", jobs.path)
	}
	st, err := os.Stat(jobs.path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	if _, err := jobs.file.WriteString("abc"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	if _, err := jobs.file.ReadAt(buf, 0); err != nil || string(buf) != "abc" {
		t.Fatalf("%q %v", buf, err)
	}
	// The job holds the work directory until it releases it.
	h := r.workRoot
	if h.refs.Load() != 1 {
		t.Fatalf("refs %d", h.refs.Load())
	}
	jobs.req.Release()
	if h.refs.Load() != 0 {
		t.Fatalf("refs %d after release", h.refs.Load())
	}
}

func TestBackgroundRefusals(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		enf  sandbox.Enforcement
		work bool
		want string
	}{
		{"operator lane", map[string]any{"access": "operator", "background": true}, sandbox.Enforcement{Confined: true}, true, "operator lane cannot run in the background"},
		{"unconfined", map[string]any{"background": true}, sandbox.Enforcement{}, true, "needs the sandbox"},
		{"no work directory", map[string]any{"background": true}, sandbox.Enforcement{Confined: true}, false, "needs the session work directory"},
		{"timeout alone", map[string]any{"timeout_sec": float64(5)}, sandbox.Enforcement{Confined: true}, true, "only with background: true"},
		{"timeout with false", map[string]any{"background": false, "timeout_sec": float64(5)}, sandbox.Enforcement{Confined: true}, true, "only with background: true"},
		{"not a bool", map[string]any{"background": "yes"}, sandbox.Enforcement{Confined: true}, true, "true or false"},
		{"zero timeout", map[string]any{"background": true, "timeout_sec": float64(0)}, sandbox.Enforcement{Confined: true}, true, "at least 1"},
		{"fractional timeout", map[string]any{"background": true, "timeout_sec": 1.5}, sandbox.Enforcement{Confined: true}, true, "whole number"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var r *Registry
			if c.work {
				r, _ = registryWithWorkDir(t)
			} else {
				r = newRegistry(t)
			}
			r.SetLaneExec(func(ctx context.Context, command string, lane sandbox.Lane) *exec.Cmd {
				return exec.CommandContext(ctx, "/bin/sh", "-c", command)
			}, c.enf)
			jobs := &fakeJobs{}
			r.SetBackground(jobs)
			args := map[string]any{"command": "true"}
			for k, v := range c.args {
				args[k] = v
			}
			_, err := run(t, r, ShellExecName, args)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%v", err)
			}
			if jobs.req.Command != "" {
				t.Fatal("a refused call reached the background")
			}
			if r.workRoot != nil && r.workRoot.refs.Load() != 0 {
				t.Fatal("a refused call kept the work directory held")
			}
		})
	}
}

func TestAFailedStartLeavesNothing(t *testing.T) {
	r, work := registryWithWorkDir(t)
	jobs := &fakeJobs{err: errors.New("4 background jobs are already running")}
	r.SetBackground(jobs)
	_, err := run(t, r, ShellExecName, map[string]any{"command": "true", "background": true})
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("%v", err)
	}
	if entries, _ := os.ReadDir(work); len(entries) != 0 {
		t.Fatalf("the output file of a job that never started was left: %v", entries)
	}
	if r.workRoot.refs.Load() != 0 {
		t.Fatal("the work directory is still held")
	}
}

func TestBackgroundFalseRunsInTheForeground(t *testing.T) {
	r, _ := registryWithWorkDir(t)
	jobs := &fakeJobs{}
	r.SetBackground(jobs)
	out, err := run(t, r, ShellExecName, map[string]any{"command": "echo fg", "background": false})
	if err != nil || out != "fg\n" || jobs.req.Command != "" {
		t.Fatalf("%q %v", out, err)
	}
}
