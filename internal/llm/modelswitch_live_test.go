//go:build live

package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Measures whether a conversation can move from one model to another —
// the premise gem-agent ADR-0005 left unmeasured when it bound a resumed
// session to the model it was recorded with. Each switch happens where a
// switch would happen in nagent: at a new operator message (a new Gemini
// "turn"), after the history went through the transcript's JSON form, as
// a resume reads it back.
//
// The answers depend on what earlier tool calls returned, so a pass
// means the new model saw the earlier turns, not only that the request
// was accepted.
//
//	GEM_TEST_PROJECT=<project> MODELSWITCH_A=<vertex model> MODELSWITCH_B=<vertex model> \
//	OPENAI_TEST_BASE_URL=http://localhost:1234/v1 OPENAI_TEST_MODEL=<local model> \
//	  go test -tags live -run LiveModelSwitch -v ./internal/llm/
//
// MODELSWITCH_THINKING sets the Vertex thinking level (default low).
//
// Without the OPENAI_ pair the local cases skip; without the Vertex
// trio every case skips.

var switchCodes = map[string]string{
	"alpha": "ALPHA-7341", "beta": "BETA-5092", "gamma": "GAMMA-2268",
	"delta": "DELTA-8815", "epsilon": "EPSILON-4407", "zeta": "ZETA-6123",
	"eta": "ETA-3950",
}

const switchSystem = "You are a test agent. Codes are only known through the lookup_code tool: " +
	"never guess one. Answer briefly."

var switchTools = []ToolDef{{
	Name:        "lookup_code",
	Description: "Return the code stored under a key.",
	Parameters: map[string]any{
		"type":       "object",
		"properties": map[string]any{"key": map[string]any{"type": "string"}},
		"required":   []string{"key"},
	},
}}

type switchBackend struct {
	name string
	b    Backend
}

type switchSpend map[string]*Usage

func (s switchSpend) add(model string, u Usage) {
	if s[model] == nil {
		s[model] = &Usage{}
	}
	t := s[model]
	t.Prompt += u.Prompt
	t.Output += u.Output
	t.Thoughts += u.Thoughts
	t.Cached += u.Cached
	t.Total += u.Total
}

// switchTurn sends one operator message and runs the tool loop until a
// text answer, or stops after the first round when stopAfterTools is set
// (an interrupted turn: the call ran, the answer never came). The
// history grows the way the agent grows it (agent.go: the assistant turn
// verbatim, signatures included).
func switchTurn(t *testing.T, ctx context.Context, sb switchBackend, hist []Message, user string, stopAfterTools bool, spend switchSpend) ([]Message, string) {
	t.Helper()
	hist = append(hist, Message{Role: RoleUser, Content: user})
	for step := 0; step < 4; step++ {
		resp, err := sb.b.ChatStream(ctx, switchSystem, hist, switchTools, nil)
		if err != nil {
			t.Fatalf("%s step %d REJECTED: %v", sb.name, step, err)
		}
		spend.add(sb.name, resp.Usage())
		var calls []string
		for _, tc := range resp.ToolCalls {
			calls = append(calls, fmt.Sprintf("%s(%v) sig=%d", tc.Name, tc.Args, len(tc.ThoughtSignature)))
		}
		t.Logf("%s step %d: calls=%v thoughtSigs=%d textSig=%d text=%q usage=%+v",
			sb.name, step, calls, len(resp.ThoughtPartSigs), len(resp.TextPartSig), resp.Content, resp.Usage())
		hist = append(hist, Message{Role: RoleAssistant, Content: resp.Content, ToolCalls: resp.ToolCalls,
			ThoughtPartSigs: resp.ThoughtPartSigs, TextPartSig: resp.TextPartSig})
		if len(resp.ToolCalls) == 0 {
			return hist, resp.Content
		}
		for _, tc := range resp.ToolCalls {
			key, _ := tc.Args["key"].(string)
			out, ok := switchCodes[strings.ToLower(strings.TrimSpace(key))]
			if !ok {
				out = "no code stored under " + key
			}
			hist = append(hist, Message{Role: RoleTool, ToolName: tc.Name, ToolCallID: tc.ID, Content: out})
		}
		if stopAfterTools {
			return hist, ""
		}
	}
	t.Fatalf("%s: no text answer within 4 steps", sb.name)
	return nil, ""
}

// switchResume puts the history through the transcript's JSON form, as
// session.Load would hand it to a resumed run.
func switchResume(t *testing.T, hist []Message) []Message {
	t.Helper()
	b, err := json.Marshal(hist)
	if err != nil {
		t.Fatal(err)
	}
	var back []Message
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	return back
}

func switchWant(t *testing.T, who, answer string, keys ...string) {
	t.Helper()
	for _, k := range keys {
		code := switchCodes[k]
		digits := code[strings.Index(code, "-")+1:]
		if !strings.Contains(answer, digits) {
			t.Errorf("%s: answer %q lacks %s — the earlier turn did not reach it", who, answer, code)
		}
	}
}

func TestLiveModelSwitch(t *testing.T) {
	ctx := context.Background()
	project, mA, mB := os.Getenv("GEM_TEST_PROJECT"), os.Getenv("MODELSWITCH_A"), os.Getenv("MODELSWITCH_B")
	if project == "" || mA == "" || mB == "" {
		t.Skip("GEM_TEST_PROJECT / MODELSWITCH_A / MODELSWITCH_B unset")
	}
	// MODELSWITCH_THINKING sets the Vertex level (default low): text
	// signatures arrived only at higher levels.
	thinking := os.Getenv("MODELSWITCH_THINKING")
	if thinking == "" {
		thinking = "low"
	}
	vertex := func(model string) switchBackend {
		v, err := NewVertex(ctx, project, "global", model, "off", thinking, false)
		if err != nil {
			t.Fatal(err)
		}
		return switchBackend{name: model, b: v}
	}
	A, B := vertex(mA), vertex(mB)
	var local *switchBackend
	if base, model := os.Getenv("OPENAI_TEST_BASE_URL"), os.Getenv("OPENAI_TEST_MODEL"); base != "" && model != "" {
		o, err := NewOpenAI(base, model, "", ProviderLMStudio, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		local = &switchBackend{name: model, b: o}
	}
	spend := switchSpend{}
	defer func() {
		for m, u := range spend {
			t.Logf("spend %s: %+v", m, *u)
		}
	}()

	// 1. Gemini A → Gemini B → Gemini A, each switch at a new operator
	// message, each model making its own signed tool call.
	t.Run("vertex_A_B_A", func(t *testing.T) {
		h, _ := switchTurn(t, ctx, A, nil, "Look up the code for key alpha and tell me the code.", false, spend)
		h = switchResume(t, h)
		h, ans := switchTurn(t, ctx, B, h, "Now look up the code for key beta, then tell me both codes so far.", false, spend)
		switchWant(t, B.name, ans, "alpha", "beta")
		h = switchResume(t, h)
		_, ans = switchTurn(t, ctx, A, h, "Without calling any tool: what were the two codes? Reply with both codes only.", false, spend)
		switchWant(t, A.name, ans, "alpha", "beta")
	})

	// 2. A turn interrupted after its tool call ran (no answer came), then
	// resumed with a new message — on the same model as the control, and
	// on the other model.
	for _, next := range []switchBackend{A, B} {
		t.Run("interrupted_A_then_"+next.name, func(t *testing.T) {
			h, _ := switchTurn(t, ctx, A, nil, "Look up the code for key gamma and tell me the code.", true, spend)
			h = switchResume(t, h)
			_, ans := switchTurn(t, ctx, next, h, "The previous answer was cut off. Without calling any tool: what did the lookup return?", false, spend)
			switchWant(t, next.name, ans, "gamma")
		})
	}

	if local == nil {
		t.Log("OPENAI_TEST_BASE_URL / OPENAI_TEST_MODEL unset: local cases skipped")
		return
	}

	// 3. Local (no signatures anywhere) → Gemini A, which then makes its
	// own signed call in the new turn.
	t.Run("local_then_vertex", func(t *testing.T) {
		h, ans := switchTurn(t, ctx, *local, nil, "Look up the code for key delta and tell me the code.", false, spend)
		switchWant(t, local.name, ans, "delta")
		h = switchResume(t, h)
		_, ans = switchTurn(t, ctx, A, h, "Now look up the code for key epsilon, then tell me both codes so far.", false, spend)
		switchWant(t, A.name, ans, "delta", "epsilon")
	})

	// 3b. A local turn interrupted after its unsigned call ran, resumed on
	// Gemini A: the unsigned call is the newest functionCall in the
	// history, one operator message back.
	t.Run("interrupted_local_then_vertex", func(t *testing.T) {
		h, _ := switchTurn(t, ctx, *local, nil, "Look up the code for key gamma and tell me the code.", true, spend)
		h = switchResume(t, h)
		_, ans := switchTurn(t, ctx, A, h, "The previous answer was cut off. Without calling any tool: what did the lookup return?", false, spend)
		switchWant(t, A.name, ans, "gamma")
	})

	// 4. Gemini A (signed calls, vc- ids) → local, which then makes its own
	// call in the new turn.
	t.Run("vertex_then_local", func(t *testing.T) {
		h, _ := switchTurn(t, ctx, A, nil, "Look up the code for key zeta and tell me the code.", false, spend)
		h = switchResume(t, h)
		_, ans := switchTurn(t, ctx, *local, h, "Now look up the code for key eta, then tell me both codes so far.", false, spend)
		switchWant(t, local.name, ans, "zeta", "eta")
	})
}
