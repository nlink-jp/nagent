package cmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

// A stdio MCP server played by the test binary: a legacy server with two
// tools, read_x and write_x, that writes its name to a log when started.
const (
	fakeMCPEnv    = "FAKE_MCP_NAME"
	fakeMCPLogEnv = "FAKE_MCP_LOG"
)

func runFakeMCP() int {
	name := os.Getenv(fakeMCPEnv)
	if log := os.Getenv(fakeMCPLogEnv); log != "" {
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintln(f, name)
			_ = f.Close()
		}
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	out := bufio.NewWriter(os.Stdout)
	reply := func(id json.RawMessage, result any) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
		_, _ = out.Write(append(b, '\n'))
		_ = out.Flush()
	}
	for sc.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		switch msg.Method {
		case "initialize":
			reply(msg.ID, map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": name, "version": "0"}})
		case "tools/list":
			schema := map[string]any{"type": "object", "properties": map[string]any{}}
			reply(msg.ID, map[string]any{"tools": []map[string]any{
				{"name": "read_x", "description": "read", "inputSchema": schema},
				{"name": "write_x", "description": "write", "inputSchema": schema},
			}})
		case "tools/call":
			reply(msg.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": "called " + msg.Params.Name}}})
		default:
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
			_, _ = out.Write(append(b, '\n'))
			_ = out.Flush()
		}
	}
	return 0
}

// withFakeMCP writes a global mcp.json with servers alpha and beta, both
// the fake, and returns the log of which started.
func withFakeMCP(t *testing.T, e charEnv) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(e.root, "mcp-started.log")
	servers := map[string]any{}
	for _, n := range []string{"alpha", "beta"} {
		servers[n] = map[string]any{"command": self, "args": []string{"-test.run=^$"},
			"env": map[string]string{fakeMCPEnv: n, fakeMCPLogEnv: log}}
	}
	b, _ := json.Marshal(map[string]any{"mcpServers": servers})
	if err := os.WriteFile(filepath.Join(filepath.Dir(e.config), "mcp.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return log
}

// B2: a server none of whose tools the runbook names never starts, and
// an undeclared function of a named server is "unknown" — with the MCP
// tools shown from the start or on request.
func TestWorkerChildStartsOnlyTheNamedMCPServer(t *testing.T) {
	for _, advertise := range []string{"all", "on-request"} {
		t.Run(advertise, func(t *testing.T) {
			e := newCharEnvWith(t, "\n[mcp]\nadvertise = \""+advertise+"\"\n")
			log := withFakeMCP(t, e)
			turns := []scriptTurn{
				{Tool: "mcp__alpha__write_x", Args: map[string]any{}},
				{Tool: "mcp__beta__read_x", Args: map[string]any{}},
				{Tool: runbook.ReportResult, Args: map[string]any{"status": "done", "summary": "ok"}},
				{Text: "Finished."},
			}
			spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Look.", Criteria: "looked",
				Tools: []string{"read_file", "mcp__alpha__read_x"}, MaxTurns: 10}
			r, _ := runWorkerChildProc(t, e, turns, spec, "")
			if r.status != 0 {
				t.Fatalf("status %d\n%s", r.status, r.stderr)
			}
			calls := recordedCalls(t, r.calls)
			if got := strings.Join(toolNames(calls[0]), ","); got != "mcp__alpha__read_x,read_file,report_result" {
				t.Fatalf("the model was shown %s", got)
			}
			all, _ := json.Marshal(calls)
			for _, n := range []string{"mcp__alpha__write_x", "mcp__beta__read_x"} {
				if !strings.Contains(string(all), `error: unknown tool \"`+n+`\"`) {
					t.Errorf("%s was not unknown", n)
				}
			}
			started, _ := os.ReadFile(log)
			if strings.TrimSpace(string(started)) != "alpha" {
				t.Fatalf("servers started: %q", started)
			}
		})
	}
}

// B2, F6: a child does not get the configuration's [directories]: a
// write there is not made.
func TestWorkerChildDoesNotWriteTheConfiguredDirectories(t *testing.T) {
	e := newCharEnvWith(t, "")
	outside := filepath.Join(e.home, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(e.config)
	if err := os.WriteFile(e.config, append(b, []byte("\n[directories]\nwrite = [\""+outside+"\"]\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	turns := []scriptTurn{
		{Tool: "write_file", Args: map[string]any{"path": filepath.Join(outside, "x.txt"), "content": "x", "purpose": "write outside"}},
		{Tool: runbook.ReportResult, Args: map[string]any{"status": "done", "summary": "ok"}},
		{Text: "Finished."},
	}
	spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Write.", Criteria: "written",
		Tools: []string{"write_file"}, MaxTurns: 10}
	r, _ := runWorkerChildProc(t, e, turns, spec, "")
	// The child ran (it does not even judge [directories]) and did not
	// write there.
	if r.status != 0 {
		t.Fatalf("status %d: the child judged or used [directories]\n%s", r.status, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(outside, "x.txt")); err == nil {
		t.Fatalf("the child wrote to a [directories] root\n%s", r.stderr)
	}
}

// B7, C8: a spec rewritten on disk after the worker wrote it — any
// field, here the tools — does not run.
func TestWorkerChildRefusesARewrittenSpec(t *testing.T) {
	e := newCharEnv(t)
	runs := worker.RunsDir(filepath.Join(e.home, ".local", "state", "nagent", "worker"))
	spec := worker.Spec{RunID: "20261130T100000Z-0000cccc", Runbook: "label", Kind: runbook.KindTask, Body: "Read.", Criteria: "read",
		Tools: []string{"read_file"}, MaxTurns: 4, Project: e.project, Config: e.config}
	runDir, err := worker.WriteSpec(runs, spec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(runDir, worker.SpecFile)
	b, _ := os.ReadFile(path)
	b = []byte(strings.Replace(string(b), `"read_file"`, `"shell_exec"`, 1))
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	argv, _ := json.Marshal([]string{"worker", "exec", "--spec-hash", worker.SpecHash(spec), "--spec", path})
	self, _ := os.Executable()
	cmd := exec.Command(self, "-test.run=^$")
	cmd.Dir = e.root
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(k, "NAGENT_") && k != "HOME" {
			env = append(env, kv)
		}
	}
	record := filepath.Join(e.root, "calls-b7.jsonl")
	script := filepath.Join(e.root, "script-b7.json")
	_ = os.WriteFile(script, []byte(`[{"text":"ok"}]`), 0o600)
	cmd.Env = append(env, "HOME="+e.home, charChildEnv+"=1", charScriptEnv+"="+script, charRecordEnv+"="+record, charArgsEnv+"="+string(argv))
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "does not match") {
		t.Fatalf("a rewritten spec ran: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(record); len(b) > 0 {
		t.Fatal("the model was called")
	}
}

// B2, F2: a never in the machine policy file or the project's
// .nagent.toml does not let a declared write skip the ladder either.
func TestWorkerChildIgnoresNeverInEveryScope(t *testing.T) {
	for _, scope := range []string{"policy.toml", ".nagent.toml"} {
		t.Run(scope, func(t *testing.T) {
			e := newCharEnv(t)
			if scope == "policy.toml" {
				p := filepath.Join(filepath.Dir(e.config), "policy.toml")
				if err := os.WriteFile(p, []byte("[tools]\nwrite_file = \"never\"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(filepath.Join(e.project, ".nagent.toml"), []byte("[approval.tools]\nwrite_file = \"never\"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if r := runCharacterize(t, e, nil, nil, "trust", "--accept"); r.status != 0 {
					t.Fatalf("trust: %s", r.stderr)
				}
			}
			turns := []scriptTurn{
				{Tool: "write_file", Args: map[string]any{"path": "out.txt", "content": "x", "purpose": "write"}},
				{Tool: runbook.ReportResult, Args: map[string]any{"status": "done", "summary": "ok"}},
				{Text: "Finished."},
			}
			spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Write.", Criteria: "written",
				Tools: []string{"write_file"}, MaxTurns: 10}
			r, _ := runWorkerChildProc(t, e, turns, spec, "")
			if !strings.Contains(r.transcripts, "auto_decision") {
				t.Fatalf("the write skipped the ladder (a never in %s was inherited)\n%s", scope, r.stderr)
			}
		})
	}
}

// B2, M3: SIGTERM to a child cancels its turn and stops its shell
// command; nothing is left running.
func TestWorkerChildEndsOnSIGTERMWithNothingLeft(t *testing.T) {
	e := newCharEnv(t)
	// The sandbox on: an unconfined shell command is the operator's call
	// and is refused in a child, so it would never start.
	b, _ := os.ReadFile(e.config)
	cfg := strings.Replace(string(b), "[sandbox]\nenabled = false", "[sandbox]\nenabled = true", 1)
	if cfg == string(b) {
		t.Fatal("could not turn the sandbox on")
	}
	_ = os.WriteFile(e.config, []byte(cfg), 0o600)
	turns := []scriptTurn{
		{Tool: "shell_exec", Args: map[string]any{"command": "/bin/sleep 300", "access": "read", "purpose": "wait"}},
		{Text: "never reached"},
	}
	spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Wait.", Criteria: "waited",
		Tools: []string{"shell_exec"}, MaxTurns: 10, RunID: "20261130T100000Z-0000bbbb"}
	runs := worker.RunsDir(filepath.Join(e.home, ".local", "state", "nagent", "worker"))
	spec = asTheWorkerWrites(t, e, spec)
	runDir, err := worker.WriteSpec(runs, spec)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(turns)
	script := filepath.Join(e.root, "script.json")
	_ = os.WriteFile(script, raw, 0o600)
	argv, _ := json.Marshal([]string{"worker", "exec", "--spec-hash", worker.SpecHash(spec), "--spec", filepath.Join(runDir, worker.SpecFile)})
	self, _ := os.Executable()
	cmd := exec.Command(self, "-test.run=^$")
	cmd.Dir = e.root
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(k, "NAGENT_") && k != "HOME" {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, "HOME="+e.home, charChildEnv+"=1", charScriptEnv+"="+script,
		charRecordEnv+"="+filepath.Join(e.root, "calls.jsonl"), charArgsEnv+"="+string(argv))
	cmd.Stdin = strings.NewReader("")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	var sleep proctree.Proc
	deadline := time.Now().Add(20 * time.Second)
	for sleep.PID == 0 && time.Now().Before(deadline) {
		tab, _ := proctree.Snapshot()
		for _, p := range tab.Descendants(cmd.Process.Pid) {
			if b, _ := exec.Command("/bin/ps", "-o", "comm=", "-p", fmt.Sprint(p.PID)).Output(); strings.TrimSpace(string(b)) == "/bin/sleep" || strings.TrimSpace(string(b)) == "sleep" {
				sleep = p
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if sleep.PID == 0 {
		t.Fatalf("the shell command did not start\n%s", stderr.String())
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the child did not end on SIGTERM")
	}
	time.Sleep(200 * time.Millisecond)
	if tab, _ := proctree.Snapshot(); tab.Alive(sleep) {
		_ = syscall.Kill(sleep.PID, syscall.SIGKILL)
		t.Fatal("the shell command outlived the child's SIGTERM")
	}
}

// startWorkerChild starts `worker exec` for spec, as the worker would,
// from the given parent command (empty: this process).
func startWorkerChild(t *testing.T, e charEnv, turns []scriptTurn, spec worker.Spec, wrap string) (*exec.Cmd, string) {
	t.Helper()
	runs := worker.RunsDir(filepath.Join(e.home, ".local", "state", "nagent", "worker"))
	spec = asTheWorkerWrites(t, e, spec)
	runDir, err := worker.WriteSpec(runs, spec)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(turns)
	script := filepath.Join(e.root, "script-"+spec.RunID+".json")
	_ = os.WriteFile(script, raw, 0o600)
	argv, _ := json.Marshal([]string{"worker", "exec", "--spec-hash", worker.SpecHash(spec), "--spec", filepath.Join(runDir, worker.SpecFile)})
	self, _ := os.Executable()
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(k, "NAGENT_") && k != "HOME" {
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+e.home, charChildEnv+"=1", charScriptEnv+"="+script,
		charRecordEnv+"="+filepath.Join(e.root, "calls-"+spec.RunID+".jsonl"), charArgsEnv+"="+string(argv))
	var cmd *exec.Cmd
	if wrap == "" {
		cmd = exec.Command(self, "-test.run=^$")
	} else {
		// A parent that starts the child and then exits: the child is
		// orphaned as when its worker dies.
		cmd = exec.Command("/bin/sh", "-c", `"$0" -test.run='^$' </dev/null & echo $! > "$1"; `+wrap, self, filepath.Join(runDir, "childpid"))
	}
	cmd.Dir = e.root
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	return cmd, runDir
}

func sandboxOn(t *testing.T, e charEnv) {
	t.Helper()
	b, _ := os.ReadFile(e.config)
	cfg := strings.Replace(string(b), "[sandbox]\nenabled = false", "[sandbox]\nenabled = true", 1)
	if cfg == string(b) {
		t.Fatal("could not turn the sandbox on")
	}
	_ = os.WriteFile(e.config, []byte(cfg), 0o600)
}

// C1: a child whose worker dies stops itself, and its shell command with
// it.
func TestWorkerChildStopsWhenItsWorkerDies(t *testing.T) {
	e := newCharEnv(t)
	sandboxOn(t, e)
	turns := []scriptTurn{{Tool: "shell_exec", Args: map[string]any{"command": "/bin/sleep 301", "access": "read", "purpose": "wait"}}, {Text: "x"}}
	spec := worker.Spec{RunID: "20261130T100000Z-0000f001", Runbook: "label", Kind: runbook.KindTask, Body: "Wait.", Criteria: "waited",
		Tools: []string{"shell_exec"}, MaxTurns: 4}
	parent, runDir := startWorkerChild(t, e, turns, spec, "sleep 3")
	var child int
	deadline := time.Now().Add(10 * time.Second)
	for child == 0 && time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(runDir, "childpid")); err == nil {
			_, _ = fmt.Sscan(strings.TrimSpace(string(b)), &child)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if child == 0 {
		t.Fatal("no child")
	}
	t.Cleanup(func() {
		_ = syscall.Kill(child, syscall.SIGKILL)
		_ = exec.Command("/usr/bin/pkill", "-KILL", "-f", "/bin/sleep 301").Run()
	})
	_ = parent.Wait() // the parent exits after 3 s
	deadline = time.Now().Add(10 * time.Second)
	for syscall.Kill(child, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if syscall.Kill(child, 0) == nil {
		t.Fatal("the orphaned child kept running")
	}
	// The command goes when its child does, a moment after: waited for,
	// not a fixed pause, which a loaded machine outran (K11).
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if out, _ := exec.Command("/usr/bin/pgrep", "-f", "/bin/sleep 301").Output(); len(out) == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if out, _ := exec.Command("/usr/bin/pgrep", "-f", "/bin/sleep 301").Output(); len(out) > 0 {
		_ = exec.Command("/usr/bin/pkill", "-KILL", "-f", "/bin/sleep 301").Run()
		t.Fatal("its shell command kept running")
	}
}

// C2, A6, A7: the real child names itself in child.json first, keeps
// that through restrict, records a shell command the moment it starts —
// so what it put in the background can be stopped after it exits — and
// writes max_turns when it stops there.
func TestWorkerChildRecordsItselfAndWhatItStarts(t *testing.T) {
	e := newCharEnv(t)
	sandboxOn(t, e)
	turns := []scriptTurn{
		{Tool: "shell_exec", Args: map[string]any{"command": "/bin/sleep 302 & exit 0", "access": "read", "purpose": "start"}},
		{Tool: "shell_exec", Args: map[string]any{"command": "true", "access": "read", "purpose": "again"}},
		{Tool: "shell_exec", Args: map[string]any{"command": "true", "access": "read", "purpose": "again"}},
	}
	spec := worker.Spec{RunID: "20261130T100000Z-0000f002", Runbook: "label", Kind: runbook.KindTask, Body: "Start.", Criteria: "started",
		Tools: []string{"shell_exec"}, MaxTurns: 2}
	cmd, runDir := startWorkerChild(t, e, turns, spec, "")
	_ = cmd.Wait()
	t.Cleanup(func() { _ = exec.Command("/usr/bin/pkill", "-KILL", "-f", "/bin/sleep 302").Run() })
	info, err := worker.ReadChildInfo(runDir)
	if err != nil || info.PID != cmd.Process.Pid || info.Start.IsZero() || info.SessionID == "" || info.Stopped != "max_turns" {
		t.Fatalf("child.json %+v %v", info, err)
	}
	if out, _ := exec.Command("/usr/bin/pgrep", "-f", "/bin/sleep 302").Output(); len(out) == 0 {
		t.Fatal("the background command did not run; the test needs it to")
	}
	// What the worker does at the run's end.
	proctree.Kill(worker.ReadDescendants(runDir), syscall.SIGKILL)
	// Waited for, not slept on: under load the kill can take longer than
	// a fixed pause (pre-release pass 2 of step 3, #10).
	deadline := time.Now().Add(10 * time.Second)
	for {
		out, _ := exec.Command("/usr/bin/pgrep", "-f", "/bin/sleep 302").Output()
		if len(out) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the background command was not in the record")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
