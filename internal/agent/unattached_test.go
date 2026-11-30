package agent

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/mention"
)

// From lagent 8c9ad65 internal/agent/agent_test.go (design B-agent-18):
// a reference the runtime could not attach is told to the model as well
// as to the operator — the text still names the file, and a model not
// told the file is absent describes it from thin air. The fact rides
// outside the data tag and the reason inside it, and no wire attachment
// is made for it.
func TestUnattachedReferenceIsToldToTheModel(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "ok"}}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	var problems []mention.Problem
	a.onAttach = func(_ []mention.Attachment, p []mention.Problem) { problems = p }
	if _, err := a.Run(context.Background(), "what is in /nonexistent/dir/shot.png ?", nil); err != nil {
		t.Fatal(err)
	}
	if len(problems) != 1 {
		t.Fatalf("operator problems = %v", problems)
	}
	sent := mb.calls[0][len(mb.calls[0])-1]
	if !strings.Contains(sent.Content, "[not attached: /nonexistent/dir/shot.png") {
		t.Errorf("the model was not told: %q", sent.Content)
	}
	// The reason is an error's text and may quote the file: it rides
	// inside the data tag, the fact outside it.
	if !regexp.MustCompile(`\[not attached: /nonexistent/dir/shot\.png — the reason follows, quoted as data\]\n<tool_output_[0-9a-f]+>[^<]+</tool_output_[0-9a-f]+>`).MatchString(sent.Content) {
		t.Errorf("the reason is not wrapped: %q", sent.Content)
	}
	if len(sent.Attachments) != 0 {
		t.Errorf("a missing reference produced a wire attachment: %+v", sent.Attachments)
	}
	if !strings.Contains(a.history[len(a.history)-2].Content, "shot.png") {
		t.Error("the operator's text was rewritten")
	}
	// Compaction's input names it too, as a fact rather than an attachment.
	if got := renderTranscript(a.history); !strings.Contains(got, "was not attached") {
		t.Errorf("summary input: %q", got)
	}
}
