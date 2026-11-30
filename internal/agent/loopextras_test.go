package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// Design B-agent-02 (from lagent 8c9ad65): a call the loop guard stopped
// before it ran is recorded in the transcript as tool_skipped, beside
// the opt-in telemetry event.
func TestLoopGuardSkipIsRecorded(t *testing.T) {
	same := &llm.Response{ToolCalls: []llm.ToolCall{listCall("poll")}}
	b := &rlBackend{responses: []*llm.Response{same, same, same, same, {Content: "done"}}, verdict: progressingVerdict}
	a := newRLAgent(t, b, 20, func(context.Context, RoundLimitInfo) bool { return false })
	log := &capturingLog{}
	a.log = log
	if _, err := a.Run(context.Background(), "poll", nil); err == nil {
		t.Fatal("the loop guard did not stop the turn")
	}
	for i, k := range log.kinds {
		if k == "tool_skipped" {
			if d := log.data[i].(map[string]any); d["name"] != "list_files" || !strings.Contains(d["detail"].(string), "poll") {
				t.Errorf("record = %v", d)
			}
			return
		}
	}
	t.Errorf("no tool_skipped record: %v", log.kinds)
}

// Design B-agent-11 (from lagent 8c9ad65): the round-limit question
// carries the turn's recent calls, oldest first, beside the verdict.
func TestRoundLimitInfoCarriesTheRecentCalls(t *testing.T) {
	var got RoundLimitInfo
	b := &rlBackend{responses: loopRounds(3), verdict: stuckVerdict}
	a := newRLAgent(t, b, 2, func(_ context.Context, info RoundLimitInfo) bool { got = info; return false })
	_, _ = a.Run(context.Background(), "調査して", nil)
	if len(got.RecentCalls) < 2 || !strings.Contains(got.RecentCalls[0], "d0") || !strings.Contains(got.RecentCalls[1], "d1") {
		t.Errorf("recent calls = %q", got.RecentCalls)
	}
	if got.Reason == "" {
		t.Errorf("the verdict is gone beside the calls: %+v", got)
	}
}

// Design B-agent-08 (from lagent 8c9ad65 riskreview_test.go): a failing
// judgment says so once a session, a cancel is not a failure and does
// not spend the notice, and a new session gets its own.
func TestRiskFailureIsSaidOnceASession(t *testing.T) {
	var notices []string
	b := &autoBackend{
		responses: []*llm.Response{
			{ToolCalls: []llm.ToolCall{shellCall("make build")}},
			{ToolCalls: []llm.ToolCall{shellCall("make test")}},
			{Content: "ok"},
		},
		verdictErr: errors.New("model not loaded"),
	}
	a, _, _ := newAutoAgent(t, b, &recordingGate{})
	a.onNotice = func(m string) { notices = append(notices, m) }
	if _, err := a.Run(context.Background(), "build", nil); err != nil {
		t.Fatal(err)
	}
	failed := 0
	for _, n := range notices {
		if strings.Contains(n, "risk evaluation failed") && strings.Contains(n, "model not loaded") && strings.Contains(n, "[model.risk]") {
			failed++
		}
	}
	if failed != 1 {
		t.Errorf("two failed judgments said %d times: %q", failed, notices)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a2, _, _ := newAutoAgent(t, &autoBackend{verdictErr: context.Canceled}, &recordingGate{})
	tc := shellCall("make build")
	if d := a2.judgeFailed(ctx, a2.decide(tc).Verdict, context.Canceled); d.Approved || d.Reason != "risk evaluation interrupted" || a2.riskFailNoticed {
		t.Errorf("cancel: %+v, notice spent %v", d, a2.riskFailNoticed)
	}

	a.Restart(&capturingLog{})
	if a.riskFailNoticed {
		t.Error("a new session inherited the spent notice")
	}
}
