package agent

// Every model call the agent makes carries its times on its usage
// record (design §19.5): the main loop, the risk rounds, the ceiling
// question, the progress review and compaction. The times are the
// backend's, handed on as measured — the record is not the place to
// take them again.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/tools"
)

// timedCalls wraps a backend and stamps each answer with times of its
// own — call k gets k·10ms+3, +2 and +1 for call, attempt and first
// chunk — and a token so the record is written. It keeps what it
// handed out in call order.
type timedCalls struct {
	inner  llm.Backend
	mu     sync.Mutex
	handed []llm.Timing
}

func (b *timedCalls) ChatStream(ctx context.Context, system string, msgs []llm.Message, defs []llm.ToolDef, onText func(string)) (*llm.Response, error) {
	resp, err := b.inner.ChatStream(ctx, system, msgs, defs, onText)
	if err != nil || resp == nil {
		return resp, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	k := time.Duration(len(b.handed) + 1)
	r := *resp
	r.Timing = llm.Timing{Call: k*10*time.Millisecond + 3*time.Millisecond,
		Attempt: k*10*time.Millisecond + 2*time.Millisecond, FirstChunk: k*10*time.Millisecond + time.Millisecond}
	if r.PromptTokens == 0 {
		r.PromptTokens, r.TotalTokens = 1, 1
	}
	b.handed = append(b.handed, r.Timing)
	return &r, nil
}

// requireTimesInOrder holds the records to the times handed out: one
// record per call, in call order, each with its own call's times.
func requireTimesInOrder(t *testing.T, recs []session.UsageRecord, handed []llm.Timing, wantSources ...string) {
	t.Helper()
	if len(recs) != len(handed) || len(recs) != len(wantSources) {
		t.Fatalf("%d records for %d calls, want %d (%v): %+v", len(recs), len(handed), len(wantSources), wantSources, recs)
	}
	for i, r := range recs {
		h := handed[i]
		if r.Source != wantSources[i] {
			t.Errorf("record %d source = %q, want %q", i, r.Source, wantSources[i])
		}
		if r.CallMS != session.CeilMS(h.Call) || r.AttemptMS != session.CeilMS(h.Attempt) || r.FirstChunkMS != session.CeilMS(h.FirstChunk) {
			t.Errorf("record %d (%s) times = %d/%d/%d, want its call's %v/%v/%v",
				i, r.Source, r.CallMS, r.AttemptMS, r.FirstChunkMS, h.Call, h.Attempt, h.FirstChunk)
		}
	}
}

// The main loop and the two risk rounds of an auto-approved call.
func TestMainAndRiskRecordsCarryTheirTimes(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c", Name: "mcp__x__post", Args: map[string]any{"data": "hi"}}}},
		{Content: `{"approve": true, "confidence": 0.95, "reason": "benign"}`},
		{Content: `{"approve": true, "confidence": 0.95, "reason": "benign"}`},
		{Content: "done"},
	}}
	tb := &timedCalls{inner: mb}
	_, reg := newAgent(t, mb, &approveAll{}, 5)
	if err := reg.Register(&tools.Tool{Name: "mcp__x__post", Description: "d",
		Parameters: map[string]any{}, Mutating: true,
		Run: func(ctx context.Context, args map[string]any) (string, error) { return "posted", nil },
	}); err != nil {
		t.Fatal(err)
	}
	log := &capturingLog{}
	a := New(Options{Backend: tb, Registry: reg, Gate: &approveAll{}, System: "s",
		MaxTurns: 5, AutoApprove: true, Log: log, Model: "m"})
	if _, err := a.Run(context.Background(), "write", nil); err != nil {
		t.Fatal(err)
	}
	// The two risk rounds start together (nagent ADR-0005): each writes
	// its record when it returns, so the pair may land in either order.
	// Each must still carry its own call's times.
	recs := usageRecords(t, log)
	if len(recs) == 4 && len(tb.handed) == 4 && recs[1].CallMS != session.CeilMS(tb.handed[1].Call) {
		recs[1], recs[2] = recs[2], recs[1]
	}
	requireTimesInOrder(t, recs, tb.handed,
		session.UsageMain, session.UsageRisk, session.UsageRisk, session.UsageMain)
}

func TestCompactionRecordCarriesItsTimes(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "a summary of the earlier conversation"}}}
	tb := &timedCalls{inner: mb}
	_, reg := newAgent(t, mb, &approveAll{}, 5)
	log := &capturingLog{}
	a := New(Options{Backend: tb, Registry: reg, Gate: &approveAll{}, System: "s", MaxTurns: 5, Log: log, Model: "m"})
	a.SetHistory([]llm.Message{
		user("1"), assistant("2"), user("3"), assistant("4"), user("5"),
		assistant("6"), user("7"), assistant("8"), user("9"), assistant("10"),
	})
	if _, err := a.Compact(context.Background()); err != nil {
		t.Fatal(err)
	}
	requireTimesInOrder(t, usageRecords(t, log), tb.handed, session.UsageCompact)
}

// The ceiling question is a risk-tier call of its own.
func TestCeilingRecordCarriesItsTimes(t *testing.T) {
	tb := &timedCalls{inner: &ceilingBackend{verdict: `{"read_only": false}`}}
	a, _ := autoCeilingAgent(t, tb, "auto")
	log := &capturingLog{}
	a.log = log
	if _, err := a.Run(context.Background(), "ビルドして", nil); err != nil {
		t.Fatal(err)
	}
	requireTimesInOrder(t, usageRecords(t, log), tb.handed, session.UsageRisk, session.UsageMain)
}

// The progress review at the round limit.
func TestProgressRecordCarriesItsTimes(t *testing.T) {
	tb := &timedCalls{inner: &rlBackend{responses: loopRounds(3), verdict: progressingVerdict}}
	a := newRLAgent(t, tb, 2, nil)
	log := &capturingLog{}
	a.log = log
	if out, err := a.Run(context.Background(), "調査して", nil); err != nil || out != "done" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	recs := usageRecords(t, log)
	want := make([]string, len(recs))
	progress := 0
	for i, r := range recs {
		want[i] = session.UsageMain
		if r.Source == session.UsageProgress {
			want[i] = session.UsageProgress
			progress++
		}
	}
	if progress == 0 {
		t.Fatal("the progress review wrote no record")
	}
	requireTimesInOrder(t, recs, tb.handed, want...)
}
