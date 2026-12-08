package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

const altSet = `
[models.alt.main]
name = "alt-model"
[models.alt.risk]
name = "alt-judge"
`

// setSpec is a task spec on the named set, with the destinations the
// worker would have loaded from e's configuration.
func setSpec(t *testing.T, e charEnv, name string) worker.Spec {
	t.Helper()
	cfg, err := config.Load(e.config)
	if err != nil {
		t.Fatal(err)
	}
	a, err := cfg.ModelSet(name)
	if err != nil {
		t.Fatalf("the model settings file %q: %v", name, err)
	}
	return worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Report.", Criteria: "reported",
		Tools: []string{"read_file"}, MaxTurns: 5, ModelSet: name, Dests: useDests(a)}
}

var reportTurns = []scriptTurn{
	{Tool: runbook.ReportResult, Args: map[string]any{"status": "done", "summary": "ok"}},
	{Text: "Finished."},
}

// The child runs on the runbook's model set, read as the worker reads
// the configuration: the shell's GOOGLE_CLOUD_* do not move it (design
// §14.3, §14.6).
func TestWorkerChildRunsOnItsModelSet(t *testing.T) {
	e := newCharEnvWith(t, altSet)
	t.Setenv("GOOGLE_CLOUD_PROJECT", "shell-project")
	for i, set := range []string{"alt", config.DefaultModelSet} {
		model := map[string]string{"alt": "alt-model", config.DefaultModelSet: "scripted-main"}[set]
		spec := setSpec(t, e, set)
		spec.RunID = fmt.Sprintf("20261130T100000Z-0000aa%02d", i)
		r, runDir := runWorkerChildProc(t, e, reportTurns, spec, "")
		if r.status != 0 {
			t.Fatalf("%s: status %d\n%s", set, r.status, r.stderr)
		}
		calls := recordedCalls(t, r.calls)
		if len(calls) == 0 || calls[0].Model != model {
			t.Fatalf("%s: the child ran on %+v", set, calls)
		}
		// Every use is the set's: the session's record names the risk
		// use's model too.
		parts := strings.Split(r.transcripts, "--- transcript ")
		last := parts[len(parts)-1]
		if judge := strings.Contains(last, `"model":"alt-judge"`); judge != (set == "alt") || !strings.Contains(last, `"model":"`+model+`"`) {
			t.Fatalf("%s: the risk use is not the set's:\n%s", set, r.transcripts)
		}
		if info, _ := worker.ReadChildInfo(runDir); info.Stopped != "" {
			t.Fatalf("%s: %+v", set, info)
		}
	}
	// A spec without the set's name is the default file's.
	spec := setSpec(t, e, config.DefaultModelSet)
	spec.ModelSet, spec.RunID = "", "20261130T100000Z-0000aa99"
	if r, _ := runWorkerChildProc(t, e, reportTurns, spec, ""); r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
}

// A set gone, or sending data elsewhere than when the worker loaded it,
// stops the child before any backend is called (design §14.6, decision
// Q14-4).
func TestWorkerChildStopsOnAChangedSet(t *testing.T) {
	e := newCharEnvWith(t, altSet)
	changed := setSpec(t, e, "alt")
	changed.Dests[0].Dest = "openai origin=http://localhost:1234"
	gone := setSpec(t, e, "alt")
	gone.ModelSet = "nowhere"
	short := setSpec(t, e, "alt")
	short.Dests = nil // a spec without destinations is not trusted
	for i, tc := range []struct {
		spec          worker.Spec
		reason, words string
	}{
		{changed, worker.ReasonModelSetChanged, "main: openai origin=http://localhost:1234 → vertex project=characterize-project"},
		{gone, worker.ReasonModelSetMissing, `"nowhere"`},
		{short, worker.ReasonModelSetChanged, "0 uses were loaded, 4 are configured"},
	} {
		tc.spec.RunID = fmt.Sprintf("20261130T100000Z-0000bb%02d", i)
		r, runDir := runWorkerChildProc(t, e, reportTurns, tc.spec, "")
		if r.status == 0 || strings.TrimSpace(r.calls) != "" {
			t.Fatalf("%s: status %d, calls %q", tc.reason, r.status, r.calls)
		}
		if info, _ := worker.ReadChildInfo(runDir); info.Stopped != tc.reason {
			t.Fatalf("%s: %+v", tc.reason, info)
		}
		// It says what the worker does with each kind of run, not only
		// a ledger task's review (found on the real machine: a timed run
		// is stopped).
		if !strings.Contains(r.stderr, tc.words) || !strings.Contains(r.stderr, bounceSettles) {
			t.Fatalf("%s: %s", tc.reason, r.stderr)
		}
	}
}

// A named MCP server redefined after the worker loaded the runbook stops
// the child before any backend or server is called; an unchanged one
// runs (design §14.13.3, V1).
func TestWorkerChildStopsOnAChangedMCPServer(t *testing.T) {
	e := newCharEnvWith(t, "")
	log := withFakeMCP(t, e)
	spec := asTheWorkerWrites(t, e, worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Look.", Criteria: "looked",
		Tools: []string{"read_file", "mcp__alpha__read_x"}, MaxTurns: 5, RunID: "20261130T100000Z-0000dd01"})
	// The global list changes after the worker loaded the set.
	path := filepath.Join(filepath.Dir(e.config), "mcp.json")
	b, _ := os.ReadFile(path)
	moved := strings.Replace(string(b), `"-test.run=^$"`, `"-test.run=^$","-test.v=false"`, 1)
	if moved == string(b) {
		t.Fatal("the fixture did not change")
	}
	if err := os.WriteFile(path, []byte(moved), 0o600); err != nil {
		t.Fatal(err)
	}
	r, runDir := runWorkerChildProc(t, e, reportTurns, spec, "")
	if r.status == 0 || strings.TrimSpace(r.calls) != "" || !strings.Contains(r.stderr, "alpha") || !strings.Contains(r.stderr, bounceSettles) {
		t.Fatalf("status %d, calls %q\n%s", r.status, r.calls, r.stderr)
	}
	if info, _ := worker.ReadChildInfo(runDir); info.Stopped != worker.ReasonMCPChanged {
		t.Fatalf("%+v", info)
	}
	if started, _ := os.ReadFile(log); strings.TrimSpace(string(started)) != "" {
		t.Fatalf("a server started: %q", started)
	}
	// A spec without the server's hash (an older worker's) is not trusted.
	old := spec
	old.MCPDefs, old.RunID = map[string]string{}, "20261130T100000Z-0000dd03"
	if r, runDir := runWorkerChildProc(t, e, reportTurns, old, ""); r.status == 0 {
		t.Fatal("a spec without the server's hash ran")
	} else if info, _ := worker.ReadChildInfo(runDir); info.Stopped != worker.ReasonMCPChanged {
		t.Fatalf("%+v", info)
	}
	// As loaded now, it runs.
	spec2 := spec
	spec2.MCPDefs, spec2.RunID = nil, "20261130T100000Z-0000dd02"
	spec2 = asTheWorkerWrites(t, e, spec2)
	if r, _ := runWorkerChildProc(t, e, reportTurns, spec2, ""); r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
}
