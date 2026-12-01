package agent

import (
	"context"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/tools"
)

// gateRecLog keeps every record's data by kind.
type gateRecLog struct{ recs map[string][]any }

func (l *gateRecLog) Log(kind string, data any) error {
	if l.recs == nil {
		l.recs = map[string][]any{}
	}
	l.recs[kind] = append(l.recs[kind], data)
	return nil
}

// Design §13.5: in a run with nobody to ask (one-shot, a worker's
// child), the gate's denial is recorded with source "unattended", not
// as the operator's own decision; an attended run's stays "operator".
func TestUnattendedGateDecisionIsRecordedAsSuch(t *testing.T) {
	for _, c := range []struct {
		unattended bool
		want       string
	}{{true, "unattended"}, {false, "operator"}} {
		mb := &mockBackend{responses: []*llm.Response{
			{ToolCalls: []llm.ToolCall{{ID: "c", Name: "write_file", Args: map[string]any{"path": "x.txt", "content": "y"}}}},
			{Content: "done"},
		}}
		log := &gateRecLog{}
		a := New(Options{Backend: mb, Registry: newAgentRegistry(t), Gate: &denyAll{}, Log: log,
			System: "s", MaxTurns: 5, Unattended: c.unattended})
		_, _ = a.Run(context.Background(), "write", nil)
		recs := log.recs["gate_decision"]
		if len(recs) != 1 {
			t.Fatalf("unattended=%v: %d gate_decision records", c.unattended, len(recs))
		}
		if got := recs[0].(map[string]any)["source"]; got != c.want {
			t.Errorf("unattended=%v: source %v, want %s", c.unattended, got, c.want)
		}
	}
}

// The second place a gate_decision is written — the kernel refused a
// read the rule tier did not predict — records an unattended run's
// denial as such too (pre-release review of v0.3.3, A-F2).
func TestCredentialRetryRecordsAnUnattendedDenialAsSuch(t *testing.T) {
	for _, c := range []struct {
		unattended bool
		want       string
	}{{true, "unattended"}, {false, "operator"}} {
		mb := &mockBackend{responses: []*llm.Response{
			{ToolCalls: []llm.ToolCall{readCall("c1", "notes.txt")}},
			{Content: "done"},
		}}
		_, reg := newAgent(t, mb, &denyAll{}, 5)
		credentialProject(t, reg)
		reg.SetFileChild(func(context.Context, string, map[string]any) (string, error) {
			return "", tools.ErrCredentialRead
		})
		log := &gateRecLog{}
		a := New(Options{Backend: mb, Registry: reg, Gate: &denyAll{}, Log: log, System: "s", MaxTurns: 5, Unattended: c.unattended})
		_, _ = a.Run(context.Background(), "read", nil)
		recs := log.recs["gate_decision"]
		if len(recs) != 1 {
			t.Fatalf("unattended=%v: %d gate_decision records", c.unattended, len(recs))
		}
		if got := recs[0].(map[string]any)["source"]; got != c.want {
			t.Errorf("unattended=%v: source %v, want %s", c.unattended, got, c.want)
		}
	}
}
