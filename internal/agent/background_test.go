package agent

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/policy"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/nagent/internal/tools"
)

// startedJobs takes a background job as the Manager would and runs
// nothing: what reached it is what the ladder let through.
type startedJobs struct{ commands []string }

func (s *startedJobs) StartJob(req tools.JobRequest) (tools.JobStarted, error) {
	f, _, err := req.OpenOutput("j1")
	if err != nil {
		return tools.JobStarted{}, err
	}
	_ = f.Close()
	req.Release()
	s.commands = append(s.commands, req.Command)
	return tools.JobStarted{ID: "j1", Timeout: time.Hour}, nil
}

// backgroundAgent is commandAgent with the background form offered: a
// confined shell and a work directory.
func backgroundAgent(t *testing.T, mb *mockBackend, gate Approver, toolPol, cmdPol map[string]string, auto bool) (*Agent, *startedJobs) {
	t.Helper()
	reg, err := tools.New(t.TempDir(),
		func(ctx context.Context, command string) *exec.Cmd {
			return exec.CommandContext(ctx, "/bin/echo", "ran")
		}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	reg.SetLaneExec(func(ctx context.Context, command string, lane sandbox.Lane) *exec.Cmd {
		return exec.CommandContext(ctx, "/bin/echo", "ran")
	}, sandbox.Enforcement{Confined: true, ReadLane: true})
	if err := reg.UseWorkDir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	jobs := &startedJobs{}
	reg.SetBackground(jobs)
	p, _, err := policy.Build(toolPol, nil, cmdPol, false)
	if err != nil {
		t.Fatal(err)
	}
	return New(Options{Backend: mb, Registry: reg, Gate: gate, System: "s",
		MaxTurns: 5, Policy: p, AutoApprove: auto}), jobs
}

func backgroundRun(command, access string) *mockBackend {
	return &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c", Name: tools.ShellExecName,
			Args: map[string]any{"command": command, "access": access, "background": true, PurposeArg: "running the tests"}}}},
		{Content: "done"},
	}}
}

// Design §20.16: approval, the policies and learned rules apply to a
// background call as to any shell_exec call — the ladder decides before
// the job is handed over, and the operator is told it runs behind.
func TestBackgroundCallsGoThroughTheLadder(t *testing.T) {
	t.Run("asked, and told it runs in the background", func(t *testing.T) {
		gate := &recordingGate{}
		a, jobs := backgroundAgent(t, backgroundRun("go test ./...", "write"), gate, nil, nil, false)
		if _, err := a.Run(context.Background(), "test it", nil); err != nil {
			t.Fatal(err)
		}
		if len(gate.asked) != 1 || !strings.Contains(gate.asked[0], "runs in the background") {
			t.Fatalf("asked %v", gate.asked)
		}
		if len(jobs.commands) != 0 {
			t.Fatalf("a denied call started %v", jobs.commands)
		}
	})
	t.Run("a learned never", func(t *testing.T) {
		gate := &recordingGate{}
		a, jobs := backgroundAgent(t, backgroundRun("go test ./...", "write"), gate, nil,
			map[string]string{"go test": "never"}, false)
		if _, err := a.Run(context.Background(), "test it", nil); err != nil {
			t.Fatal(err)
		}
		if len(gate.asked) != 0 || len(jobs.commands) != 1 || jobs.commands[0] != "go test ./..." {
			t.Fatalf("asked %v, started %v", gate.asked, jobs.commands)
		}
	})
	t.Run("always beats the read lane and auto mode", func(t *testing.T) {
		gate := &recordingGate{}
		mb := backgroundRun("ls", "read")
		a, jobs := backgroundAgent(t, mb, gate, map[string]string{tools.ShellExecName: "always"}, nil, true)
		if _, err := a.Run(context.Background(), "list it", nil); err != nil {
			t.Fatal(err)
		}
		if len(gate.asked) != 1 || len(jobs.commands) != 0 {
			t.Fatalf("asked %v, started %v", gate.asked, jobs.commands)
		}
		if len(mb.calls) != 2 {
			t.Errorf("%d backend calls, want 2 — a review was spent on a settled question", len(mb.calls))
		}
	})
	t.Run("a read-lane call needs no approval", func(t *testing.T) {
		gate := &recordingGate{}
		a, jobs := backgroundAgent(t, backgroundRun("ls", "read"), gate, nil, nil, false)
		if _, err := a.Run(context.Background(), "list it", nil); err != nil {
			t.Fatal(err)
		}
		if len(gate.asked) != 0 || len(jobs.commands) != 1 {
			t.Fatalf("asked %v, started %v", gate.asked, jobs.commands)
		}
	})
}
