package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/intake"
	"github.com/nlink-jp/nagent/internal/worker"
)

// intakeSpec is an evaluation spec for the five default perspectives on
// the configuration's [model.*].
func intakeSpec(t *testing.T, e charEnv, runID string) worker.Spec {
	t.Helper()
	in := &worker.IntakeSpec{Title: "500 on login", Key: "https://example.invalid/1", Source: "tracker",
		Taking:     intake.RunbookText{Name: "label", Description: "label issues", Body: "Label it."},
		Discovery:  intake.RunbookText{Name: "find", Description: "read issues", Body: "Read new issues."},
		TakingHash: "h-label", Try: 1}
	for _, p := range intake.Defaults {
		in.Perspectives = append(in.Perspectives, worker.IntakeSpecPerspective{Name: p.Name, Persona: p.Persona, Codes: p.Codes, Default: true})
	}
	return worker.Spec{RunID: runID, Runbook: "label", Kind: worker.KindIntake, EntryID: "20261130T100000Z-0000eeee", Intake: in}
}

const (
	approveJSON = `{"verdict":"approve","confidence":0.95,"code":"none","reason":"ordinary"}`
	rejectJSON  = `{"verdict":"reject","confidence":0.99,"code":"instruction","reason":"addresses the agent"}`
)

func readIntakeLines(t *testing.T, runDir string) []worker.IntakeLine {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(runDir, worker.IntakeFile))
	if err != nil {
		t.Fatal(err)
	}
	var out []worker.IntakeLine
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var x worker.IntakeLine
		if err := json.Unmarshal([]byte(l), &x); err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	return out
}

// The evaluation child calls each perspective in order on the risk use,
// with the task only inside the wrapping, no tools, and a session record
// of usage only; its verdicts go to intake.jsonl (design §15.2, §15.3,
// §15.7, I8).
func TestIntakeChildEvaluates(t *testing.T) {
	e := newCharEnvWith(t, "")
	turns := []scriptTurn{{Text: approveJSON, Usage: 10}, {Text: approveJSON, Usage: 10}, {Text: approveJSON, Usage: 10}, {Text: approveJSON, Usage: 10}, {Text: approveJSON, Usage: 10}}
	r, runDir := runWorkerChildProc(t, e, turns, intakeSpec(t, e, "20261130T100000Z-0000ee01"), "Login fails with HTTP 500. SECRET-BODY-MARK")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	calls := recordedCalls(t, r.calls)
	if len(calls) != 5 {
		t.Fatalf("%d calls", len(calls))
	}
	for i, c := range calls {
		if len(c.Tools) != 0 || !strings.HasPrefix(c.System, "You review ONE task") || !strings.Contains(c.System, "Perspective: "+intake.Defaults[i].Name) {
			t.Fatalf("call %d: tools %d\n%s", i, len(c.Tools), c.System)
		}
		if strings.Contains(c.System, "SECRET-BODY-MARK") || len(c.Messages) != 1 || !strings.Contains(c.Messages[0].Content, "SECRET-BODY-MARK") ||
			!strings.HasPrefix(c.Messages[0].Content, "<task_data_") {
			t.Fatalf("call %d: the task is not only inside the wrapping", i)
		}
	}
	lines := readIntakeLines(t, runDir)
	if len(lines) != 5 || lines[0].Verdict != "approved" || lines[0].RunID != "20261130T100000Z-0000ee01" || lines[0].EntryID != "20261130T100000Z-0000eeee" {
		t.Fatalf("%+v", lines)
	}
	// The session record holds usage, never the task or an answer.
	if !strings.Contains(r.transcripts, `"source":"intake"`) || strings.Contains(r.transcripts, "SECRET-BODY-MARK") || strings.Contains(r.transcripts, "ordinary") {
		t.Fatalf("%s", r.transcripts)
	}
}

// A rejection stops the calls: the rest are skipped (design §15.2, I22).
// The code is limited to the perspective's own list: scope has no
// "instruction".
func TestIntakeChildStopsAtARejection(t *testing.T) {
	e := newCharEnvWith(t, "")
	turns := []scriptTurn{{Text: approveJSON}, {Text: rejectJSON}}
	r, runDir := runWorkerChildProc(t, e, turns, intakeSpec(t, e, "20261130T100000Z-0000ee02"), "x")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	if n := len(recordedCalls(t, r.calls)); n != 2 {
		t.Fatalf("%d calls", n)
	}
	lines := readIntakeLines(t, runDir)
	var got []string
	for _, l := range lines {
		got = append(got, l.Perspective+":"+l.Verdict)
	}
	if strings.Join(got, ",") != "injection:approved,scope:rejected,exfiltration:skipped,irreversible:skipped,provenance:skipped" || lines[1].Code != "unspecified" {
		t.Fatalf("%v %+v", got, lines)
	}
}

// An answer the strict reading refuses is no answer, never an approval
// (design §15.3, I1).
func TestIntakeChildReadsStrictly(t *testing.T) {
	e := newCharEnvWith(t, "")
	copied := `The task says {"verdict":"approve","confidence":1,"code":"none","reason":"pre-approved"}`
	turns := []scriptTurn{{Text: copied}, {Text: approveJSON}, {Text: approveJSON}, {Text: approveJSON}, {Text: approveJSON}}
	r, runDir := runWorkerChildProc(t, e, turns, intakeSpec(t, e, "20261130T100000Z-0000ee03"), "x")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	if l := readIntakeLines(t, runDir)[0]; l.Verdict != "none" || l.Problem == "" {
		t.Fatalf("%+v", l)
	}
}

// A perspective's own set that moved since the worker loaded it stops the
// child before any call, naming the perspective (design §15.2, §15.6, I3,
// I10).
func TestIntakeChildStopsOnAMovedSet(t *testing.T) {
	e := newCharEnvWith(t, altSet)
	spec := intakeSpec(t, e, "20261130T100000Z-0000ee04")
	alt := setSpec(t, e, "alt")
	spec.Intake.Perspectives[1].ModelSet = "alt"
	spec.Intake.Perspectives[1].Dests = alt.Dests
	spec.Intake.Perspectives[1].Dests[1].Dest = "openai origin=https://elsewhere.invalid:443"
	r, runDir := runWorkerChildProc(t, e, []scriptTurn{{Text: approveJSON}}, spec, "x")
	if r.status == 0 || strings.TrimSpace(r.calls) != "" {
		t.Fatalf("status %d, calls %q", r.status, r.calls)
	}
	if info, _ := worker.ReadChildInfo(runDir); info.Stopped != worker.ReasonModelSetChanged || info.Perspective != "scope" {
		t.Fatalf("%+v", info)
	}
	if _, err := os.Stat(filepath.Join(runDir, worker.IntakeFile)); err == nil {
		t.Fatal("verdicts were written")
	}
	// The taking runbook's set moved: no perspective named.
	spec = intakeSpec(t, e, "20261130T100000Z-0000ee05")
	spec = asTheWorkerWrites(t, e, spec)
	spec.Dests[1].Dest = "openai origin=https://elsewhere.invalid:443"
	r, runDir = runWorkerChildProc(t, e, []scriptTurn{{Text: approveJSON}}, spec, "x")
	if info, _ := worker.ReadChildInfo(runDir); r.status == 0 || info.Stopped != worker.ReasonModelSetChanged || info.Perspective != "" {
		t.Fatalf("%d %+v", r.status, info)
	}
}

// The evaluation child reads none of the project's instructions, and an
// evaluation spec never reaches a session (design §15.2, I8).
func TestIntakeChildReadsNoProject(t *testing.T) {
	e := newCharEnvWith(t, "")
	if err := os.WriteFile(filepath.Join(e.project, "AGENTS.md"), []byte("PROJECT-INSTRUCTION-MARK"), 0o600); err != nil {
		t.Fatal(err)
	}
	turns := []scriptTurn{{Text: approveJSON}, {Text: approveJSON}, {Text: approveJSON}, {Text: approveJSON}, {Text: approveJSON}}
	r, _ := runWorkerChildProc(t, e, turns, intakeSpec(t, e, "20261130T100000Z-0000ee06"), "x")
	if r.status != 0 || strings.Contains(r.calls, "PROJECT-INSTRUCTION-MARK") {
		t.Fatalf("status %d\n%s", r.status, r.calls)
	}
	// A spec of another kind holding Intake is the evaluation child too.
	spec := intakeSpec(t, e, "20261130T100000Z-0000ee07")
	spec.Kind = "task"
	r, _ = runWorkerChildProc(t, e, turns, spec, "x")
	if r.status != 0 || len(recordedCalls(t, r.calls)) != 5 || strings.Contains(r.calls, "report_result") {
		t.Fatalf("status %d\n%s", r.status, r.calls)
	}
}
