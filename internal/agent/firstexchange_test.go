package agent

import (
	"context"
	"testing"

	"github.com/nlink-jp/nagent/internal/background"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
)

func TestFirstExchangeFromARun(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "the answer"}}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	if _, err := a.Run(context.Background(), "the question", nil); err != nil {
		t.Fatal(err)
	}
	if u, ans := a.FirstExchange(); u != "the question" || ans != "the answer" {
		t.Errorf("FirstExchange = %q, %q", u, ans)
	}
}

func TestFirstExchangeEmptyHistory(t *testing.T) {
	a, _ := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	if u, ans := a.FirstExchange(); u != "" || ans != "" {
		t.Errorf("FirstExchange = %q, %q", u, ans)
	}
}

// What the operator did not type is passed over, and so is an answer
// that holds only tool calls (design §26.5).
func TestFirstExchangePassesOverWhatTheOperatorDidNotType(t *testing.T) {
	a, _ := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	a.history = []llm.Message{
		SummaryMessage("an earlier conversation"),
		{Role: llm.RoleUser, Content: session.ShellContextPrefix + "\n$ ls\nfile"},
		{Role: llm.RoleUser, Content: session.ResumeNotePrefix + " 2026-12-10"},
		{Role: llm.RoleUser, Content: session.RuntimeNotePrefix + "something"},
		{Role: llm.RoleUser, Content: "alarm a1 fired", Notice: true},
		{Role: llm.RoleUser, Content: "  "},
		{Role: llm.RoleAssistant, Content: "an answer to nothing typed"},
		{Role: llm.RoleUser, Content: "fix the parser"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "1", Name: "read_file"}}},
		{Role: llm.RoleTool, Content: "file body"},
		{Role: llm.RoleAssistant, Content: "  "},
		{Role: llm.RoleAssistant, Content: "done: the parser is fixed"},
		{Role: llm.RoleUser, Content: "next"},
	}
	if u, ans := a.FirstExchange(); u != "fix the parser" || ans != "done: the parser is fixed" {
		t.Errorf("FirstExchange = %q, %q", u, ans)
	}
}

// After compaction the stand-in is first: its fixed text is not the
// operator's (verification finding 4).
func TestFirstExchangeAfterCompactionIsNotTheStandIn(t *testing.T) {
	a, _ := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	a.history = []llm.Message{SummaryMessage("s"), {Role: llm.RoleAssistant, Content: "ok"}}
	if u, _ := a.FirstExchange(); u != "" {
		t.Errorf("the compaction stand-in was taken for the operator's message: %q", u)
	}
}

// A turn notices started does not give the operator's message.
func TestFirstExchangeAfterANoticeTurn(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "noted"}}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	if _, err := a.RunNotices(context.Background(), []background.Notice{{ID: "a1", Text: "alarm a1 fired", StartsTurn: true}}, nil); err != nil {
		t.Fatal(err)
	}
	if u, _ := a.FirstExchange(); u != "" {
		t.Errorf("a notice turn gave %q", u)
	}
}
