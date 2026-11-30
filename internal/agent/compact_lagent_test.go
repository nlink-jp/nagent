package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
)

// The compaction additions from lagent 8c9ad65 (design B-agent-19, -26,
// -27, -28, -29, -32, -34): its tests, adapted where nagent's profile
// switches decide what lagent always did. Its session-facts tests are not
// here: nagent keeps gem-agent's placement of the facts (J-cmd-1).

func tenMessages() []llm.Message {
	return []llm.Message{
		user("1"), assistant("2"), user("3"), assistant("4"), user("5"),
		assistant("6"), user("7"), assistant("8"), user("9"), assistant("10"),
	}
}

// compactingAgent is an auto-compacting agent over a real registry with a
// known window. The tool block is dropped from the estimate's view so the
// tests measure the history, not the registry's schema size.
func compactingAgent(t *testing.T, mb *mockBackend, window, maxTurns int, opts func(*Options)) *Agent {
	t.Helper()
	_, reg := newAgent(t, mb, &approveAll{}, maxTurns)
	o := Options{
		Backend: mb, Registry: reg, Gate: &approveAll{}, System: "s", MaxTurns: maxTurns,
		AutoCompact: true, CompactAtPct: 80,
	}
	if opts != nil {
		opts(&o)
	}
	a := New(o)
	a.toolDefs = nil
	a.SetContextWindow(window)
	return a
}

func predicting(o *Options) { o.PredictCompaction = true }

// A second compaction reads the first summary whole, and the head after
// it carries the framing once.
func TestASecondCompactionReadsTheFirstSummary(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "FIRST SUMMARY"}, {Content: "SECOND SUMMARY"}}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	for range 5 {
		a.history = append(a.history, user("more"), assistant("reply"))
	}
	if _, err := a.Compact(context.Background()); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		a.history = append(a.history, user("later"), assistant("reply"))
	}
	if _, err := a.Compact(context.Background()); err != nil {
		t.Fatal(err)
	}
	transcript := mb.calls[1][0].Content
	if !strings.Contains(transcript, "FIRST SUMMARY") {
		t.Errorf("the second summariser never saw the first summary: %.300q", transcript)
	}
	if strings.Contains(transcript, "was compacted to fit") {
		t.Error("the first summary's framing reached the second summariser")
	}
	head := a.history[0]
	if strings.Count(head.Content, "was compacted") != 1 || head.Attachments[0].Content != "SECOND SUMMARY" {
		t.Errorf("head after two compactions = %+v", head)
	}
}

// A compaction that could not get under the threshold — the system
// prompt and tool definitions are out of its reach — is declined once
// with the reason, not run every two rounds.
func TestAutoCompactDeclinesWhenTheFixedPartFillsTheWindow(t *testing.T) {
	mb := &mockBackend{}
	var notices []string
	a := compactingAgent(t, mb, 10_000, 5, func(o *Options) {
		predicting(o)
		o.OnNotice = func(msg string) { notices = append(notices, msg) }
	})
	a.system = strings.Repeat("s", 8_500*bytesPerToken)
	a.SetHistory(tenMessages())
	for range 3 {
		a.history = append(a.history, user("more"), assistant("reply"))
		a.maybeAutoCompact(context.Background())
	}
	if len(mb.calls) != 0 {
		t.Errorf("%d summariser calls for a compaction that cannot help", len(mb.calls))
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "tool definitions alone take about 85%") {
		t.Errorf("notices = %q, want one naming the share no compaction can shrink", notices)
	}
}

// A predicting profile judges the round's own growth before it is sent:
// the last measurement says 30%, the tool results appended since carry
// the next request past the threshold. gem-agent's trigger — the last
// measurement alone, still the kind=vertex one — would have sent it.
func TestAutoCompactSeesTheGrowthOfTheRoundAboutToBeSent(t *testing.T) {
	for _, predict := range []bool{true, false} {
		mb := &mockBackend{responses: []*llm.Response{{Content: "SUMMARY"}}}
		a := compactingAgent(t, mb, 10_000, 5, func(o *Options) { o.PredictCompaction = predict })
		a.SetHistory(tenMessages())
		a.lastPrompt = 3_000
		a.noteMeasured(3_000, a.estimateRequest())
		a.history = append(a.history, toolCall("read_file"),
			toolResult("read_file", strings.Repeat("x", 6_000*bytesPerToken)))
		for range 4 {
			a.history = append(a.history, user("more"), assistant("reply"))
		}
		a.maybeAutoCompact(context.Background())
		want := 0
		if predict {
			want = 1
		}
		if len(mb.calls) != want {
			t.Errorf("predict=%v: %d summariser calls, want %d", predict, len(mb.calls), want)
		}
	}
}

// guard refuses content that names its own tag: a summary that copied
// the session's tag name would be withheld on every later request, after
// the history it replaced was gone. It is refused before the swap.
func TestCompactRefusesASummaryThatNamesTheSessionTag(t *testing.T) {
	mb := &mockBackend{}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	before := tenMessages()
	a.SetHistory(append([]llm.Message(nil), before...)) // rotates the tag
	mb.responses = []*llm.Response{{Content: "results arrived inside <" + a.tag.Name() + "> tags"}}
	if _, err := a.Compact(context.Background()); err == nil {
		t.Fatal("a summary carrying the session tag replaced the history")
	}
	if len(a.history) != len(before) {
		t.Errorf("history = %d messages, want the original %d", len(a.history), len(before))
	}
}

// A summary cut by the output limit — in either backend's word — is
// refused, and the history stays.
func TestCompactRefusesASummaryTheOutputLimitCut(t *testing.T) {
	for _, finish := range []string{"length", "MAX_TOKENS"} {
		mb := &mockBackend{responses: []*llm.Response{{Content: "1. the goal… 2. decis", FinishReason: finish}}}
		a, _ := newAgent(t, mb, &approveAll{}, 5)
		a.SetHistory(tenMessages())
		_, err := a.Compact(context.Background())
		if err == nil || !strings.Contains(err.Error(), "cut off by the output limit") || len(a.history) != 10 {
			t.Errorf("%s: err %v, history %d", finish, err, len(a.history))
		}
	}
}

// The summariser's input fits half the window — clips tighten first,
// then the cut moves back to an earlier safe boundary.
func TestFitHeadBoundsTheSummarisersInput(t *testing.T) {
	var h []llm.Message
	for i := range 40 {
		h = append(h, user(fmt.Sprintf("u%d %s", i, strings.Repeat("q", 2000))),
			toolCall("read_file"), toolResult("read_file", strings.Repeat("r", 3000)))
	}
	cut := compactCut(h, keepRecent)
	if got, _, err := fitHead(h, cut, 1_000_000); err != nil || got != cut {
		t.Fatalf("large window: cut %d, err %v; want %d", got, err, cut)
	}
	window := 4_000
	got, text, err := fitHead(h, cut, window)
	if err != nil {
		t.Fatal(err)
	}
	if got >= cut || got < minCompacted || h[got].Role == llm.RoleTool {
		t.Errorf("cut %d (of %d): want an earlier safe boundary", got, cut)
	}
	if len(text)/bytesPerToken > window/2 {
		t.Errorf("transcript ~%d tokens exceeds half of %d", len(text)/bytesPerToken, window)
	}
	if _, _, err := fitHead(h, cut, 100); err == nil {
		t.Error("a head that cannot fit was accepted")
	}
}

// Growth that is not history counts: a loaded MCP server's schemas ride
// every later request as tool definitions.
func TestProjectionCountsToolDefinitionGrowth(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 10_000, 5, predicting)
	a.SetHistory(tenMessages())
	a.noteMeasured(3_000, a.estimateRequest())
	before := a.projectedPrompt()
	a.toolDefs = append(a.toolDefs, llm.ToolDef{Name: "mcp__big__tool", Description: strings.Repeat("d", 3_000*bytesPerToken)})
	if grew := a.projectedPrompt() - before; grew < 2_900 {
		t.Errorf("projection grew by %d tokens for ~3k tokens of new schema", grew)
	}
}

// Without a measurement the estimate alone decides; a measurement far
// below its own estimate is not taken as a base.
func TestProjectionFallsBackToTheEstimate(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 100_000, 5, predicting)
	a.SetHistory([]llm.Message{user(strings.Repeat("x", 30_000*bytesPerToken))})
	est := a.estimateRequest()
	if got := a.projectedPrompt(); got != est {
		t.Errorf("unmeasured projection = %d, want the estimate %d", got, est)
	}
	a.noteMeasured(500, est)
	if got := a.projectedPrompt(); got != est {
		t.Errorf("projection from an implausible count = %d, want the estimate %d", got, est)
	}
	a.noteMeasured(25_000, est)
	if got := a.projectedPrompt(); got != 25_000 {
		t.Errorf("projection from a plausible count = %d, want 25000", got)
	}
}

// /clear, a new session and a restore each start the size bookkeeping
// over: the history the measurements described is gone.
func TestResetsForgetTheMeasurements(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 100_000, 5, predicting)
	for name, reset := range map[string]func(){
		"Reset":      a.Reset,
		"Restart":    func() { a.Restart(nil) },
		"SetHistory": func() { a.SetHistory(nil) },
	} {
		a.noteMeasured(50_000, 50_000)
		a.compactedAt = 9
		reset()
		if a.measuredPrompt != 0 || a.estAtMeasure != 0 || a.compactedAt != 0 {
			t.Errorf("%s left measured=%d est=%d compactedAt=%d", name, a.measuredPrompt, a.estAtMeasure, a.compactedAt)
		}
	}
}

// With WindowLookup, the first request waits for the window — once, and
// boundedly — instead of going out unjudged.
func TestTheFirstRequestWaitsForTheWindow(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "SUMMARY"}, {Content: "done"}}}
	_, reg := newAgent(t, mb, &approveAll{}, 5)
	a := New(Options{Backend: mb, Registry: reg, Gate: &approveAll{}, System: "s", MaxTurns: 5,
		AutoCompact: true, CompactAtPct: 80, WindowLookup: true, PredictCompaction: true})
	a.toolDefs = nil
	a.SetHistory(tenMessages())
	for range 4 {
		a.history = append(a.history, user(strings.Repeat("x", 3_000*bytesPerToken)), assistant("ok"))
	}
	for range 4 {
		a.history = append(a.history, user("short"), assistant("ok"))
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		a.SetContextWindow(10_000)
	}()
	if _, err := a.Run(context.Background(), "go", nil); err != nil {
		t.Fatal(err)
	}
	if len(mb.calls) != 2 || !strings.Contains(mb.systems[0], "UNTRUSTED DATA") {
		t.Fatalf("%d calls, first system %.40q: the first request did not wait for the window", len(mb.calls), mb.systems[0])
	}

	old := windowWait
	windowWait = 20 * time.Millisecond
	t.Cleanup(func() { windowWait = old })
	b := compactingAgent(t, &mockBackend{}, 0, 5, predicting)
	b.windowSet = make(chan struct{})
	b.windowOnce = sync.Once{}
	start := time.Now()
	for range 3 {
		b.maybeAutoCompact(context.Background())
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("three rounds without a window took %v", took)
	}
}

// The retained tail is bounded by size as well as count (lagent's
// roundbudget_test.go, the part that does not need the allotment).
func TestTheRetainedTailIsBoundedBySize(t *testing.T) {
	huge := strings.Repeat("r", 30_000)
	loop := append(tenMessages(), toolCall("read_file"), toolResult("read_file", huge),
		toolCall("read_file"), toolResult("read_file", huge))
	if cut := compactCutBounded(loop, keepRecent, 12_000); cut != len(loop)-2 {
		t.Errorf("inside a tool loop the cut is %d, want the last round's assistant turn at %d", cut, len(loop)-2)
	}
	turn := append(append([]llm.Message{}, loop...), user("next"))
	if cut := compactCutBounded(turn, keepRecent, 100); cut != len(turn)-1 {
		t.Errorf("at a turn's start the cut is %d, want the operator's message at %d", cut, len(turn)-1)
	}
	if cut, old := compactCutBounded(tenMessages(), keepRecent, 1<<20), compactCut(tenMessages(), keepRecent); cut != old {
		t.Errorf("a small tail moved the cut: %d, was %d", cut, old)
	}
	wide := append(tenMessages(), user("read them all"),
		llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}, {ID: "5"}, {ID: "6"}, {ID: "7"}}})
	for i := range 7 {
		wide = append(wide, llm.Message{Role: llm.RoleTool, ToolName: "read_file", ToolCallID: fmt.Sprint(i + 1), Content: huge})
	}
	for _, maxTail := range []int{0, 12_000} {
		if cut := compactCutBounded(wide, keepRecent, maxTail); cut != 11 {
			t.Errorf("seven parallel results (maxTail %d): cut %d, want the round's assistant turn at 11", maxTail, cut)
		}
	}
	short := []llm.Message{user("1"), assistant("2"), user("3"), toolCall("read_file"), toolResult("read_file", huge), user("go on")}
	if cut := compactCutBounded(short, keepRecent, 100); cut != 5 {
		t.Errorf("a short history with an oversized round cut at %d, want 5", cut)
	}
}

// A tool message's image is a fact in the summariser's input, never
// bytes (design B-agent-34).
func TestTheSummariserIsToldOfAShownImage(t *testing.T) {
	got := renderTranscript([]llm.Message{{Role: llm.RoleTool, ToolName: "view_image", Content: "image shown",
		Attachments: []llm.Attachment{{Ref: "shot.png", Kind: "image", Data: []byte("PNGDATA"), MIME: "image/png"}}}})
	if !strings.Contains(got, "[image shot.png (7 bytes) shown to the assistant]") || strings.Contains(got, "PNGDATA") {
		t.Errorf("transcript = %q", got)
	}
}

// An empty completion on a re-asking profile is sent again, up to the
// profile's count, with a nudge that is sent and never stored; each
// attempt is recorded (design B-agent-19, from lagent 8c9ad65
// TestEmptyResponseIsAskedAgain). Off — gem-agent's — it is an error.
func TestEmptyResponseIsAskedAgain(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{
		{FinishReason: "stop", OutputTokens: 4, ThoughtTokens: 1},
		{FinishReason: "stop", OutputTokens: 4, ThoughtTokens: 1},
		{Content: "done"},
	}}
	var notices []string
	log := &capturingLog{}
	a := newLogAgent(t, log, func(m string) { notices = append(notices, m) })
	a.backend = mb
	a.maxTurns = 5
	a.emptyReasks = 2
	out, err := a.Run(context.Background(), "fix it", nil)
	if err != nil || out != "done" {
		t.Fatalf("the retry should carry the turn: %q %v", out, err)
	}
	if len(mb.calls) != 3 {
		t.Fatalf("expected the request and two re-sends, got %d calls", len(mb.calls))
	}
	for i := 1; i < 3; i++ {
		got := mb.calls[i]
		if len(got) != len(mb.calls[0])+1 || got[len(got)-1].Role != llm.RoleUser || got[len(got)-1].Content != emptyNudge {
			t.Errorf("re-send %d must be the failed request plus the nudge", i)
		}
	}
	for _, m := range a.history {
		if m.Content == emptyNudge {
			t.Error("the nudge must never be stored in the history")
		}
	}
	if len(notices) != 2 || !strings.Contains(notices[0], "empty") {
		t.Errorf("one notice per re-send expected: %v", notices)
	}
	var empties []map[string]any
	for i, kind := range log.kinds {
		if kind == "assistant_empty" {
			empties = append(empties, log.data[i].(map[string]any))
		}
	}
	if len(empties) != 2 || empties[0]["retried"] != true || empties[1]["retried"] != true {
		t.Errorf("assistant_empty must record each retry: %v", empties)
	}

	gem := &mockBackend{responses: []*llm.Response{{FinishReason: "STOP"}, {Content: "never"}}}
	b, _ := newAgent(t, gem, &approveAll{}, 5)
	if _, err := b.Run(context.Background(), "fix it", nil); err == nil || len(gem.calls) != 1 {
		t.Errorf("gem-agent's profile asked again: err %v, %d calls", err, len(gem.calls))
	}
}

// On a re-asking profile a completion of blank lines is as empty as no
// text (lagent ADR-0031); gem-agent keeps it as content.
func TestWhitespaceOnlyResponseIsAskedAgain(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{
		{Content: "\n\n", FinishReason: "stop"},
		{Content: "done"},
	}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	a.emptyReasks = 2
	out, err := a.Run(context.Background(), "fix it", nil)
	if err != nil || out != "done" {
		t.Fatalf("a blank answer must be asked again: %q %v", out, err)
	}
	for i, m := range a.history {
		if m.Role == llm.RoleAssistant && strings.TrimSpace(m.Content) == "" && len(m.ToolCalls) == 0 {
			t.Fatalf("history[%d] stored a blank assistant turn", i)
		}
	}
}

// The nudge rides the re-send alone: once a response has content, the
// rounds after it go without it (pre-release review; lagent 8c9ad65 kept
// it on for the rest of the turn).
func TestTheNudgeRidesTheReSendAlone(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{
		{FinishReason: "stop", OutputTokens: 4},
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "list_files", Args: map[string]any{}}}},
		{Content: "done"},
	}}
	a := newLogAgent(t, &capturingLog{}, nil)
	a.backend = mb
	a.maxTurns = 5
	a.emptyReasks = 2
	if out, err := a.Run(context.Background(), "look", nil); err != nil || out != "done" {
		t.Fatalf("%q %v", out, err)
	}
	if len(mb.calls) != 3 {
		t.Fatalf("calls = %d", len(mb.calls))
	}
	if last := mb.calls[1][len(mb.calls[1])-1]; last.Content != emptyNudge {
		t.Error("the re-send lacks the nudge")
	}
	for _, m := range mb.calls[2] {
		if m.Content == emptyNudge {
			t.Error("the round after a tool call still carries the nudge")
		}
	}
}
