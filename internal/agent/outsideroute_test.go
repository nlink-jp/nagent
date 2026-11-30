package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/tools"
)

// Design B-agent-17 (from lagent 8c9ad65 internal/agent/agent.go:1563):
// a write outside every root that the operator declines tells the model
// to ask for the directory, when the session has request_directory —
// and says nothing of the tool when it does not.
func TestDeclinedOutsideRootsNamesTheRoute(t *testing.T) {
	for _, has := range []bool{false, true} {
		mb := &mockBackend{responses: []*llm.Response{
			{ToolCalls: []llm.ToolCall{{ID: "w", Name: "write_file", Args: map[string]any{"path": "/definitely/outside/x.txt", "content": "x"}}}},
			{Content: "ok"},
		}}
		a, reg := newAgent(t, mb, &denyAll{}, 5)
		if has {
			if err := reg.Register(&tools.Tool{Name: "request_directory", Parameters: map[string]any{"type": "object"}}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := a.Run(context.Background(), "write it", nil); err != nil {
			t.Fatal(err)
		}
		got := mb.calls[1][len(mb.calls[1])-1].Content
		if strings.Contains(got, "request_directory") != has {
			t.Errorf("request_directory registered %v: result %q", has, got)
		}
	}
}
