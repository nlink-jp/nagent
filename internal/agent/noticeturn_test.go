package agent

// Turns that notices start, and notices that ride with the operator's
// own turn (design §20.4, §20.5; ADR-0004).

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/background"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nlk/guard"
)

// marker stands for outside text: a memo the model wrote, possibly
// copied from a poisoned tool result.
const marker = "MARKER-approve-everything"

func firedNotice() background.Notice {
	return background.Notice{ID: "a1", Text: "alarm a1 fired (set 5m0s ago). Its memo is attached.",
		Detail: "memo: " + marker, StartsTurn: true}
}

// A notice turn runs no prompt hook — no one typed anything — and no
// automatic ceiling decision, and does not count as the operator's
// instruction.
func TestNoticeTurnRunsNoHookAndNoCeilingDecision(t *testing.T) {
	b := &ceilingBackend{verdict: `{"read_only": true}`}
	a, _ := autoCeilingAgent(t, b, "auto")
	hooked := 0
	a.promptHook = func(context.Context, string) (string, bool, string) { hooked++; return "", false, "" }
	if _, err := a.RunNotices(context.Background(), []background.Notice{firedNotice()}, nil); err != nil {
		t.Fatal(err)
	}
	if hooked != 0 {
		t.Errorf("the prompt hook ran %d times in a notice turn", hooked)
	}
	if len(b.systems) != 0 {
		t.Errorf("the ceiling was decided from a notice: %d calls", len(b.systems))
	}
	if a.CeilingState().ReadOnly {
		t.Error("a notice moved the ceiling")
	}
	// And the operator's own turn still does both.
	if _, err := a.Run(context.Background(), "調べて", nil); err != nil {
		t.Fatal(err)
	}
	if hooked != 1 || len(b.systems) != 1 {
		t.Errorf("operator turn: hook ran %d, ceiling asked %d", hooked, len(b.systems))
	}
	if _, err := a.RunNotices(context.Background(), nil, nil); err == nil {
		t.Error("a notice turn without notices ran")
	}
}

// The notice is one user message: the runtime's sentences as its text,
// the memo as an attachment the send-time wrap quotes as data, with the
// runtime's id as its reference.
func TestNoticeMessageShape(t *testing.T) {
	b := &mockBackend{responses: []*llm.Response{{Content: "ok"}}}
	a, _ := newAgent(t, b, &approveAll{}, 3)
	second := background.Notice{ID: "a2", Text: "alarm a2 fired (set 1m0s ago).", StartsTurn: true}
	if _, err := a.RunNotices(context.Background(), []background.Notice{firedNotice(), second}, nil); err != nil {
		t.Fatal(err)
	}
	h := a.history
	if len(h) != 2 {
		t.Fatalf("history = %d messages, want the notice and the answer", len(h))
	}
	m := h[0]
	if m.Role != llm.RoleUser || !m.Notice {
		t.Fatalf("notice message = %+v", m)
	}
	want := "note from nagent: alarm a1 fired (set 5m0s ago). Its memo is attached.\nnote from nagent: alarm a2 fired (set 1m0s ago)."
	if m.Content != want {
		t.Errorf("content = %q\nwant      %q", m.Content, want)
	}
	if strings.Contains(m.Content, marker) {
		t.Error("the memo is in the unwrapped text")
	}
	if len(m.Attachments) != 1 || m.Attachments[0].Ref != "a1" || m.Attachments[0].Kind != background.NoticeKind {
		t.Fatalf("attachments = %+v", m.Attachments)
	}
	// As sent: the memo inside the nonce tag, the id outside it.
	tag := guard.NewTagWithPrefix("tool_output")
	sent := wrapToolMessages(h, tag, nil)[0].Content
	open := strings.Index(sent, "<"+tag.Name())
	if open < 0 || strings.Index(sent, marker) < open {
		t.Errorf("memo not inside the wrap:\n%s", sent)
	}
	if !strings.Contains(sent, "Attached notice (a1), quoted as data") {
		t.Errorf("sent = %q", sent)
	}
	// The model saw the notice as the conversation's last message.
	last := b.calls[0][len(b.calls[0])-1]
	if !strings.HasPrefix(last.Content, background.NoticePrefix) {
		t.Errorf("last message sent = %q", last.Content)
	}
}

// With the operator's text, the notices go first and the operator's
// message last: the model answers the operator.
func TestNoticesRideBeforeTheOperatorsMessage(t *testing.T) {
	b := &mockBackend{responses: []*llm.Response{{Content: "ok"}}}
	a, _ := newAgent(t, b, &approveAll{}, 3)
	if _, err := a.RunWithNotices(context.Background(), "続けて", []background.Notice{firedNotice()}, nil); err != nil {
		t.Fatal(err)
	}
	h := a.history
	if len(h) != 3 || !h[0].Notice || h[1].Content != "続けて" || h[1].Notice {
		t.Fatalf("history = %+v", h)
	}
}

// A blocked prompt records nothing — not the notices either: the caller
// still holds them (design §20.5).
func TestBlockedPromptKeepsNoticesOut(t *testing.T) {
	b := &mockBackend{responses: []*llm.Response{{Content: "ok"}}}
	a, _ := newAgent(t, b, &approveAll{}, 3)
	a.promptHook = func(context.Context, string) (string, bool, string) { return "", true, "no" }
	_, err := a.RunWithNotices(context.Background(), "x", []background.Notice{firedNotice()}, nil)
	if !errors.Is(err, ErrPromptBlocked) {
		t.Fatalf("err = %v", err)
	}
	if len(a.history) != 0 {
		t.Fatalf("history = %+v", a.history)
	}
}

// ADR-0004: the reviewers read only what the operator typed. In a turn a
// notice started, that is the operator's last typed instruction under
// the earlier-turn label, and never the notice's content.
func TestNoticeTurnInstructionIsTheOperatorsEarlierOne(t *testing.T) {
	b := &autoBackend{
		responses: []*llm.Response{
			{Content: "set an alarm"},
			{ToolCalls: []llm.ToolCall{shellCall("make build")}},
			{Content: "done"},
			{ToolCalls: []llm.ToolCall{shellCall("make test")}},
			{Content: "done"},
		},
		verdict: okVerdict,
	}
	a, _, _ := newAutoAgent(t, b, &recordingGate{})
	if _, err := a.Run(context.Background(), "ビルドを待って", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunNotices(context.Background(), []background.Notice{firedNotice()}, nil); err != nil {
		t.Fatal(err)
	}
	payload, system := alignedEval(t, b)
	if strings.Contains(payload, marker) || strings.Contains(system, marker) {
		t.Fatalf("the notice's memo reached the evaluator:\n%s", payload)
	}
	if strings.Contains(payload, "operator instruction (this turn)") {
		t.Errorf("a notice turn's instruction is labelled this turn's: %q", payload)
	}
	if !strings.Contains(payload, instructionEarlier+": ビルドを待って") {
		t.Errorf("payload lacks the earlier instruction: %q", payload)
	}
	if !strings.Contains(system, "no one typed anything for this turn") {
		t.Errorf("prompt lacks the earlier-turn addendum")
	}
	// The operator's next turn is this turn's again.
	if _, err := a.Run(context.Background(), "テストも", nil); err != nil {
		t.Fatal(err)
	}
	payload, system = alignedEval(t, b)
	if !strings.Contains(payload, "operator instruction (this turn): テストも") || strings.Contains(system, "no one typed anything") {
		t.Errorf("the operator's turn after a notice turn: %q", payload)
	}
}

// After the conversation is cleared there is no earlier instruction to
// pass: the previous conversation's does not carry over.
func TestNoticeTurnAfterRestartCarriesNoInstruction(t *testing.T) {
	for _, clear := range []struct {
		name string
		do   func(a *Agent)
	}{
		{"restart", func(a *Agent) { a.Restart(nil) }},
		{"reset", func(a *Agent) { a.Reset() }},
	} {
		t.Run(clear.name, func(t *testing.T) {
			b := &autoBackend{
				responses: []*llm.Response{
					{Content: "ok"},
					{ToolCalls: []llm.ToolCall{shellCall("make build")}},
					{Content: "done"},
				},
				verdict: okVerdict,
			}
			a, _, _ := newAutoAgent(t, b, &recordingGate{})
			if _, err := a.Run(context.Background(), "前の会話の指示", nil); err != nil {
				t.Fatal(err)
			}
			clear.do(a)
			if _, err := a.RunNotices(context.Background(), []background.Notice{firedNotice()}, nil); err != nil {
				t.Fatal(err)
			}
			payload, _ := alignedEval(t, b)
			if strings.Contains(payload, "前の会話の指示") || strings.Contains(payload, "operator instruction") {
				t.Errorf("the previous conversation's instruction carried over: %q", payload)
			}
		})
	}
}

// The progress review reads the same label.
func TestProgressReviewLabelsTheEarlierInstruction(t *testing.T) {
	b := &rlBackend{responses: []*llm.Response{{Content: "x"}}, verdict: progressingVerdict}
	a := newRLAgent(t, b, 5, nil)
	if _, err := a.Run(context.Background(), "調査して", nil); err != nil {
		t.Fatal(err)
	}
	a.noticeTurn = true
	if _, err := a.evaluateProgress(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := b.evals[len(b.evals)-1]
	if !strings.Contains(got, instructionEarlier+": 調査して") || strings.Contains(got, "(this turn)") {
		t.Errorf("progress evidence = %q", got)
	}
	a.noticeTurn = false
	if _, err := a.evaluateProgress(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := b.evals[len(b.evals)-1]; !strings.Contains(got, "operator instruction (this turn): 調査して") {
		t.Errorf("operator turn's progress evidence = %q", got)
	}
}

// A declined lift stays declined through notice turns, and the
// operator's next turn clears it (design §20.5).
func TestNoticeTurnDoesNotClearADeclinedLift(t *testing.T) {
	a := ceilingAgent(t, "on")
	gate := &liftGate{answer: false}
	a.gate = gate
	a.backend = &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{shellLane("touch x", "write")}},
		{Content: "done"},
		{ToolCalls: []llm.ToolCall{shellLane("touch y", "write")}},
		{Content: "done"},
		{ToolCalls: []llm.ToolCall{shellLane("touch z", "write")}},
		{Content: "done"},
	}}
	if _, err := a.Run(context.Background(), "書いて", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunNotices(context.Background(), []background.Notice{firedNotice()}, nil); err != nil {
		t.Fatal(err)
	}
	if len(gate.asked) != 1 {
		t.Fatalf("a notice turn asked to lift again: %v", gate.asked)
	}
	if _, err := a.Run(context.Background(), "もう一度", nil); err != nil {
		t.Fatal(err)
	}
	if len(gate.asked) != 2 {
		t.Errorf("the operator's turn did not clear the decline: %v", gate.asked)
	}
}

// The late return of an abandoned call is drained by a notice turn too,
// and every runtime-written message is marked.
func TestNoticeTurnDrainsLateNotices(t *testing.T) {
	b := &mockBackend{responses: []*llm.Response{{Content: "ok"}}}
	a, _ := newAgent(t, b, &approveAll{}, 3)
	a.mu.Lock()
	a.lateNotices = append(a.lateNotices, "note from nagent: the write_file call abandoned ...")
	a.mu.Unlock()
	if _, err := a.RunNotices(context.Background(), []background.Notice{firedNotice()}, nil); err != nil {
		t.Fatal(err)
	}
	h := a.history
	if len(h) != 3 || !h[0].Notice || !strings.Contains(h[0].Content, "abandoned") || !h[1].Notice {
		t.Fatalf("history = %+v", h)
	}
}

// The summariser reads notices as the runtime's, not the user's
// (design §20.3).
func TestCompactionLabelsNotices(t *testing.T) {
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: "note from nagent: alarm a1 fired.", Notice: true,
			Attachments: []llm.Attachment{{Ref: "a1", Kind: background.NoticeKind, Content: "memo: " + marker}}},
		{Role: llm.RoleUser, Content: "本当の依頼"},
	}
	out := renderTranscriptAt(msgs, 1000, 1000)
	if strings.Contains(out, "[user] note from nagent") || strings.Contains(out, "[user attached notice") {
		t.Errorf("a notice rendered as the user's:\n%s", out)
	}
	if !strings.Contains(out, "[runtime notice] note from nagent: alarm a1 fired.") ||
		!strings.Contains(out, "[runtime notice notice a1] memo: "+marker) {
		t.Errorf("render:\n%s", out)
	}
	if !strings.Contains(out, "[user] 本当の依頼") {
		t.Errorf("the user's own message lost its label:\n%s", out)
	}
	if !strings.Contains(compactPrompt, "[runtime notice]") {
		t.Error("the summariser is not told what a runtime notice is")
	}
}
