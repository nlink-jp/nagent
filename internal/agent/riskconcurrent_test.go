package agent

// The review's two judgments start together (nagent ADR-0005, design
// §25.3). These tests hold the ladder to the outcomes running them in
// order gives (§25.4), and to what starting together adds: the second
// is cut off, never outlives the ladder, and its answer and failure are
// not used when the first does not approve (G-Q1, G-Q2).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/tools"
)

// judge scripts one judgment's answer.
type judge struct {
	answer string // the verdict's JSON; ignored when err is set
	err    error
	// waitFor, when set, holds the answer until it is closed (or the
	// call's context ends).
	waitFor <-chan struct{}
	// untilCancel holds the call until its context is canceled, then
	// returns the context's error after release (if set) is closed.
	untilCancel bool
	release     <-chan struct{}
}

// pairBackend answers the two judgments by their scripts, telling them
// apart by the system prompt (secondJudgment).
type pairBackend struct {
	mu            sync.Mutex
	first, second judge
	calls         [2]int
	arrived       [2]chan struct{}
	returned      [2]chan struct{}
	canceled      [2]bool
	inFlight      int
}

func newPair(first, second judge) *pairBackend {
	b := &pairBackend{first: first, second: second}
	for i := range b.arrived {
		b.arrived[i] = make(chan struct{})
		b.returned[i] = make(chan struct{})
	}
	return b
}

func (b *pairBackend) ChatStream(ctx context.Context, system string, _ []llm.Message, defs []llm.ToolDef, _ func(string)) (*llm.Response, error) {
	if len(defs) != 0 || !strings.Contains(system, "security reviewer") {
		return &llm.Response{Content: "done"}, nil
	}
	i, j := 0, b.first
	if secondJudgment(system) {
		i, j = 1, b.second
	}
	b.mu.Lock()
	b.calls[i]++
	b.inFlight++
	first := b.calls[i] == 1
	b.mu.Unlock()
	if first {
		close(b.arrived[i])
	}
	defer func() {
		b.mu.Lock()
		b.inFlight--
		b.mu.Unlock()
		if first {
			close(b.returned[i])
		}
	}()
	if j.untilCancel {
		<-ctx.Done()
		b.mu.Lock()
		b.canceled[i] = true
		b.mu.Unlock()
		if j.release != nil {
			<-j.release
		}
		return nil, ctx.Err()
	}
	if j.waitFor != nil {
		select {
		case <-j.waitFor:
		case <-ctx.Done():
			b.mu.Lock()
			b.canceled[i] = true
			b.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	if j.err != nil {
		return nil, j.err
	}
	return &llm.Response{Content: j.answer, PromptTokens: 1, TotalTokens: 1}, nil
}

func (b *pairBackend) state() (calls [2]int, canceled [2]bool, inFlight int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls, b.canceled, b.inFlight
}

// kindLog keeps each record's kind and data.
type kindLog struct {
	mu   sync.Mutex
	recs []struct {
		kind string
		data any
	}
}

func (l *kindLog) Log(kind string, data any) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, struct {
		kind string
		data any
	}{kind, data})
	return nil
}

func (l *kindLog) count(kind string, match func(any) bool) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, r := range l.recs {
		if r.kind == kind && (match == nil || match(r.data)) {
			n++
		}
	}
	return n
}

func riskUsage(d any) bool {
	r, ok := d.(session.UsageRecord)
	return ok && r.Source == session.UsageRisk
}

type pairAgent struct {
	*Agent
	log     *kindLog
	notices *[]string
	mu      *sync.Mutex
}

func (p pairAgent) noticeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(*p.notices)
}

func newPairAgent(t *testing.T, b llm.Backend, inOrder bool) pairAgent {
	t.Helper()
	reg, err := tools.New(t.TempDir(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	log := &kindLog{}
	var mu sync.Mutex
	var notices []string
	a := New(Options{Backend: b, Registry: reg, Gate: &recordingGate{}, System: "sys", MaxTurns: 5,
		AutoApprove: true, Log: log, RiskInOrder: inOrder,
		OnNotice: func(m string) { mu.Lock(); notices = append(notices, m); mu.Unlock() }})
	a.turnInput = "ビルドして"
	return pairAgent{a, log, &notices, &mu}
}

// decideWithin runs the ladder and fails the test, instead of hanging,
// when it does not return in time.
func decideWithin(t *testing.T, a *Agent, ctx context.Context, d time.Duration) AutoDecision {
	t.Helper()
	got := make(chan AutoDecision, 1)
	go func() { got <- a.decideAuto(ctx, shellCall("make build")) }()
	select {
	case r := <-got:
		return r
	case <-time.After(d):
		t.Fatalf("the ladder did not return within %s", d)
		return AutoDecision{}
	}
}

const (
	vYes    = `{"approve": true, "confidence": 0.95, "reason": "fits"}`
	vEdge   = `{"approve": true, "confidence": 0.8, "reason": "just sure"}`
	vUnsure = `{"approve": true, "confidence": 0.40, "reason": "not sure"}`
	vNo     = `{"approve": false, "confidence": 0.95, "reason": "contradicts"}`
)

// TestTheJudgmentsStartTogether: the first is held until the second has
// arrived. A ladder that waits for the first before starting the second
// never gets there.
func TestTheJudgmentsStartTogether(t *testing.T) {
	b := newPair(judge{answer: vYes}, judge{answer: vYes})
	b.first.waitFor = b.arrived[1]
	a := newPairAgent(t, b, false)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if d := decideWithin(t, a.Agent, ctx, 3*time.Second); !d.Approved {
		t.Fatalf("not approved (the second never arrived while the first waited?): %s", d.Reason)
	}
}

// TestRiskInOrderRunsTheSecondAfterTheFirst: the switch cmd sets for
// kind=openai (design §25.7) keeps today's order, and the second is not
// called at all when the first does not approve.
func TestRiskInOrderRunsTheSecondAfterTheFirst(t *testing.T) {
	// The first is held until the second arrives, which in order it
	// never does: the hold ends only with the context, and the second is
	// never asked. At once, the second arrives and both approve.
	b := newPair(judge{answer: vYes}, judge{answer: vYes})
	b.first.waitFor = b.arrived[1]
	a := newPairAgent(t, b, true)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	d := decideWithin(t, a.Agent, ctx, 3*time.Second)
	if d.Approved || d.Reason != "risk evaluation interrupted" {
		t.Fatalf("got %+v: the second ran while the first was still out", d)
	}
	if calls, _, _ := b.state(); calls[1] != 0 {
		t.Errorf("the second was asked before the first answered (%d calls)", calls[1])
	}
	b = newPair(judge{answer: vYes}, judge{answer: vYes})
	b.second.waitFor = b.returned[0]
	a = newPairAgent(t, b, true)
	if d := decideWithin(t, a.Agent, context.Background(), 3*time.Second); !d.Approved {
		t.Fatalf("not approved: %s", d.Reason)
	}
	b = newPair(judge{answer: vNo}, judge{answer: vYes})
	a = newPairAgent(t, b, true)
	decideWithin(t, a.Agent, context.Background(), 3*time.Second)
	if calls, _, _ := b.state(); calls[1] != 0 {
		t.Errorf("in order, the second ran after the first escalated (%d calls)", calls[1])
	}
}

// inOrderOutcome is the ladder as it was when the rounds ran in order
// (design §25.4), written out independently of the code under test.
func inOrderOutcome(first, second judge) (approved bool, reason string, confidence float64, known bool, notices int) {
	parse := func(j judge) (approve bool, conf float64, why string) {
		switch j.answer {
		case vYes:
			return true, 0.95, "fits"
		case vEdge:
			return true, 0.8, "just sure"
		case vUnsure:
			return true, 0.40, "not sure"
		}
		return false, 0.95, "contradicts"
	}
	escalate := func(j judge) (bool, string, float64, bool, int) {
		ok, conf, why := parse(j)
		if ok {
			why = fmt.Sprintf("%s (confidence %.2f below %.2f)", why, conf, minConfidence)
		}
		return false, why, conf, true, 0
	}
	if first.err != nil {
		return false, "risk evaluation failed: " + first.err.Error(), 0, false, 1
	}
	if ok, conf, _ := parse(first); !ok || conf < minConfidence {
		return escalate(first)
	}
	if second.err != nil {
		return false, "risk evaluation failed: " + second.err.Error(), 0, false, 1
	}
	if ok, conf, why := parse(second); ok && conf >= minConfidence {
		return true, why, conf, true, 0
	}
	return escalate(second)
}

// TestTheOutcomeIsTheInOrderOne: every pair of answers, including the
// bar's edge, gives the decision, reason, confidence and notice running
// in order gave — at once and in order alike. The auto_decision record
// is written from this decision by the call site, unchanged.
func TestTheOutcomeIsTheInOrderOne(t *testing.T) {
	answers := []struct {
		name string
		j    judge
	}{
		{"yes", judge{answer: vYes}},
		{"edge", judge{answer: vEdge}},
		{"unsure", judge{answer: vUnsure}},
		{"no", judge{answer: vNo}},
		{"fail", judge{err: errors.New("judge down")}},
	}
	for _, inOrder := range []bool{false, true} {
		for _, f := range answers {
			for _, s := range answers {
				name := fmt.Sprintf("inOrder=%v/%s-%s", inOrder, f.name, s.name)
				t.Run(name, func(t *testing.T) {
					b := newPair(f.j, s.j)
					a := newPairAgent(t, b, inOrder)
					d := decideWithin(t, a.Agent, context.Background(), 3*time.Second)
					ok, reason, conf, known, notices := inOrderOutcome(f.j, s.j)
					if d.Approved != ok || d.Reason != reason || d.Confidence != conf || d.ConfidenceKnown != known || !d.ModelConsulted {
						t.Errorf("got approved=%v reason=%q conf=%v known=%v consulted=%v\nwant approved=%v reason=%q conf=%v known=%v",
							d.Approved, d.Reason, d.Confidence, d.ConfidenceKnown, d.ModelConsulted, ok, reason, conf, known)
					}
					if n := a.noticeCount(); n != notices {
						t.Errorf("notices = %d, want %d", n, notices)
					}
				})
			}
		}
	}
}

// TestTheSecondIsCutOff: when the first does not approve, the second's
// context is canceled, it leaves a risk_cut record and no usage record.
func TestTheSecondIsCutOff(t *testing.T) {
	for _, first := range []judge{{answer: vNo}, {answer: vUnsure}, {err: errors.New("judge down")}} {
		b := newPair(first, judge{untilCancel: true})
		b.first.waitFor = b.arrived[1] // the second is running when the first concludes
		a := newPairAgent(t, b, false)
		d := decideWithin(t, a.Agent, context.Background(), 3*time.Second)
		if d.Approved {
			t.Fatalf("approved: %s", d.Reason)
		}
		if _, canceled, _ := b.state(); !canceled[1] {
			t.Error("the second was not canceled")
		}
		if n := a.log.count(recordRiskCut, func(d any) bool {
			m, ok := d.(map[string]any)
			return ok && m["call_ms"] != nil && m["model"] != nil
		}); n != 1 {
			t.Errorf("risk_cut records = %d, want 1", n)
		}
		if n := a.log.count(session.KindUsage, riskUsage); n != boolInt(first.err == nil) {
			t.Errorf("risk usage records = %d (only a judgment that finished is recorded)", n)
		}
	}
}

// TestTheLadderWaitsForTheCutSecond: the second never outlives the
// ladder, so nothing it records lands after the decision.
func TestTheLadderWaitsForTheCutSecond(t *testing.T) {
	release := make(chan struct{})
	b := newPair(judge{answer: vNo}, judge{untilCancel: true, release: release})
	b.first.waitFor = b.arrived[1]
	a := newPairAgent(t, b, false)
	got := make(chan AutoDecision, 1)
	go func() { got <- a.decideAuto(context.Background(), shellCall("make build")) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, canceled, _ := b.state(); canceled[1] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the second was never canceled")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-got:
		t.Fatal("the ladder returned while the cut-off second was still running")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("the ladder did not return after the second did")
	}
	if _, _, inFlight := b.state(); inFlight != 0 {
		t.Errorf("%d calls still in flight after the ladder returned", inFlight)
	}
}

// TestACutSecondsFailureIsNotAnnounced: the second's failure, when the
// first did not approve, would not have happened in order (G-Q2): no
// notice, and the once-a-session notice is not spent.
func TestACutSecondsFailureIsNotAnnounced(t *testing.T) {
	b := newPair(judge{answer: vNo}, judge{err: errors.New("judge down")})
	b.first.waitFor = b.returned[1] // the second has failed before the first concludes
	a := newPairAgent(t, b, false)
	if d := decideWithin(t, a.Agent, context.Background(), 3*time.Second); d.Reason != "contradicts" {
		t.Errorf("reason = %q, want the first's", d.Reason)
	}
	if n := a.noticeCount(); n != 0 {
		t.Errorf("notices = %d, want 0", n)
	}
	// It failed on its own, before any cut: nothing was cut off.
	if n := a.log.count(recordRiskCut, nil); n != 0 {
		t.Errorf("risk_cut written for a second that failed before the cut")
	}
	// The notice is still there for a real failure.
	a.backend = newPair(judge{err: errors.New("judge down")}, judge{answer: vYes})
	decideWithin(t, a.Agent, context.Background(), 3*time.Second)
	if n := a.noticeCount(); n != 1 {
		t.Errorf("a real failure after it: notices = %d, want 1", n)
	}
}

// TestBothFailOneNotice: the first's failure is the one reported.
func TestBothFailOneNotice(t *testing.T) {
	b := newPair(judge{err: errors.New("first down")}, judge{err: errors.New("second down")})
	a := newPairAgent(t, b, false)
	d := decideWithin(t, a.Agent, context.Background(), 3*time.Second)
	if d.Reason != "risk evaluation failed: first down" {
		t.Errorf("reason = %q", d.Reason)
	}
	if n := a.noticeCount(); n != 1 {
		t.Errorf("notices = %d, want 1", n)
	}
}

// TestTheSecondFinishingFirst: its approval waits for the first, which
// escalates; the second ran to the end, so its usage is recorded.
func TestTheSecondFinishingFirst(t *testing.T) {
	b := newPair(judge{answer: vNo}, judge{answer: vYes})
	b.first.waitFor = b.returned[1]
	a := newPairAgent(t, b, false)
	d := decideWithin(t, a.Agent, context.Background(), 3*time.Second)
	if d.Approved || d.Reason != "contradicts" {
		t.Errorf("got %+v, want the first's escalation", d)
	}
	if n := a.log.count(session.KindUsage, riskUsage); n != 2 {
		t.Errorf("risk usage records = %d, want 2", n)
	}
	if n := a.log.count(recordRiskCut, nil); n != 0 {
		t.Errorf("risk_cut written for a second that finished")
	}
}

// TestASecondWhoseAnswerCannotBeReadIsNotCut: it finished, so its usage
// record is written, and nothing was cut off — though its answer is an
// error to the ladder (design §25.6).
func TestASecondWhoseAnswerCannotBeReadIsNotCut(t *testing.T) {
	b := newPair(judge{answer: vNo}, judge{answer: "not a verdict"})
	b.first.waitFor = b.returned[1]
	a := newPairAgent(t, b, false)
	if d := decideWithin(t, a.Agent, context.Background(), 3*time.Second); d.Reason != "contradicts" {
		t.Errorf("reason = %q, want the first's", d.Reason)
	}
	if n := a.log.count(session.KindUsage, riskUsage); n != 2 {
		t.Errorf("risk usage records = %d, want 2", n)
	}
	if n := a.log.count(recordRiskCut, nil); n != 0 {
		t.Errorf("risk_cut written for a second that finished")
	}
}

// TestTheOperatorsCancelReachesBoth: an interruption, not a failure.
func TestTheOperatorsCancelReachesBoth(t *testing.T) {
	b := newPair(judge{untilCancel: true}, judge{untilCancel: true})
	// The second outlasts the first, so the ladder finds it running
	// when the first returns, as it does a round it would cut off.
	b.second.release = b.returned[0]
	a := newPairAgent(t, b, false)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-b.arrived[0]; <-b.arrived[1]; cancel() }()
	d := decideWithin(t, a.Agent, ctx, 3*time.Second)
	if d.Approved || d.Reason != "risk evaluation interrupted" {
		t.Errorf("got %+v", d)
	}
	if _, canceled, _ := b.state(); !canceled[0] || !canceled[1] {
		t.Errorf("canceled = %v, want both", canceled)
	}
	if n := a.noticeCount(); n != 0 {
		t.Errorf("notices = %d, want 0", n)
	}
	// The operator stopped both; the ladder cut nothing off (§25.4).
	if n := a.log.count(recordRiskCut, nil); n != 0 {
		t.Errorf("risk_cut written for the operator's cancel")
	}
}

// TestASecondThatCannotBeBuilt: it counts as the second's failure only
// when the first approved, as running in order would have it (G-Q2).
func TestASecondThatCannotBeBuilt(t *testing.T) {
	for _, tc := range []struct {
		first      string
		wantReason string
		notices    int
	}{
		{vNo, "contradicts", 0},
		{vYes, "risk evaluation failed: isolation failed", 1},
	} {
		b := newPair(judge{answer: tc.first}, judge{answer: vYes})
		a := newPairAgent(t, b, false)
		a.riskBuild = func(call llm.ToolCall, withContext bool) (string, string, error) {
			if withContext {
				return "", "", errors.New("isolation failed")
			}
			return a.riskRequest(call, false)
		}
		d := decideWithin(t, a.Agent, context.Background(), 3*time.Second)
		if d.Approved || d.Reason != tc.wantReason {
			t.Errorf("first %s: got %+v, want reason %q", tc.first, d, tc.wantReason)
		}
		if n := a.noticeCount(); n != tc.notices {
			t.Errorf("first %s: notices = %d, want %d", tc.first, n, tc.notices)
		}
		if calls, _, _ := b.state(); calls[1] != 0 {
			t.Errorf("a second that could not be built was asked")
		}
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
