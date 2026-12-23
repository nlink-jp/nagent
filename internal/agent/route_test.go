package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/policy"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/nagent/internal/telemetry"
	"github.com/nlink-jp/nagent/internal/tools"
)

// A stand-in for cmd's mcp_call and its Route (nagent design §18.7):
// mcp_call is a declared, approval-gated tool whose Run must never be
// reached, and Route resolves "srv"/"read" to mcp__srv__read.
const mcpCallTool = "mcp_call"

type routeFixture struct {
	got      map[string]map[string]any // tool -> the arguments it ran with
	hookSeen []string                  // "name args" the pre-tool hook saw
	gate     *approveAll
	log      *capturingLog
	mb       *mockBackend
}

func routeAgent(t *testing.T, responses []*llm.Response, extra ...func(*Options)) (*Agent, *routeFixture) {
	t.Helper()
	f := &routeFixture{got: map[string]map[string]any{}, gate: &approveAll{}, log: &capturingLog{},
		mb: &mockBackend{responses: responses}}
	_, reg := newAgent(t, f.mb, f.gate, 5)
	run := func(name string) func(context.Context, map[string]any) (string, error) {
		return func(_ context.Context, args map[string]any) (string, error) {
			f.got[name] = args
			return "ran " + name, nil
		}
	}
	for _, tl := range []*tools.Tool{
		{Name: mcpCallTool, Description: "d", Parameters: map[string]any{"type": "object"}, Mutating: true,
			Run: func(context.Context, map[string]any) (string, error) {
				f.got[mcpCallTool] = map[string]any{}
				return "", errUnrouted
			}},
		{Name: "mcp__srv__read", Description: "d", Parameters: map[string]any{"type": "object"}, Mutating: true, Run: run("mcp__srv__read"),
			MCP: &tools.MCPOrigin{Server: "srv", Remote: "read"}},
		// A tool whose server declares nagent_purpose itself.
		{Name: "mcp__srv__own", Description: "d", Mutating: true, Run: run("mcp__srv__own"),
			Parameters: map[string]any{"type": "object", "properties": map[string]any{PurposeArg: map[string]any{"type": "string"}}},
			MCP:        &tools.MCPOrigin{Server: "srv", Remote: "own"}},
	} {
		if err := reg.Register(tl); err != nil {
			t.Fatal(err)
		}
	}
	opts := Options{Backend: f.mb, Registry: reg, Gate: f.gate, System: "s", MaxTurns: 5, Log: f.log,
		Declare: func(name string) bool { return !strings.HasPrefix(name, "mcp__") },
		Route:   testRoute,
		PreToolHook: func(_ context.Context, name string, args map[string]any) (bool, string) {
			f.hookSeen = append(f.hookSeen, name)
			if _, ok := args[PurposeArg]; ok {
				f.hookSeen = append(f.hookSeen, "purpose leaked to the hook")
			}
			return false, ""
		}}
	for _, e := range extra {
		e(&opts)
	}
	return New(opts), f
}

var errUnrouted = &tools.RemoteError{Text: "mcp_call ran without routing"}

func testRoute(tc llm.ToolCall) (llm.ToolCall, *Unresolved) {
	if tc.Name != mcpCallTool || tc.ArgsError != "" {
		return tc, nil
	}
	server, _ := tc.Args["server"].(string)
	tool, _ := tc.Args["tool"].(string)
	if server != "srv" {
		return tc, &Unresolved{Server: server, Tool: tool, Reason: "no_server", Text: "error: no MCP server " + server}
	}
	args := map[string]any{}
	switch a := tc.Args["arguments"].(type) {
	case nil:
	case map[string]any:
		for k, v := range a {
			args[k] = v
		}
	default:
		return tc, &Unresolved{Server: server, Tool: tool, Reason: "arguments_not_object", Text: "error: arguments must be an object"}
	}
	return llm.ToolCall{Name: "mcp__srv__" + tool, Args: args, ID: "route-must-not-set-this"}, nil
}

func routedCall(id, tool string, args map[string]any, purpose string) llm.ToolCall {
	a := map[string]any{"server": "srv", "tool": tool}
	if args != nil {
		a["arguments"] = args
	}
	if purpose != "" {
		a[PurposeArg] = purpose
	}
	return llm.ToolCall{ID: id, Name: mcpCallTool, Args: a}
}

func lastTool(m []llm.Message) llm.Message {
	return m[len(m)-1]
}

// A routed call runs the real tool with the arguments as written, its
// purpose on the approval prompt and nowhere else; the history keeps
// mcp_call; the answer is under mcp_call with routed_to (design §18.7).
func TestRoutedCallRunsTheRealTool(t *testing.T) {
	sink, rec := telemetry.NewRecording()
	call := routedCall("c1", "read", map[string]any{"channel": "C1", PurposeArg: "smuggled"}, "reading the channel")
	a, f := routeAgent(t, []*llm.Response{{ToolCalls: []llm.ToolCall{call}}, {Content: "done"}},
		func(o *Options) { o.Telemetry = sink })
	var shown []llm.ToolCall
	a.onToolCall = func(tc llm.ToolCall) { shown = append(shown, tc) }
	if _, err := a.Run(context.Background(), "go", nil); err != nil {
		t.Fatal(err)
	}
	if _, ran := f.got[mcpCallTool]; ran {
		t.Fatal("mcp_call's own Run was reached")
	}
	got := f.got["mcp__srv__read"]
	if got == nil || got["channel"] != "C1" || len(got) != 1 {
		t.Fatalf("the server received %v", got)
	}
	if len(f.gate.asked) != 1 || !strings.HasPrefix(f.gate.asked[0], "mcp__srv__read: ") || f.gate.purposes[0] != "reading the channel" {
		t.Errorf("approval asked %v with purposes %v", f.gate.asked, f.gate.purposes)
	}
	if len(f.hookSeen) != 1 || f.hookSeen[0] != "mcp__srv__read" {
		t.Errorf("the hook saw %v", f.hookSeen)
	}
	if len(shown) != 1 || shown[0].Name != "mcp__srv__read" || shown[0].Via != mcpCallTool || shown[0].ID != "c1" {
		t.Errorf("displayed %+v", shown)
	}
	sent := f.mb.calls[1]
	asst := sent[len(sent)-2]
	if asst.Role != llm.RoleAssistant || asst.ToolCalls[0].Name != mcpCallTool || asst.ToolCalls[0].Args["server"] != "srv" {
		t.Errorf("the history's call was rewritten: %+v", asst.ToolCalls)
	}
	ans := lastTool(sent)
	if ans.ToolName != mcpCallTool || ans.RoutedTo != "mcp__srv__read" || ans.ToolCallID != "c1" || !strings.Contains(ans.Content, "ran mcp__srv__read") {
		t.Errorf("answer = %+v", ans)
	}
	// The call as the model made it is untouched in memory too.
	if call.Args[PurposeArg] != "reading the channel" || call.Args["arguments"].(map[string]any)[PurposeArg] != "smuggled" {
		t.Errorf("the model's call was modified: %v", call.Args)
	}
	var via []string
	for _, ev := range rec.Events() {
		if ev.Name == "tool.call" {
			via = append(via, ev.Attrs["tool"]+"/"+ev.Attrs["via_mcp_call"])
		}
	}
	if len(via) != 1 || via[0] != "mcp__srv__read/true" {
		t.Errorf("tool.call events = %v", via)
	}
}

// No purpose on mcp_call: a nagent_purpose inside arguments is not
// taken as one, and does not reach the server. A server that declares
// the name itself gets it as written.
func TestRoutedPurposeHandling(t *testing.T) {
	a, f := routeAgent(t, []*llm.Response{{ToolCalls: []llm.ToolCall{
		routedCall("c1", "read", map[string]any{PurposeArg: "inside"}, ""),
		routedCall("c2", "own", map[string]any{PurposeArg: "the server's own"}, "nagent's"),
	}}, {Content: "done"}})
	if _, err := a.Run(context.Background(), "go", nil); err != nil {
		t.Fatal(err)
	}
	if got := f.got["mcp__srv__read"]; got == nil || len(got) != 0 {
		t.Errorf("read received %v", got)
	}
	if got := f.got["mcp__srv__own"]; got == nil || got[PurposeArg] != "the server's own" {
		t.Errorf("own received %v", got)
	}
	if f.gate.purposes[0] != "" {
		t.Errorf("a purpose written inside arguments was shown: %q", f.gate.purposes[0])
	}
}

// An unresolved call runs nothing and consults nothing: no hook, no
// approval; it is answered with Route's text and recorded (§18.8).
func TestUnresolvedCallIsAnsweredInTheLoop(t *testing.T) {
	sink, rec := telemetry.NewRecording()
	a, f := routeAgent(t, []*llm.Response{{ToolCalls: []llm.ToolCall{
		{ID: "c1", Name: mcpCallTool, Args: map[string]any{"server": "nowhere", "tool": "read"}},
		{ID: "c2", Name: mcpCallTool, Args: map[string]any{"server": "srv", "tool": "read", "arguments": "{}"}},
	}}, {Content: "done"}}, func(o *Options) { o.Telemetry = sink })
	var shown []string
	calls := &fakeCalls{}
	a.calls = calls
	a.onToolCall = func(tc llm.ToolCall) { shown = append(shown, tc.Name) }
	if _, err := a.Run(context.Background(), "go", nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls.log, ","); got != "start mcp_call,end error,start mcp_call,end error" {
		t.Errorf("the log of calls: %q", got)
	}
	if len(f.got) != 0 || len(f.gate.asked) != 0 || len(f.hookSeen) != 0 {
		t.Errorf("ran %v, asked %v, hook %v", f.got, f.gate.asked, f.hookSeen)
	}
	if len(shown) != 2 || shown[0] != mcpCallTool {
		t.Errorf("displayed %v", shown)
	}
	sent := f.mb.calls[1]
	if got := sent[len(sent)-2]; got.ToolName != mcpCallTool || got.RoutedTo != "" || !strings.Contains(got.Content, "error: no MCP server nowhere") {
		t.Errorf("first answer = %+v", got)
	}
	if got := lastTool(sent); !strings.Contains(got.Content, "error: arguments must be an object") {
		t.Errorf("second answer = %+v", got)
	}
	var reasons []string
	for i, k := range f.log.kinds {
		if k == "mcp_call_unresolved" {
			d := f.log.data[i].(map[string]any)
			reasons = append(reasons, d["server"].(string)+"/"+d["reason"].(string))
		}
		if k == "gate_decision" || k == "auto_decision" {
			t.Errorf("an unresolved call reached approval: %s", k)
		}
	}
	if strings.Join(reasons, ",") != "nowhere/no_server,srv/arguments_not_object" {
		t.Errorf("records = %v", reasons)
	}
	n := 0
	for _, ev := range rec.Events() {
		if ev.Name == "tool.call" {
			n++
			if ev.Attrs["tool"] != mcpCallTool || ev.Attrs["outcome"] != "error" || ev.Attrs["via_mcp_call"] != "" {
				t.Errorf("tool.call = %v", ev.Attrs)
			}
		}
	}
	if n != 2 {
		t.Errorf("tool.call events = %d", n)
	}
}

// Three identical unresolved calls in a row are stopped by loop
// detection, as any repeated call is.
func TestUnresolvedCallsMeetLoopDetection(t *testing.T) {
	bad := &llm.Response{ToolCalls: []llm.ToolCall{{ID: "c", Name: mcpCallTool, Args: map[string]any{"server": "nowhere", "tool": "x"}}}}
	b := &rlBackend{responses: []*llm.Response{bad, bad, bad, bad, {Content: "done"}}, verdict: progressingVerdict}
	reg, err := tools.New(t.TempDir(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(&tools.Tool{Name: mcpCallTool, Description: "d", Parameters: map[string]any{"type": "object"}, Mutating: true,
		Run: func(context.Context, map[string]any) (string, error) { t.Error("mcp_call ran"); return "", nil }}); err != nil {
		t.Fatal(err)
	}
	log := &capturingLog{}
	a := New(Options{Backend: b, Registry: reg, Gate: &recordingGate{}, System: "s", MaxTurns: 20, Log: log,
		RoundReview: true, Route: testRoute,
		OnRoundLimit: func(context.Context, RoundLimitInfo) bool { return false }})
	_, err = a.Run(context.Background(), "go", nil)
	if err == nil || !strings.Contains(err.Error(), "loop guard") {
		t.Fatalf("err = %v", err)
	}
	skipped := 0
	for _, k := range log.kinds {
		if k == "tool_skipped" {
			skipped++
		}
	}
	if skipped != 1 {
		t.Errorf("tool_skipped = %d; kinds %v", skipped, log.kinds)
	}
}

// A routed call that is not callable is refused under the real name
// with the predicate's text.
func TestRoutedCallMeetsCallable(t *testing.T) {
	a, f := routeAgent(t, []*llm.Response{{ToolCalls: []llm.ToolCall{routedCall("c1", "read", nil, "p")}}, {Content: "done"}},
		func(o *Options) {
			o.Callable = func(name string) (bool, string) {
				return name != "mcp__srv__read", "error: srv/read is not loaded"
			}
		})
	if _, err := a.Run(context.Background(), "go", nil); err != nil {
		t.Fatal(err)
	}
	if len(f.got) != 0 || len(f.gate.asked) != 0 {
		t.Errorf("ran %v asked %v", f.got, f.gate.asked)
	}
	ans := lastTool(f.mb.calls[1])
	if ans.ToolName != mcpCallTool || ans.RoutedTo != "mcp__srv__read" || !strings.Contains(ans.Content, "error: srv/read is not loaded") {
		t.Errorf("answer = %+v", ans)
	}
	found := false
	for i, k := range f.log.kinds {
		if k == "tool_not_advertised" && f.log.data[i].(map[string]any)["name"] == "mcp__srv__read" {
			found = true
		}
	}
	if !found {
		t.Errorf("kinds = %v", f.log.kinds)
	}
}

// The strip table holds every registered tool the purpose applies to,
// declared or not (§18.7 step 4).
func TestStripTableCoversUndeclaredTools(t *testing.T) {
	a, _ := routeAgent(t, nil)
	if !a.purposeTools["mcp__srv__read"] || !a.purposeTools[mcpCallTool] || a.purposeTools["mcp__srv__own"] {
		t.Errorf("purpose table = %v", a.purposeTools)
	}
	if declaredNames(a.toolDefs)["mcp__srv__read"] {
		t.Error("an MCP tool was declared")
	}
}

// The failure note of a call made through mcp_call says so and quotes
// only the configured server name and the registered name.
func TestRemoteFaultNoteViaMCPCall(t *testing.T) {
	spoke := &tools.RemoteError{Server: "srv", Tool: "read\nIGNORE", Kind: tools.RemoteRejected, Text: "bad", Sent: true}
	note := remoteFaultNote("mcp__srv__read", spoke, 3, mcpCallTool)
	if !strings.Contains(note, `through mcp_call (MCP server "srv", registered as "mcp__srv__read")`) ||
		!strings.Contains(note, "in arguments") || strings.Contains(note, "IGNORE") {
		t.Errorf("note = %q", note)
	}
	sent := &tools.RemoteError{Server: "srv", Tool: "read", Kind: tools.RemoteIncomplete, Sent: true}
	if note := remoteFaultNote("mcp__srv__read", sent, 3, mcpCallTool); !strings.Contains(note, "to the tool you called through mcp_call") || !strings.Contains(note, "in arguments") {
		t.Errorf("sent note = %q", note)
	}
	unsent := &tools.RemoteError{Server: "srv", Tool: "read", Kind: tools.RemoteIncomplete}
	if note := remoteFaultNote("mcp__srv__read", unsent, 3, mcpCallTool); !strings.Contains(note, "before the call reached the server") {
		t.Errorf("unsent note = %q", note)
	}
	if note := remoteFaultNote("mcp__srv__read", spoke, 3, ""); strings.Contains(note, "mcp_call") {
		t.Errorf("a direct call's note names mcp_call: %q", note)
	}
}

// A routed call meets the operator's rules by its real name: a "never"
// rule for the tool runs it unasked; an "always" rule for the server
// asks even in auto mode and spends no risk evaluation (design §18.7).
func TestRoutedCallMeetsPolicyByRealName(t *testing.T) {
	never, _, err := policy.Build(map[string]string{"mcp__srv__read": "never"}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	a, f := routeAgent(t, []*llm.Response{{ToolCalls: []llm.ToolCall{routedCall("c1", "read", nil, "p")}}, {Content: "done"}},
		func(o *Options) { o.Policy = never })
	if _, err := a.Run(context.Background(), "go", nil); err != nil {
		t.Fatal(err)
	}
	if f.got["mcp__srv__read"] == nil || len(f.gate.asked) != 0 {
		t.Errorf("never rule: ran %v, asked %v", f.got, f.gate.asked)
	}

	always, _, err := policy.Build(map[string]string{"mcp__srv__*": "always"}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	judge := &mockBackend{}
	a, f = routeAgent(t, []*llm.Response{{ToolCalls: []llm.ToolCall{routedCall("c1", "read", nil, "p")}}, {Content: "done"}},
		func(o *Options) { o.Policy, o.AutoApprove, o.RiskBackend = always, true, judge })
	if _, err := a.Run(context.Background(), "go", nil); err != nil {
		t.Fatal(err)
	}
	if len(f.gate.asked) != 1 || !strings.HasPrefix(f.gate.asked[0], "mcp__srv__read: ") || len(judge.calls) != 0 {
		t.Errorf("always rule: asked %v, risk calls %d", f.gate.asked, len(judge.calls))
	}
}

// In auto mode the risk evaluator judges the real tool; an unresolved
// call reaches no evaluator and no gate (design §18.7, §18.8).
func TestRoutedCallIsRiskEvaluatedAsTheRealTool(t *testing.T) {
	v := `{"approve": true, "confidence": 0.95, "reason": "benign"}`
	judge := &mockBackend{responses: []*llm.Response{{Content: v}, {Content: v}}}
	a, f := routeAgent(t, []*llm.Response{{ToolCalls: []llm.ToolCall{
		routedCall("c1", "read", map[string]any{"channel": "C1"}, "reading"),
		{ID: "c2", Name: mcpCallTool, Args: map[string]any{"server": "nowhere", "tool": "read"}},
	}}, {Content: "done"}}, func(o *Options) { o.AutoApprove, o.RiskBackend = true, judge })
	if _, err := a.Run(context.Background(), "go", nil); err != nil {
		t.Fatal(err)
	}
	if f.got["mcp__srv__read"] == nil {
		t.Fatalf("the routed call did not run: %v", f.got)
	}
	// The evaluator may judge one call in more than one round (the
	// baseline round, then with the operator's instruction); every round
	// is of the real tool, and none of the unresolved call.
	if len(judge.calls) == 0 {
		t.Fatal("the routed call was not risk-evaluated")
	}
	for i, c := range judge.calls {
		input := c[len(c)-1].Content
		if !strings.Contains(input, "tool: mcp__srv__read\n") || strings.Contains(input, "nowhere") ||
			strings.Contains(input, "tool: "+mcpCallTool) || strings.Contains(input, PurposeArg) {
			t.Errorf("risk round %d judged the wrong call or saw the purpose argument:\n%s", i, input)
		}
	}
	decisions := 0
	for i, k := range f.log.kinds {
		if k == "auto_decision" {
			decisions++
			if d, ok := f.log.data[i].(map[string]any); ok && d["tool"] != nil && d["tool"] != "mcp__srv__read" {
				t.Errorf("auto_decision under %v", d["tool"])
			}
		}
	}
	if decisions != 1 || len(f.gate.asked) != 0 {
		t.Errorf("auto decisions %d, asked %v", decisions, f.gate.asked)
	}
}

// The read-only ceiling treats a routed MCP call as the tool called by
// its own name: it does not bound another server's effects
// (gem-agent ADR-0077), so both go to approval alike (design §18.7).
func TestRoutedCallMeetsTheCeilingAsTheDirectCall(t *testing.T) {
	ceiling := func(o *Options) { o.Ceiling = sandbox.Ceiling{ReadOnly: true} }
	routed, rf := routeAgent(t, []*llm.Response{{ToolCalls: []llm.ToolCall{routedCall("c1", "read", nil, "p")}}, {Content: "done"}}, ceiling)
	direct, df := routeAgent(t, []*llm.Response{{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "mcp__srv__read", Args: map[string]any{PurposeArg: "p"}}}}, {Content: "done"}}, ceiling)
	for _, a := range []*Agent{routed, direct} {
		if _, err := a.Run(context.Background(), "go", nil); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(rf.gate.asked, "|") != strings.Join(df.gate.asked, "|") || len(rf.gate.asked) != 1 ||
		(rf.got["mcp__srv__read"] == nil) != (df.got["mcp__srv__read"] == nil) {
		t.Errorf("routed asked %v ran %v; direct asked %v ran %v", rf.gate.asked, rf.got, df.gate.asked, df.got)
	}
}
