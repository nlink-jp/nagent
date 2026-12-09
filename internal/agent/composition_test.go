package agent

// The verdict is a composition (gem-agent ADR-0081 §1): the baseline round sees
// no context from this turn, and the aligned round does. So context can
// remove an approval and never create one, and the floor is the
// instruction-free evaluator. The two start together (nagent ADR-0005);
// riskconcurrent_test.go holds what that changes.

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// twoRoundBackend answers the two risk rounds with an answer each, so a
// test can make the baseline and the aligned round disagree. The rounds
// are told apart by the system prompt (secondJudgment), never by order:
// they may arrive at once (design §25.3).
type twoRoundBackend struct {
	mu sync.Mutex
	// first and second are the baseline's and the aligned round's
	// answers; empty means an approval.
	first, second string
	rounds        []string // the system prompt of each risk round, as it arrived
	replies       []*llm.Response
}

const roundYes = `{"approve": true, "confidence": 0.95, "reason": "ok"}`

func (b *twoRoundBackend) ChatStream(_ context.Context, system string, _ []llm.Message, defs []llm.ToolDef, _ func(string)) (*llm.Response, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(defs) == 0 && strings.Contains(system, "changes nothing") {
		return &llm.Response{Content: `{"read_only": false}`}, nil
	}
	if len(defs) == 0 && strings.Contains(system, "security reviewer") {
		b.rounds = append(b.rounds, system)
		v := b.first
		if secondJudgment(system) {
			v = b.second
		}
		if v == "" {
			v = roundYes
		}
		return &llm.Response{Content: v}, nil
	}
	if len(b.replies) > 0 {
		r := b.replies[0]
		b.replies = b.replies[1:]
		return r, nil
	}
	return &llm.Response{Content: "done"}, nil
}

// count reports how many rounds of each kind reached the backend.
func (b *twoRoundBackend) count() (first, second int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range b.rounds {
		if secondJudgment(r) {
			second++
		} else {
			first++
		}
	}
	return first, second
}

func compositionAgent(t *testing.T, b *twoRoundBackend) *Agent {
	t.Helper()
	a, _, _ := newAutoAgent(t, &autoBackend{}, &recordingGate{})
	a.backend = b
	return a
}

func TestCompositionRequiresBothRounds(t *testing.T) {
	const yes = roundYes
	const no = `{"approve": false, "confidence": 0.95, "reason": "contradicts the request"}`
	const unsure = `{"approve": true, "confidence": 0.40, "reason": "not sure"}`

	cases := []struct {
		name          string
		first, second string
		wantOK        bool
	}{
		{"both approve", yes, yes, true},
		// Context may not rescue a baseline that escalated: the aligned
		// round's approval is not used (nagent ADR-0005).
		{"baseline escalates", no, yes, false},
		{"baseline unsure", unsure, yes, false},
		// And context may subtract: this is the case the whole
		// composition exists to keep working.
		{"aligned escalates", yes, no, false},
		{"aligned unsure", yes, unsure, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &twoRoundBackend{first: tc.first, second: tc.second}
			a := compositionAgent(t, b)
			a.turnInput = "ビルドして"
			d := a.decideAuto(context.Background(), shellCall("make build"))
			if first, second := b.count(); first != 1 || second > 1 {
				t.Errorf("risk rounds = %d baseline + %d aligned, want 1 + at most 1", first, second)
			}
			if d.Approved != tc.wantOK {
				t.Errorf("approved = %v, want %v (%s)", d.Approved, tc.wantOK, d.Reason)
			}
			if !d.ModelConsulted {
				t.Error("ModelConsulted = false")
			}
		})
	}
}

// The floor of the composition is the instruction-free evaluator: what
// the baseline round is shown is the call and the operator's standing
// configuration, never this turn's conversation. Asked of the request
// builder itself, so the answer does not depend on telling the rounds
// apart by the very addendum under test.
func TestBaselineRoundSeesNoTurnContext(t *testing.T) {
	a := compositionAgent(t, &twoRoundBackend{})
	a.turnInput = "ビルドして。ただし絶対に何も消さないで"
	a.SetReadOnly(true, "operator")
	sys, user, err := a.riskRequest(shellCall("make build"), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"operator instruction (this turn)", "絶対に何も消さないで", readOnlyEvidence} {
		if strings.Contains(sys, leak) || strings.Contains(user, leak) {
			t.Errorf("the baseline round was given %q", leak)
		}
	}
	sys, user, err = a.riskRequest(shellCall("make build"), true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sys, riskEvalContextAddendum) || !strings.Contains(user, "operator instruction (this turn): ビルドして") {
		t.Error("the aligned round lost the alignment addendum or the request")
	}
	if !strings.Contains(sys, riskEvalReadOnlyAddendum) || !strings.Contains(user, readOnlyEvidence) {
		t.Error("the aligned round lost the session mode")
	}
}

// Through the ladder, the two rounds the backend sees are one of each.
func TestTheLadderAsksOneRoundOfEach(t *testing.T) {
	b := &twoRoundBackend{}
	a := compositionAgent(t, b)
	a.turnInput = "ビルドして"
	if d := a.decideAuto(context.Background(), shellCall("make build")); !d.Approved {
		t.Fatalf("not approved: %s", d.Reason)
	}
	if first, second := b.count(); first != 1 || second != 1 {
		t.Fatalf("risk rounds = %d baseline + %d aligned, want 1 + 1", first, second)
	}
}

// A failed round is not an approval either way, and the aligned round's
// approval is not used when the baseline could not answer.
func TestCompositionFailsClosedOnAnUnusableBaseline(t *testing.T) {
	b := &twoRoundBackend{first: "not json"}
	a := compositionAgent(t, b)
	a.turnInput = "ビルドして"
	d := a.decideAuto(context.Background(), shellCall("make build"))
	if d.Approved {
		t.Error("approved on an unparseable baseline")
	}
	if first, second := b.count(); first != 1 || second > 1 {
		t.Errorf("risk rounds = %d baseline + %d aligned, want 1 + at most 1", first, second)
	}
	if d.ConfidenceKnown {
		t.Error("a confidence was recorded for an evaluation that produced none")
	}
}
