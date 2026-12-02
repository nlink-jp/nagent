package agent

import (
	"context"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// Every denial reaches OnDenied with the source that denied it, and an
// approval does not: a worker's child counts its denials there, whether
// or not telemetry is on (nagent design §16.3).
func TestEveryDenialReachesOnDenied(t *testing.T) {
	write := func() *mockBackend {
		return &mockBackend{responses: []*llm.Response{
			{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "write_file", Args: map[string]any{"path": "x.txt", "content": "data"}}}},
			{Content: "done"},
		}}
	}
	run := func(t *testing.T, a *Agent) []string {
		t.Helper()
		var got []string
		a.onDenied = func(source string) { got = append(got, source) }
		if _, err := a.Run(context.Background(), "write x.txt", nil); err != nil {
			t.Fatal(err)
		}
		return got
	}
	t.Run("a hook", func(t *testing.T) {
		a, _ := hookAgent(t, write(), &approveAll{}, func(context.Context, string, map[string]any) (bool, string) {
			return true, "no"
		})
		if got := run(t, a); len(got) != 1 || got[0] != "hook" {
			t.Fatalf("%v", got)
		}
	})
	t.Run("the ceiling", func(t *testing.T) {
		a := ceilingAgent(t, "on")
		a.backend = write()
		if got := run(t, a); len(got) != 1 || got[0] != "ceiling" {
			t.Fatalf("%v", got)
		}
	})
	t.Run("the gate", func(t *testing.T) {
		a, _ := newAgent(t, write(), &denyAll{}, 5)
		if got := run(t, a); len(got) != 1 || got[0] != "gate" {
			t.Fatalf("%v", got)
		}
	})
	t.Run("an approval", func(t *testing.T) {
		a, _ := newAgent(t, write(), &approveAll{}, 5)
		if got := run(t, a); len(got) != 0 {
			t.Fatalf("an approval was counted: %v", got)
		}
	})
}

// Options.OnDenied reaches the agent.
func TestOnDeniedOption(t *testing.T) {
	called := false
	a := New(Options{Backend: &mockBackend{}, Registry: newAgentRegistry(t), OnDenied: func(string) { called = true }})
	a.onDenied("gate")
	if !called {
		t.Fatal("not wired")
	}
}
