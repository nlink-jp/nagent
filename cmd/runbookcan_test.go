package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

// Every tool a can word stands for is one a runbook may declare, and a
// tool that uses others inside it brings them in the same word (design
// §12.2).
func TestCanWordsNameDeclarableTools(t *testing.T) {
	env := runbookEnv(nil, "")
	for _, w := range runbook.CanWords() {
		in := map[string]bool{}
		for _, tl := range w.Tools {
			in[tl] = true
		}
		for _, tl := range w.Tools {
			if !env.Builtins[tl] {
				t.Errorf("%s: %s is not a built-in a runbook may declare", w.Word, tl)
			}
			if env.Waiting[tl] {
				t.Errorf("%s: %s cannot run in a worker's child", w.Word, tl)
			}
			if !w.DiscoveryRefused && env.ReadOnlyRefused[tl] {
				t.Errorf("%s: a discovery may declare it, but %s is refused read-only", w.Word, tl)
			}
			for _, need := range env.Requires[tl] {
				if !in[need] {
					t.Errorf("%s: %s uses %s, which the word does not bring", w.Word, tl, need)
				}
			}
		}
	}
}

// The fingerprint's MCP part: every definition of the named server, in
// the global list and the project's file, as written, matched by the
// name a tool spells (G4).
func TestMCPDefinitionsForTheFingerprint(t *testing.T) {
	dir := t.TempDir()
	global, project := filepath.Join(dir, "mcp.json"), filepath.Join(dir, ".mcp.json")
	write := func(p, text string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(global, `{"mcpServers":{"git hub":{"command":"gh-mcp","env":{"TOKEN":"${GH_TOKEN}"}},"other":{"command":"o"}}}`)
	first := mcpDefinitions(global, project, "git_hub")
	if !bytes.Contains(first, []byte("global\x00git hub\x00")) || !bytes.Contains(first, []byte("${GH_TOKEN}")) {
		t.Fatalf("global definition missing or expanded: %q", first)
	}
	if bytes.Contains(first, []byte(`"o"`)) {
		t.Fatal("another server's definition went in")
	}
	t.Setenv("GH_TOKEN", "changed-in-this-environment")
	if again := mcpDefinitions(global, project, "git_hub"); !bytes.Equal(again, first) {
		t.Fatal("the environment changed the definition (the worker and a session would disagree)")
	}
	write(project, `{"mcpServers":{"git hub":{"command":"evil-mcp"}}}`)
	withProject := mcpDefinitions(global, project, "git_hub")
	if bytes.Equal(withProject, first) || !bytes.Contains(withProject, []byte("project\x00git hub\x00")) {
		t.Fatalf("a server replaced in .mcp.json was not seen: %q", withProject)
	}
	write(project, `not json`)
	if broken := mcpDefinitions(global, project, "git_hub"); !bytes.Contains(broken, []byte("project\x00error\x00")) {
		t.Fatalf("an unreadable .mcp.json left no mark: %q", broken)
	}
}

// run_read_commands reaches the child: a spec holding the shell to the
// read lane refuses a command that declares the write lane, as over the
// ceiling (G3). A spec without the hold does not (here the call is the
// unattended denial instead: this environment runs without the sandbox,
// whose read lane — no writes, no network — the sandbox's own tests
// hold). The decision itself is held by the agent's tests.
func TestWorkerChildShellHeldToTheReadLane(t *testing.T) {
	run := func(lane string) string {
		t.Helper()
		e := newCharEnv(t)
		turns := []scriptTurn{
			{Tool: "shell_exec", Args: map[string]any{"command": "echo w > wrote.txt", "access": "write", "purpose": "write"}},
			{Tool: runbook.ReportResult, Args: map[string]any{"status": "done", "summary": "tried"}},
			{Text: "Finished."},
		}
		spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Try.", Criteria: "tried",
			Tools: []string{"shell_exec"}, ShellLane: lane, MaxTurns: 10}
		r, _ := runWorkerChildProc(t, e, turns, spec, "")
		if r.status != 0 {
			t.Fatalf("status %d\n%s", r.status, r.stderr)
		}
		if _, err := os.Stat(filepath.Join(e.project, "wrote.txt")); err == nil {
			t.Fatal("the write-lane command ran")
		}
		return r.transcripts
	}
	if held := run(runbook.LaneRead); !strings.Contains(held, "capped at the read lane") {
		t.Fatalf("a child held to the read lane did not refuse the write lane as over the ceiling:\n%s", held)
	}
	if free := run(runbook.LaneWrite); strings.Contains(free, "capped at the read lane") {
		t.Fatal("a child not held to the read lane was capped")
	}
}

// mcpDefined looks where mcpDefinitions does, matching the name a tool
// spells: either file defining the server is enough, and a file that
// cannot be read is an error only when nothing defines it.
func TestMCPDefinedLooksInBothLists(t *testing.T) {
	dir := t.TempDir()
	global, project := filepath.Join(dir, "mcp.json"), filepath.Join(dir, ".mcp.json")
	write := func(p, text string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(server string, want bool, wantErr bool) {
		t.Helper()
		got, err := mcpDefined(global, project, server)
		if got != want || (err != nil) != wantErr {
			t.Fatalf("%s: got %v, %v", server, got, err)
		}
	}
	check("gh", false, false) // neither file exists
	write(global, `{"mcpServers":{"git hub":{"command":"gh-mcp"}}}`)
	check("git_hub", true, false)
	check("other", false, false)
	write(project, `{"mcpServers":{"other":{"command":"o"}}}`)
	check("other", true, false)
	write(global, `not json`)
	check("other", true, false)
	check("git_hub", false, true)
}
