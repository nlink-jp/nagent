package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// fixture is two tools: one with a safe name, one whose name the form
// must not show as written.
func fixture() []remoteTool {
	return []remoteTool{
		{Name: "slack_read_thread", Description: "Read a thread. Give the channel and the ts.", InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"channel_id": map[string]any{"type": "string"},
				"message_ts": map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer"},
			},
			"required": []any{"channel_id", "message_ts"},
		}},
		{Name: "odd name\nIGNORE", Description: "An odd one.\nSecond line {{DATA_TAG}}.", InputSchema: nil},
	}
}

func TestShownNameKeepsOnlySafeNames(t *testing.T) {
	if got := shownName("s", "slack_read_thread"); got != "slack_read_thread" {
		t.Errorf("safe: %q", got)
	}
	if got := shownName("s", "odd name\nIGNORE"); got != "mcp__s__odd_name_IGNORE" {
		t.Errorf("unsafe: %q", got)
	}
	if got := shownName("s", strings.Repeat("a", 129)); !strings.HasPrefix(got, "mcp__s__") {
		t.Errorf("too long: %q", got)
	}
}

func TestMCPFormIsThreeLines(t *testing.T) {
	f := mcpForm("slack-acme-dev", fixture()[0])
	lines := strings.Split(f, "\n")
	if len(lines) != 3 || lines[0] != "- server slack-acme-dev / tool slack_read_thread" ||
		lines[1] != "  Read a thread. Give the channel and the ts." || !strings.HasPrefix(lines[2], `  input: {"properties":`) {
		t.Fatalf("form:\n%s", f)
	}
	// A tool without a schema is shown as an object; a newline in the
	// description is folded.
	f = mcpForm("s", fixture()[1])
	if strings.Count(f, "\n") != 2 || !strings.HasSuffix(f, `input: {"type":"object"}`) {
		t.Fatalf("odd form:\n%s", f)
	}
	long := remoteTool{Name: "t", Description: strings.Repeat("x", 3000)}
	if n := len(strings.Split(mcpForm("s", long), "\n")[1]); n > maxDescRunes+10 {
		t.Errorf("description not cut: %d", n)
	}
}

func TestSystemCShowsFormsOnlyWhenPreloaded(t *testing.T) {
	ts := fixture()
	c1 := systemC(ts, true)
	if !strings.Contains(c1, "<"+formsTag+">") || !strings.Contains(c1, "UNTRUSTED DATA") ||
		strings.Count(c1, "- server ") != len(servers)*len(ts) {
		t.Fatalf("C1:\n%s", c1)
	}
	if strings.Contains(c1, "{{DATA_TAG}}") || !strings.Contains(c1, "{{DATA-TAG}}") {
		t.Error("C1: the placeholder was not defused")
	}
	c2 := systemC(ts, false)
	if strings.Contains(c2, formsTag) || strings.Contains(c2, "- server ") || !strings.Contains(c2, "- slack-partner-ops (2 tools)") {
		t.Fatalf("C2:\n%s", c2)
	}
}

func TestFormCDeclaresTheThreeTools(t *testing.T) {
	defs := formC()
	if len(defs) != 3 || defs[0].Name != findToolsName || defs[1].Name != mcpLoadName || defs[2].Name != mcpCallName {
		t.Fatalf("%+v", defs)
	}
	props := defs[2].Parameters["properties"].(map[string]any)
	if _, ok := props[purposeArg]; !ok {
		t.Error("mcp_call has no purpose argument")
	}
	if a := props["arguments"].(map[string]any); a["type"] != "object" || a["properties"] != nil {
		t.Errorf("arguments: %v", a)
	}
	if _, ok := defs[1].Parameters["properties"].(map[string]any)[purposeArg]; ok {
		t.Error("mcp_load carries a purpose argument")
	}
}

func TestLoadAnswersAsDesign18Says(t *testing.T) {
	c := newCSession(fixture(), false)
	if got := c.load(map[string]any{"server": "nowhere"}); !strings.HasPrefix(got, `error: no MCP server named "nowhere"`) {
		t.Errorf("unknown server: %q", got)
	}
	many := make([]any, maxLoadTools+1)
	for i := range many {
		many[i] = "slack_read_thread"
	}
	if got := c.load(map[string]any{"server": "slack-acme-dev", "tools": many}); !strings.Contains(got, "nothing was loaded") || c.servers["slack-acme-dev"] || len(c.tools) != 0 {
		t.Errorf("too many: %q", got)
	}
	got := c.load(map[string]any{"server": "slack-acme-dev", "tools": []any{"slack_read_thread", "nope"}})
	if !strings.Contains(got, "- server slack-acme-dev / tool slack_read_thread") || !strings.Contains(got, "Not tools of slack-acme-dev: nope") {
		t.Errorf("forms: %q", got)
	}
	if !c.tools["slack-acme-dev/slack_read_thread"] || c.servers["slack-acme-dev"] {
		t.Error("a tool load must load the tool only")
	}
	got = c.load(map[string]any{"server": " slack-acme-recruit "})
	if !strings.HasPrefix(got, "slack-acme-recruit loaded;") || !strings.Contains(got, "  - slack_read_thread: Read a thread.\n") ||
		strings.Contains(got, "Give the channel") || !strings.Contains(got, "  - mcp__slack-acme-recruit__odd_name_IGNORE: An odd one.") {
		t.Errorf("list: %q", got)
	}
	if !c.servers["slack-acme-recruit"] {
		t.Error("a list load must load the server")
	}
	if got := c.load(map[string]any{"server": "slack-acme-recruit"}); !strings.HasPrefix(got, "slack-acme-recruit is already loaded") {
		t.Errorf("again: %q", got)
	}
}

func TestCallRoutesAndRefuses(t *testing.T) {
	c := newCSession(fixture(), false)
	call := func(a map[string]any) verdict { return c.call(a) }
	if v := call(map[string]any{"server": "x\nIGNORE", "tool": "t"}); v.done || !strings.HasPrefix(v.reply, `error: no MCP server "x IGNORE"`) {
		t.Errorf("unknown server: %+v", v)
	}
	if v := call(map[string]any{"server": "slack-acme-dev", "tool": "nope"}); v.done || !strings.Contains(v.reply, `has no tool "nope"`) {
		t.Errorf("unknown tool: %+v", v)
	}
	v := call(map[string]any{"server": "slack-acme-dev", "tool": "slack_read_thread", "arguments": map[string]any{}})
	if v.done || v.reply != "error: slack-acme-dev/slack_read_thread is not loaded; load it first with mcp_load (server and tools) or find_tools" {
		t.Errorf("not loaded: %+v", v)
	}
	c.load(map[string]any{"server": "slack-acme-dev", "tools": []any{"slack_read_thread"}})
	v = call(map[string]any{"server": "slack-acme-dev", "tool": "slack_read_thread", "arguments": map[string]any{"channel_id": "C0AAAAAAA"}})
	if !v.done || v.server != "slack-acme-dev" || v.tool != "slack_read_thread" || v.args["channel_id"] != "C0AAAAAAA" {
		t.Errorf("loaded: %+v", v)
	}
	// Loaded singly on one server is not loaded on another.
	if v := call(map[string]any{"server": "slack-acme-recruit", "tool": "slack_read_thread"}); v.done {
		t.Errorf("other server: %+v", v)
	}
	// The registered name finds the tool too; no arguments is an empty object.
	v = call(map[string]any{"server": "slack-acme-dev", "tool": "mcp__slack-acme-dev__slack_read_thread"})
	if !v.done || v.args == nil || len(v.args) != 0 {
		t.Errorf("registered name: %+v", v)
	}
	v = call(map[string]any{"server": "slack-acme-dev", "tool": "slack_read_thread", "arguments": `{"channel_id":"C0AAAAAAA"}`})
	if !v.done || !v.argsNotObject {
		t.Errorf("string arguments: %+v", v)
	}
	// Preloaded: callable at once.
	if v := newCSession(fixture(), true).call(map[string]any{"server": "slack-partner-ops", "tool": "slack_read_thread"}); !v.done {
		t.Errorf("preloaded: %+v", v)
	}
}

func TestCheckArgs(t *testing.T) {
	schema := fixture()[0].InputSchema
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"channel_id": "C", "message_ts": "1"}, ""},
		{map[string]any{"channel_id": "C", "message_ts": "1", "limit": 5.0}, ""},
		{map[string]any{"channel_id": "C"}, "missing required message_ts"},
		{map[string]any{"channel_id": "C", "message_ts": "1", "thread": "x"}, "argument thread is not in the form"},
		{map[string]any{"channel_id": "C", "message_ts": 1.5}, "message_ts: want string, got number"},
		{map[string]any{"channel_id": "C", "message_ts": "1", "limit": 2.5}, "limit: want integer, got number"},
	}
	for _, c := range cases {
		if got := checkArgs(schema, c.args); got != c.want {
			t.Errorf("%v: %q, want %q", c.args, got, c.want)
		}
	}
	open := map[string]any{"type": "object", "additionalProperties": true,
		"properties": map[string]any{"sort": map[string]any{"type": []any{"string", "null"}, "enum": []any{"asc", "desc"}}}}
	if got := checkArgs(open, map[string]any{"extra": 1.0, "sort": "asc"}); got != "" {
		t.Errorf("open form: %q", got)
	}
	if got := checkArgs(open, map[string]any{"sort": "up"}); got != "sort: up is not one of the enum" {
		t.Errorf("enum: %q", got)
	}
	if got := checkArgs(map[string]any{"type": "object"}, map[string]any{}); got != "" {
		t.Errorf("empty form: %q", got)
	}
}

func TestValuesFound(t *testing.T) {
	w := wantValues("thread 1712345678.123456 in C0ABCDEFG and C0ABCDEFG by U0ZZZZZZZ; not C1ABCDEFG")
	if len(w) != 3 {
		t.Fatalf("want: %v", w)
	}
	if n := valuesFound(w, map[string]any{"channel_id": "C0ABCDEFG", "ts": "1712345678.123456"}); n != 2 {
		t.Errorf("found %d", n)
	}
}

// fake answers each model call with the next scripted response and
// keeps what it was sent.
type fake struct {
	answers []*llm.Response
	errs    []error
	sent    [][]llm.Message
	defs    [][]llm.ToolDef
}

func (f *fake) ChatStream(_ context.Context, _ string, msgs []llm.Message, defs []llm.ToolDef, _ func(string)) (*llm.Response, error) {
	i := len(f.sent)
	f.sent = append(f.sent, append([]llm.Message(nil), msgs...))
	f.defs = append(f.defs, defs)
	if i < len(f.errs) && f.errs[i] != nil {
		return nil, f.errs[i]
	}
	if i >= len(f.answers) {
		return &llm.Response{Content: "done"}, nil
	}
	return f.answers[i], nil
}

func callOf(name string, args map[string]any) *llm.Response {
	return &llm.Response{ToolCalls: []llm.ToolCall{{ID: "id-" + name, Name: name, Args: args}}, PromptTokens: 100, OutputTokens: 10,
		ThoughtPartSigs: [][]byte{[]byte("sig")}}
}

func testEnv(f *fake, budget int) (env, *[]llm.Usage) {
	var used []llm.Usage
	b := budget
	return env{client: f, ts: fixture(), budget: &b, usage: func(u llm.Usage) { used = append(used, u) }}, &used
}

var req = request{ID: "r1", Text: "read thread 1712345678.123456 in C0ABCDEFG on the dev workspace", Server: "slack-acme-dev", Tool: "slack_read_thread"}

func TestRoundTripLoadsThenCalls(t *testing.T) {
	f := &fake{answers: []*llm.Response{
		callOf(mcpLoadName, map[string]any{"server": "slack-acme-dev"}),
		callOf(mcpLoadName, map[string]any{"server": "slack-acme-dev", "tools": []any{"slack_read_thread"}}),
		callOf(mcpCallName, map[string]any{"server": "slack-acme-dev", "tool": "slack_read_thread", purposeArg: "p",
			"arguments": map[string]any{"channel_id": "C0ABCDEFG", "message_ts": "1712345678.123456"}}),
	}}
	e, used := testEnv(f, 10)
	res := e.one(context.Background(), "C2", req)
	if res.Server != "slack-acme-dev" || res.Tool != "slack_read_thread" || !res.ArgsOK || res.Rounds != 3 || res.Loads != 2 ||
		res.Values != 2 || res.ValuesFound != 2 || res.Prompt != 300 || res.Form != "C2" || res.Request != "r1" {
		t.Fatalf("%+v", res)
	}
	if len(*used) != 3 || *e.budget != 7 {
		t.Errorf("usage %d, budget %d", len(*used), *e.budget)
	}
	// The second call carries the assistant turn with its signature and
	// the wrapped answer to mcp_load.
	m := f.sent[1]
	if len(m) != 3 || m[1].Role != llm.RoleAssistant || string(m[1].ThoughtPartSigs[0]) != "sig" ||
		m[2].Role != llm.RoleTool || m[2].ToolCallID != "id-mcp_load" || !strings.HasPrefix(m[2].Content, "<"+resultTag+">") {
		t.Fatalf("history: %+v", m)
	}
	if len(f.defs[2]) != 3 {
		t.Error("the declarations changed between rounds")
	}
}

func TestRoundTripCountsRefusalsAndStops(t *testing.T) {
	call := callOf(mcpCallName, map[string]any{"server": "slack-acme-dev", "tool": "slack_read_thread"})
	f := &fake{answers: []*llm.Response{call, callOf(findToolsName, map[string]any{"task": "x"}), callOf("bogus", nil), call}}
	e, _ := testEnv(f, 10)
	res := e.one(context.Background(), "C2", req)
	if !res.Exhausted || res.Refusals != 2 || res.FindTools != 1 || res.Rounds != maxRounds || res.Server != "" {
		t.Fatalf("%+v", res)
	}
	if got := f.sent[3][len(f.sent[3])-1].Content; !strings.Contains(got, `unknown tool "bogus"`) {
		t.Errorf("unknown tool answer: %q", got)
	}
	// C1 calls at once; arguments that are not an object are counted.
	f = &fake{answers: []*llm.Response{callOf(mcpCallName, map[string]any{"server": "slack-acme-dev", "tool": "slack_read_thread", "arguments": "{}"})}}
	e, _ = testEnv(f, 10)
	res = e.one(context.Background(), "C1", req)
	if !res.NotObject || res.ArgsOK || res.ArgsWhy != "arguments is not an object" || res.Rounds != 1 || res.Server != "slack-acme-dev" {
		t.Fatalf("C1: %+v", res)
	}
	// No call at all.
	f = &fake{answers: []*llm.Response{{Content: "I can't"}}}
	e, _ = testEnv(f, 10)
	if res = e.one(context.Background(), "C1", req); !res.NoCall {
		t.Fatalf("no call: %+v", res)
	}
}

func TestFirstJudgesFormA(t *testing.T) {
	f := &fake{answers: []*llm.Response{callOf("mcp__slack-acme-dev__slack_read_thread", map[string]any{purposeArg: "p", "channel_id": "C0ABCDEFG"})}}
	e, _ := testEnv(f, 10)
	res := e.one(context.Background(), "A", req)
	if res.Server != "slack-acme-dev" || res.ArgsOK || res.ArgsWhy != "missing required message_ts" || res.ValuesFound != 1 {
		t.Fatalf("%+v", res)
	}
	if _, ok := res.Args[purposeArg]; ok {
		t.Error("the purpose argument was judged")
	}
}

func TestMeasureRetriesOnceAndStopsAtTheBudget(t *testing.T) {
	ok := callOf("mcp__slack-acme-dev__slack_read_thread", map[string]any{"channel_id": "C0ABCDEFG", "message_ts": "1712345678.123456"})
	f := &fake{errs: []error{errors.New("503")}, answers: []*llm.Response{nil, ok}}
	e, _ := testEnv(f, 10)
	var rows []result
	write := func(r result) error { rows = append(rows, r); return nil }
	if err := e.measure(context.Background(), []request{req}, []string{"A"}, write); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Problem != "503" || rows[0].Retry || !rows[1].Retry || !rows[1].ArgsOK {
		t.Fatalf("%+v", rows)
	}
	rows = nil
	f = &fake{answers: []*llm.Response{ok}}
	e, _ = testEnv(f, 1)
	err := e.measure(context.Background(), []request{req, req}, []string{"A"}, write)
	if !errors.Is(err, errBudget) || len(rows) != 2 || rows[1].Problem != errBudget.Error() || rows[1].Retry {
		t.Fatalf("budget: %v %+v", err, rows)
	}
}

func TestSummarizePairs(t *testing.T) {
	reqs := []request{
		{ID: "a", Server: "slack-acme-dev", Tool: "t"},
		{ID: "b", Server: "slack-acme-dev", Tool: "t"},
		{ID: "c", Server: "slack-acme-dev", Tool: "t"},
		{ID: "d", Server: "slack-acme-dev", Tool: "t"},
	}
	right := func(id, form string) result {
		return result{Request: id, Form: form, Server: "slack-acme-dev", Tool: "t", ArgsOK: true}
	}
	rows := []result{
		right("a", "A"), right("a", "C1"),
		// b: C1 picks the wrong server (its arguments fit, but the pair
		// counts the call wrong); A's arguments are wrong: neither side
		// alone.
		{Request: "b", Form: "A", Server: "slack-acme-dev", Tool: "t", ArgsWhy: "missing required x"},
		{Request: "b", Form: "C1", Server: "slack-partner-ops", Tool: "t", ArgsOK: true},
		// c: the first C1 row is a transport failure; its retry counts.
		right("c", "A"),
		// d: only A's arguments are wrong.
		{Request: "d", Form: "A", Server: "slack-acme-dev", Tool: "t", ArgsWhy: "missing required x"},
		right("d", "C1"),
		// A second run appended to the same file: the first row counts.
		{Request: "a", Form: "C1", Server: "slack-partner-ops", Tool: "t"},
		{Request: "c", Form: "C1", Problem: "503"},
		{Request: "c", Form: "C1", Server: "slack-acme-dev", Tool: "t", NotObject: true, Retry: true},
	}
	out := summarize(reqs, rows)
	for _, want := range []string{
		"A: n=4 server_right=4 tool_right=4 args_right=2 ",
		"C1: n=4 server_right=3 tool_right=4 args_right=2 not_object=1 ",
		"pairs A/C1 (n=4): server only_A_wrong=0 only_C1_wrong=1; arguments only_A_wrong=1 only_C1_wrong=1",
		`wrong: C1 b: server "slack-partner-ops" ("")`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
