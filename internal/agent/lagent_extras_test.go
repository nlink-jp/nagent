package agent

import (
	"context"
	"github.com/nlink-jp/nagent/internal/session"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// What lagent 8c9ad65's tests checked and nagent's same-named or missing
// tests did not (development plan step 7; the record is
// docs/en/work/test-reconciliation.md). Each is lagent's check, kept under
// a name of its own, on nagent's settled behaviour.

// From lagent TestAStuckSessionIsRescuedOnceTheOperatorWritesAgain: a
// resumed history whose kept tail is one oversized tool round is
// summarised when the turn runs (the size-bounded tail, design
// B-agent-28), so the next request carries no tool output.
func TestAStuckSessionIsRescuedOnceTheOperatorWritesAgain(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "SUMMARY of the reads"}, {Content: "done"}}}
	a := compactingAgent(t, mb, 16_000, 5, predicting)
	huge := strings.Repeat("q", 40_000)
	a.SetHistory([]llm.Message{user("analyse"),
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "1", Name: "read_file"}, {ID: "2", Name: "read_file"}}},
		{Role: llm.RoleTool, ToolName: "read_file", ToolCallID: "1", Content: huge},
		{Role: llm.RoleTool, ToolName: "read_file", ToolCallID: "2", Content: huge},
		user("why did it stop?"),
	})
	if _, err := a.Run(context.Background(), "continue", nil); err != nil {
		t.Fatal(err)
	}
	if len(mb.calls) != 2 {
		t.Fatalf("%d requests, want the summariser and the turn", len(mb.calls))
	}
	for _, m := range mb.calls[1] {
		if m.Role == llm.RoleTool {
			t.Errorf("the request after the rescue still carries a tool result of %d bytes", len(m.Content))
		}
	}
	if !isSummary(a.history[0]) {
		t.Errorf("the history does not begin with the summary: %+v", a.history[0].Role)
	}
}

// From lagent's TestAutoCompactFiresAtTheThresholdAndIsRecorded: the
// automatic compaction's summariser call is counted for /usage.
func TestAutoCompactionIsCountedForUsage(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "SUMMARY"}}}
	a := compactingAgent(t, mb, 10_000, 5, predicting)
	a.SetHistory(tenMessages())
	for range 4 {
		a.history = append(a.history, user(strings.Repeat("x", 3_000*bytesPerToken)), assistant("ok"))
	}
	for range 4 {
		a.history = append(a.history, user("short"), assistant("ok"))
	}
	a.maybeAutoCompact(context.Background())
	if got := a.Usage().CompactCalls; got != 1 {
		t.Errorf("CompactCalls = %d after one automatic compaction, want 1", got)
	}
}

// From lagent's TestCompactReplacesHeadWithASummaryQuotedAsData: on the
// next request the summary rides inside the session's data tag, not only
// after the "quoted as data" framing.
func TestTheSummaryRidesInsideTheSessionTag(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "THE SUMMARY"}, {Content: "next"}}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	a.SetHistory(tenMessages())
	if _, err := a.Compact(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Run(context.Background(), "go on", nil); err != nil {
		t.Fatal(err)
	}
	first := mb.calls[1][0].Content
	open := "<" + a.tag.Name() + ">"
	i, j := strings.Index(first, open), strings.Index(first, "THE SUMMARY")
	if i < 0 || j < i {
		t.Errorf("the summary is not inside the session tag: %.300q", first)
	}
}

// From lagent's TestSummaryMessageFramesTheSummaryAsAPastRecord: the
// framing tells the model to re-read a file before editing it.
func TestTheSummaryFramingSendsTheModelBackToTheFile(t *testing.T) {
	if m := SummaryMessage("s"); !strings.Contains(m.Content, "re-read a file before editing") {
		t.Errorf("framing = %q", m.Content)
	}
}

// From lagent's TestEmptyResponseDoesNotPoisonHistory: on a re-asking
// profile (kind=openai, design B-agent-19), three empty responses end the
// turn with the cause, store no empty assistant turn, and the next turn
// still works.
func TestEmptyResponsesOnAReAskingProfileDoNotPoisonHistory(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{}, {}, {}, {Content: "recovered"}}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	a.emptyReasks = 2
	_, err := a.Run(context.Background(), "first", nil)
	if err == nil || !strings.Contains(err.Error(), "no usable response") {
		t.Fatalf("a third empty response: err = %v", err)
	}
	for i, m := range a.history {
		if m.Role == llm.RoleAssistant && m.Content == "" && len(m.ToolCalls) == 0 {
			t.Fatalf("history[%d] stored an empty assistant turn", i)
		}
	}
	if out, err := a.Run(context.Background(), "second", nil); err != nil || out != "recovered" {
		t.Fatalf("next turn failed after the empty responses: %q %v", out, err)
	}
}

// From lagent's TestPreToolHookDenyIsAFloor: the hook's words reach the
// model wrapped as data, and the transcript records the reason.
func TestAHookDenialIsWrappedAndRecorded(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "write_file", Args: map[string]any{"path": "x.txt", "content": "data"}}}},
		{Content: "understood"},
	}}
	log := &dataLog{}
	a, reg := hookAgent(t, mb, &approveAll{}, func(context.Context, string, map[string]any) (bool, string) {
		return true, "the org guard said no"
	})
	a.log = log
	if _, err := a.Run(context.Background(), "write x.txt", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(reg.ProjectDir(), "x.txt")); err == nil {
		t.Error("denied tool ran anyway")
	}
	toolMsg := mb.calls[1][len(mb.calls[1])-1]
	if !strings.Contains(toolMsg.Content, "<"+a.tag.Name()+">") || !strings.Contains(toolMsg.Content, "the org guard said no") {
		t.Errorf("a hook's words must ship wrapped as data: %q", toolMsg.Content)
	}
	found := false
	for _, r := range log.records {
		if data, ok := r.data.(map[string]any); ok && r.kind == "hook_denied" && data["reason"] == "the org guard said no" {
			found = true
		}
	}
	if !found {
		t.Errorf("no hook_denied record with the reason: %+v", log.records)
	}
}

// From lagent's TestRoundCapIsCeiling: the absolute cap holds even when
// the operator answers continue at every checkpoint.
func TestTheRoundCapHoldsAgainstAnOperatorWhoAlwaysContinues(t *testing.T) {
	b := &rlBackend{responses: loopRounds(50), verdict: stuckVerdict}
	a := newRLAgent(t, b, 2, func(context.Context, RoundLimitInfo) bool { return true })
	_, err := a.Run(context.Background(), "q", nil)
	if err == nil || !strings.Contains(err.Error(), "round cap") {
		t.Fatalf("err = %v", err)
	}
	if cap := 2 * RoundCapMultiplier; b.calls != cap {
		t.Errorf("backend tool rounds = %d, want the cap %d", b.calls, cap)
	}
}

// The compaction record names the history length it replaced part of
// (design B-session-04), so a resume can check the frame.
func TestTheCompactionRecordNamesTheLengthItSaw(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "SUMMARY TEXT"}}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	log := &capturingCompactionLog{}
	a.log = log
	a.SetHistory([]llm.Message{
		user("first"), assistant("a1"), user("second"), toolCall("read_file"),
		toolResult("read_file", "file body"), assistant("a2"), user("third"),
		assistant("a3"), user("fourth"), assistant("a4"),
	})
	res, err := a.Compact(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(log.got) != 1 || log.got[0].Before != 10 || log.got[0].Replaced != res.Replaced {
		t.Errorf("compaction records = %+v, want one with Before 10", log.got)
	}
}

type capturingCompactionLog struct{ got []session.Compaction }

func (l *capturingCompactionLog) Log(kind string, data any) error {
	if c, ok := data.(session.Compaction); ok && kind == session.KindCompaction {
		l.got = append(l.got, c)
	}
	return nil
}
