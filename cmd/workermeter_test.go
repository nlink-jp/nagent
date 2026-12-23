package cmd

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/llm"

	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

// Every scripted call reports 100 prompt and 10 output tokens.
const scriptedCallTokens = 110

func readTestUsage(t *testing.T, runDir string) worker.Usage {
	t.Helper()
	u, err := worker.ReadUsage(runDir)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func readTestChild(t *testing.T, runDir string) worker.ChildInfo {
	t.Helper()
	c, err := worker.ReadChildInfo(runDir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Through the child's own path, every model call is counted: the main
// rounds and the file-search sub-agent's, apart from the usage records
// (design §16.2, J3, J4).
func TestWorkerChildCountsEveryCall(t *testing.T) {
	e := newCharEnv(t)
	if err := os.WriteFile(filepath.Join(e.project, "notes.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	turns := []scriptTurn{
		{Tool: "read_file", Args: map[string]any{"path": "notes.txt", "purpose": "read"}},
		{Tool: "agentic_file_search", Args: map[string]any{"question": "where are the notes?", "purpose": "find"}},
		{Tool: "list_files", Args: map[string]any{"purpose": "look"}},
		{Text: "they are in notes.txt"},
		{Tool: runbook.ReportResult, Args: map[string]any{"status": "done", "summary": "read"}},
		{Text: "done"},
	}
	spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Read.", Criteria: "read",
		Tools: []string{"read_file", "agentic_file_search"}, MaxTurns: 10}
	r, runDir := runWorkerChildProc(t, e, turns, spec, "")
	calls := len(recordedCalls(t, r.calls))
	u := readTestUsage(t, runDir)
	if calls < 5 || u.Calls != int64(calls) || u.Tokens != int64(calls*scriptedCallTokens) {
		t.Fatalf("%d model calls, counted %+v\n%s", calls, u, r.stderr)
	}
}

// The meter does not rest on the transcript: a session whose record
// cannot be opened is counted all the same (J3).
func TestWorkerChildCountsWithoutATranscript(t *testing.T) {
	e := newCharEnv(t)
	state := filepath.Join(e.home, ".local", "state", "nagent")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	// A file where the sessions directory would be.
	if err := os.WriteFile(filepath.Join(state, "sessions"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	turns := []scriptTurn{
		{Tool: runbook.ReportResult, Args: map[string]any{"status": "done", "summary": "ok"}},
		{Text: "done"},
	}
	spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Do.", Criteria: "done", MaxTurns: 4}
	r, runDir := runWorkerChildProc(t, e, turns, spec, "")
	calls := len(recordedCalls(t, r.calls))
	if u := readTestUsage(t, runDir); calls == 0 || u.Tokens != int64(calls*scriptedCallTokens) {
		t.Fatalf("%d calls, counted %+v\n%s", calls, u, r.stderr)
	}
}

// At its cap the child stops, saying which side set it (design §16.2).
func TestWorkerChildStopsAtItsCap(t *testing.T) {
	for _, reason := range []string{worker.ReasonTokenCap, worker.ReasonDailyTokens} {
		t.Run(reason, func(t *testing.T) {
			e := newCharEnv(t)
			if err := os.WriteFile(filepath.Join(e.project, "notes.txt"), []byte("hello\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			read := scriptTurn{Tool: "read_file", Args: map[string]any{"path": "notes.txt", "purpose": "read"}}
			spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Read.", Criteria: "read",
				Tools: []string{"read_file"}, MaxTurns: 10, TokenCap: 2 * scriptedCallTokens, CapReason: reason}
			r, runDir := runWorkerChildProc(t, e, []scriptTurn{read, read, read, read, read}, spec, "")
			if n := len(recordedCalls(t, r.calls)); n != 2 {
				t.Fatalf("%d calls with a cap of two\n%s", n, r.stderr)
			}
			if c := readTestChild(t, runDir); c.Stopped != reason {
				t.Fatalf("%+v", c)
			}
			if r.status == 0 {
				t.Fatal("a capped child ended with 0")
			}
		})
	}
}

// A spec with no cap runs nothing (J18).
func TestWorkerChildWithoutACapRunsNothing(t *testing.T) {
	e := newCharEnv(t)
	spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Do.", Criteria: "done", MaxTurns: 4, TokenCap: -1}
	r, runDir := runWorkerChildProc(t, e, []scriptTurn{{Text: "x"}}, spec, "")
	if n := len(recordedCalls(t, r.calls)); n != 0 || r.status == 0 {
		t.Fatalf("%d calls, status %d", n, r.status)
	}
	if c := readTestChild(t, runDir); c.Stopped != worker.ReasonTokenCap {
		t.Fatalf("%+v", c)
	}
}

// An answer without usage: a destination outside stops the run, one on
// this machine is counted and the run goes on (Q16-6).
func TestWorkerChildAnswerWithoutUsage(t *testing.T) {
	done := []scriptTurn{
		{NoUsage: true, Tool: runbook.ReportResult, Args: map[string]any{"status": "done", "summary": "ok"}},
		{Text: "done"},
	}
	spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Do.", Criteria: "done", MaxTurns: 4}
	t.Run("outside", func(t *testing.T) {
		e := newCharEnv(t)
		r, runDir := runWorkerChildProc(t, e, done, spec, "")
		if n := len(recordedCalls(t, r.calls)); n != 1 {
			t.Fatalf("%d calls after an unmetered answer\n%s", n, r.stderr)
		}
		if c := readTestChild(t, runDir); c.Stopped != worker.ReasonUnmetered {
			t.Fatalf("%+v", c)
		}
	})
	t.Run("on this machine", func(t *testing.T) {
		e := newCharEnvOn(t, openaiCharProfile, "")
		r, runDir := runWorkerChildProc(t, e, done, spec, "")
		if c := readTestChild(t, runDir); c.Stopped != "" {
			t.Fatalf("stopped: %+v\n%s", c, r.stderr)
		}
		if u := readTestUsage(t, runDir); u.Unmetered != 1 || u.Calls != 2 {
			t.Fatalf("%+v", u)
		}
	})
}

// A denied call is counted in child.json, through the child's path: a
// discovery is read-only, so a write it declares is refused by the
// ceiling (design §16.3).
func TestWorkerChildCountsItsDenials(t *testing.T) {
	e := newCharEnv(t)
	turns := []scriptTurn{
		{Tool: "write_file", Args: map[string]any{"path": "x.txt", "content": "x", "purpose": "write"}},
		{Tool: "write_file", Args: map[string]any{"path": "y.txt", "content": "y", "purpose": "write"}},
		{Text: "nothing found"},
	}
	spec := worker.Spec{Runbook: "find", Kind: runbook.KindDiscovery, Body: "Find.", Tools: []string{"write_file"},
		Feeds: []string{"label"}, MaxTasks: 1, MaxTurns: 5}
	r, runDir := runWorkerChildProc(t, e, turns, spec, "")
	if c := readTestChild(t, runDir); c.Denials != 2 {
		t.Fatalf("%+v\n%s", c, r.stderr)
	}
	// Each is in the run's record of its calls, by name and outcome alone
	// (design §31.8).
	calls := worker.ReadToolCalls(runDir)
	if calls == nil || calls.Count != 2 || *calls.Items[1].Tool != "write_file" || *calls.Items[1].Outcome == "ok" {
		t.Fatalf("%+v\n%s", calls, r.stderr)
	}
	if b, err := os.ReadFile(filepath.Join(runDir, worker.ToolCallsFile)); err != nil || strings.Contains(string(b), "x.txt") || strings.Contains(string(b), "purpose") {
		t.Fatalf("%s %v", b, err)
	}
}

// The evaluators' calls count against what is left of the day; at the
// cap no further perspective is called (design §16.2).
func TestIntakeChildStopsAtItsCap(t *testing.T) {
	e := newCharEnvWith(t, "")
	spec := intakeSpec(t, e, "20261130T100000Z-0000ffff")
	spec.TokenCap, spec.CapReason = 2*scriptedCallTokens, worker.ReasonDailyTokens
	turns := []scriptTurn{{Text: approveJSON}, {Text: approveJSON}, {Text: approveJSON}, {Text: approveJSON}, {Text: approveJSON}}
	r, runDir := runWorkerChildProc(t, e, turns, spec, "the task")
	if n := len(recordedCalls(t, r.calls)); n != 2 {
		t.Fatalf("%d calls\n%s", n, r.stderr)
	}
	if c := readTestChild(t, runDir); c.Stopped != worker.ReasonDailyTokens {
		t.Fatalf("%+v", c)
	}
	if u := readTestUsage(t, runDir); u.Tokens != 2*scriptedCallTokens {
		t.Fatalf("%+v", u)
	}
}

// No model client is built around the meter: newModelClient is called
// only by newMeteredClient, and the production clients only by
// newModelClient (design §16.2, J3).
func TestEveryClientComesThroughTheMeter(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]map[string]int{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range []string{"newModelClient(", "llm.NewVertex(", "llm.NewOpenAI("} {
			if n := strings.Count(string(b), call); n > 0 {
				if count[call] == nil {
					count[call] = map[string]int{}
				}
				count[call][f] += n
			}
		}
	}
	for call, want := range map[string]map[string]int{
		"newModelClient(": {"modelclient.go": 1},
		"llm.NewVertex(":  {"modelclient.go": 1},
		"llm.NewOpenAI(":  {"modelclient.go": 1},
	} {
		if !reflect.DeepEqual(count[call], want) {
			t.Errorf("%s is called in %v, want %v", call, count[call], want)
		}
	}
}

// A slot on another profile is a client of its own, and carries the
// meter too.
func TestASlotOnAnotherProfileIsMetered(t *testing.T) {
	sc := &script{turns: []scriptTurn{{Text: "ok"}}}
	rec := &scriptRecorder{path: filepath.Join(t.TempDir(), "calls.jsonl")}
	saved, savedMeter := newModelClient, childMeter
	t.Cleanup(func() { newModelClient, childMeter = saved, savedMeter })
	newModelClient = func(ctx context.Context, use backend.Use, show bool) (modelClient, error) {
		return &scriptedModel{script: sc, rec: rec, model: use.Model, meter: &atomic.Pointer[func(llm.Spend)]{}}, nil
	}
	var got []llm.Spend
	childMeter = func(s llm.Spend) { got = append(got, s) }
	main := &scriptedModel{script: sc, rec: rec, model: "main", meter: &atomic.Pointer[func(llm.Spend)]{}}
	mainUse := backend.Use{Profile: backend.Profile{Name: "gemini"}, Model: "main"}
	use := backend.Use{Purpose: backend.Risk, Profile: backend.Profile{Name: "local"}, Model: "risk"}
	c, err := slotClient(context.Background(), main, mainUse, use, "[model.risk].thinking", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ChatStream(context.Background(), "", []llm.Message{{Role: llm.RoleUser, Content: "hi"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Usage.Amount() != scriptedCallTokens {
		t.Fatalf("%+v", got)
	}
}

// A cap reached on the last round allowed keeps its reason: the round
// limit that follows does not write max_turns over it.
func TestWorkerChildCapOnTheLastRoundKeepsItsReason(t *testing.T) {
	e := newCharEnv(t)
	if err := os.WriteFile(filepath.Join(e.project, "notes.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	read := scriptTurn{Tool: "read_file", Args: map[string]any{"path": "notes.txt", "purpose": "read"}}
	spec := worker.Spec{Runbook: "label", Kind: runbook.KindTask, Body: "Read.", Criteria: "read",
		Tools: []string{"read_file"}, MaxTurns: 2, TokenCap: 2 * scriptedCallTokens}
	r, runDir := runWorkerChildProc(t, e, []scriptTurn{read, read, read}, spec, "")
	if c := readTestChild(t, runDir); c.Stopped != worker.ReasonTokenCap {
		t.Fatalf("%+v\n%s", c, r.stderr)
	}
}
