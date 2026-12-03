package agent

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/tools"
)

// The tests in this file come from lagent internal/agent/argserror_test.go
// at 30686f6 (the fixes d0660e7, 20d4bae, fc8d528 and f27c61f after the
// pinned 8c9ad65; design §3.2, docs/en/work/upstream-fixes.md). The two
// refusal tests of that file are refused_test.go's, from gem-agent.

// TestArgsErrorIsReturnedNotRun pins the contract llm.ToolCall.ArgsError
// states: a call whose arguments were not a JSON object reaches neither
// the pre-tool hook, the approval gate nor the tool; the model reads the
// reason as the call's result, and the transcript records both the
// refusal and that result.
func TestArgsErrorIsReturnedNotRun(t *testing.T) {
	const reason = "arguments are not a JSON object: unexpected end of JSON input"
	mb := &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "write_file", ArgsError: reason}}},
		{Content: "ok"},
	}}
	reg, err := tools.New(t.TempDir(),
		func(ctx context.Context, command string) *exec.Cmd {
			return exec.CommandContext(ctx, "/bin/bash", "-c", command)
		}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	gate := &approveAll{}
	hookCalls := 0
	log := &capturingLog{}
	a := New(Options{
		Backend: mb, Registry: reg, Gate: gate, Log: log,
		System: "test system", MaxTurns: 5,
		PreToolHook: func(ctx context.Context, name string, args map[string]any) (bool, string) {
			hookCalls++
			return false, ""
		},
	})
	if _, err := a.Run(context.Background(), "write it", nil); err != nil {
		t.Fatal(err)
	}

	if len(gate.asked) != 0 {
		t.Errorf("the gate was asked about a call with unparsed arguments: %v", gate.asked)
	}
	if hookCalls != 0 {
		t.Errorf("the pre-tool hook ran %d times for a call with unparsed arguments", hookCalls)
	}
	entries, err := os.ReadDir(reg.ProjectDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the tool ran: project holds %v", entries)
	}

	if len(mb.calls) < 2 {
		t.Fatalf("the model was not asked again after the refused call")
	}
	toolMsg := mb.calls[1][len(mb.calls[1])-1]
	if toolMsg.Role != llm.RoleTool || toolMsg.ToolCallID != "c1" || !strings.Contains(toolMsg.Content, reason) {
		t.Errorf("the reason did not reach the model as the call's result: %+v", toolMsg)
	}
	if toolMsg.Denial {
		t.Error("a malformed call is not a gate denial; it must ship wrapped like any result")
	}

	var refused, recorded bool
	for i, k := range log.kinds {
		switch k {
		case "tool_args_invalid":
			d, _ := log.data[i].(map[string]any)
			refused = d["name"] == "write_file" && d["reason"] == reason
		case session.KindMessage:
			if m, ok := log.data[i].(llm.Message); ok && m.Role == llm.RoleTool && strings.Contains(m.Content, reason) {
				recorded = true
			}
		}
	}
	if !refused {
		t.Errorf("no tool_args_invalid record: %v", log.kinds)
	}
	if !recorded {
		t.Errorf("the refusal is not in the transcript as the call's result: %v", log.kinds)
	}
}

// The operator is told the call shown was not run, and a call the
// output limit cut is routed to a shorter call rather than the same one.
func TestArgsErrorNoticeAndCutRoute(t *testing.T) {
	const reason = "arguments are not a JSON object: unexpected end of JSON input"
	for _, cut := range []bool{false, true} {
		finish := "tool_calls"
		if cut {
			finish = "length"
		}
		mb := &mockBackend{responses: []*llm.Response{
			{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "write_file", ArgsError: reason}}, FinishReason: finish},
			{Content: "ok"},
		}}
		var notices []string
		reg, err := tools.New(t.TempDir(),
			func(ctx context.Context, command string) *exec.Cmd {
				return exec.CommandContext(ctx, "/bin/bash", "-c", command)
			}, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		a := New(Options{
			Backend: mb, Registry: reg, Gate: &approveAll{},
			System: "s", MaxTurns: 5,
			OnNotice: func(msg string) { notices = append(notices, msg) },
		})
		if _, err := a.Run(context.Background(), "write it", nil); err != nil {
			t.Fatal(err)
		}
		told := 0
		for _, n := range notices {
			if strings.Contains(n, "write_file was not run") {
				told++
			}
		}
		if told != 1 {
			t.Errorf("cut=%v: the operator was told %d times that the call was not run, want once: %v", cut, told, notices)
		}
		got := mb.calls[1][len(mb.calls[1])-1].Content
		wantCut := strings.Contains(got, "length limit") && strings.Contains(got, "Do not drop content")
		if wantCut != cut {
			t.Errorf("cut=%v: result %q", cut, got)
		}
		if !strings.Contains(got, reason) {
			t.Errorf("cut=%v: the parse reason was dropped: %q", cut, got)
		}
	}
}

// Only the last call of a cut response can have been cut: an earlier
// one with bad JSON keeps the plain route.
func TestArgsCutRouteIsForTheLastCallOnly(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{
			{ID: "c1", Name: "write_file", ArgsError: "arguments are not a JSON object: invalid character"},
			{ID: "c2", Name: "write_file", ArgsError: "arguments are not a JSON object: unexpected end of JSON input"},
		}, FinishReason: "length"},
		{Content: "ok"},
	}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	if _, err := a.Run(context.Background(), "write", nil); err != nil {
		t.Fatal(err)
	}
	msgs := mb.calls[1]
	first, last := msgs[len(msgs)-2].Content, msgs[len(msgs)-1].Content
	if strings.Contains(first, "length limit") || !strings.Contains(first, "one JSON object") {
		t.Errorf("the first call was given the cut route: %q", first)
	}
	if !strings.Contains(last, "length limit") {
		t.Errorf("the last call was not given the cut route: %q", last)
	}
}

// The route after unparsed arguments fits the tool and the cut: a cut
// edit_file is never told to write_file (that replaces the whole file),
// and a call cut before its arguments began is told to spend less text
// before it, not to split itself.
func TestArgsRouteFitsTheToolAndTheCut(t *testing.T) {
	cut := argsCutPrefix + "arguments are not a JSON object: unexpected end of JSON input"
	for _, c := range []struct{ name, reason, want, not string }{
		{"write_file", "arguments are not a JSON object: invalid character", "one JSON object", "length"},
		{"write_file", cut, "write the first part with write_file", "smaller edit_file"},
		{"edit_file", cut, "several smaller edit_file calls", "write_file"},
		{"mcp__x__y", cut, "split the work into smaller calls", "write_file"},
		{"list_files", argsCutPrefix + llm.ArgsNotBegun, "less text before it", "split"},
	} {
		got := argsRoute(c.name, c.reason)
		if !strings.Contains(got, c.want) || strings.Contains(got, c.not) {
			t.Errorf("%s / %q: route %q, want %q and not %q", c.name, c.reason, got, c.want, c.not)
		}
	}
}

// The transcript record keeps the client's parse error and the cut as a
// field, never the sentence addressed to the model.
func TestArgsRecordKeepsTheReasonFactual(t *testing.T) {
	const reason = "arguments are not a JSON object: unexpected end of JSON input"
	mb := &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "write_file", ArgsError: reason}}, FinishReason: "length"},
		{Content: "ok"},
	}}
	a, _ := newAgent(t, mb, &approveAll{}, 5)
	log := &capturingLog{}
	a.log = log
	if _, err := a.Run(context.Background(), "write", nil); err != nil {
		t.Fatal(err)
	}
	for i, k := range log.kinds {
		if k == "tool_args_invalid" {
			d := log.data[i].(map[string]any)
			if d["reason"] != reason || d["cut"] != true {
				t.Errorf("record = %v, want the bare reason and cut=true", d)
			}
			return
		}
	}
	t.Errorf("no tool_args_invalid record: %v", log.kinds)
}

// An unparsed call is a runtime refusal before Run, like the others in
// refused_test.go: it leaves a remote tool's fault streak alone.
func TestArgsErrorIsNotRan(t *testing.T) {
	a, _ := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	tc := llm.ToolCall{ID: "a", Name: "write_file", ArgsError: "arguments are not a JSON object: x"}
	a.mcpFaults = map[string]*mcpFault{tc.Name: {text: "server down", count: 2}}
	_, denied, ran, remote := a.execCall(context.Background(), tc)
	if ran || denied || remote != nil {
		t.Errorf("ran=%v denied=%v remote=%v, want a refusal that did not run", ran, denied, remote)
	}
	a.remoteFault(tc.Name, "", remote, ran, 1)
	if f := a.mcpFaults[tc.Name]; f == nil || f.count != 2 {
		t.Errorf("the refusal cleared the fault streak: %+v", f)
	}
}
