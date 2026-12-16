package agent

import (
	"context"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// JudgeAs stands in for one turn's instruction where calls are judged,
// and changes nothing the model is sent.
func TestJudgeAsHoldsForOneTurn(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "ok"}, {Content: "ok"}}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	a.JudgeAs("short")
	if _, err := a.Run(context.Background(), "the long one", nil); err != nil {
		t.Fatal(err)
	}
	if a.turnInput != "short" || a.history[0].Content != "the long one" {
		t.Fatalf("%q %q", a.turnInput, a.history[0].Content)
	}
	if _, err := a.Run(context.Background(), "next", nil); err != nil {
		t.Fatal(err)
	}
	if a.turnInput != "next" {
		t.Fatalf("it held for a second turn: %q", a.turnInput)
	}
}
