package cmd

import (
	"fmt"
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
	cfg, err := config.LoadAsWorker(e.config)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := cfg.ModelSet(name)
	if !ok {
		t.Fatalf("no set %q", name)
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
	// A spec without the set's name is [model.*]'s.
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
		if !strings.Contains(r.stderr, tc.words) {
			t.Fatalf("%s: %s", tc.reason, r.stderr)
		}
	}
}
