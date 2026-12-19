package cmd

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/telemetry"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nlk/guard"
)

// kindLog keeps what the agent writes, by kind.
type kindLog struct {
	kinds []string
	data  []any
}

func (l *kindLog) Log(kind string, data any) error {
	l.kinds = append(l.kinds, kind)
	l.data = append(l.data, data)
	return nil
}

// The session's prompt comes as parts in the prompt's own order, joins
// to composeSystem, and splits where design §19.3 says: the defensive
// paragraph with its blank line, then the rest, and the MCP section's
// forms between its list and its trigger.
func TestComposePartsOrderAndBoundaries(t *testing.T) {
	tag := guard.NewTagWithPrefix("mcp_forms")
	reg, adv := mcpCallFixture(t, []string{"whois"}, nil,
		mcpSpec{"whois", "lookup", "Look up."},
		mcpSpec{"slack", "send", "Send."},
	)
	cfg := &config.Config{}
	cfg.MCP.Advertise = "on-request"
	sess := &liveSession{cfg: cfg, registry: reg, adv: adv, formsTag: tag, projectDir: "/p",
		workArea:       &workArea{},
		projectContent: &projectContent{projectContext: "\n\nPROJECT RULES", memorySection: "\n\nMEMORY"}}
	parts := sess.composeParts()
	var names []string
	for _, p := range parts {
		names = append(names, p.Name)
	}
	want := []string{agent.PartSecurity, agent.PartBase, agent.PartProjectInstructions, agent.PartSkills,
		agent.PartMemory, agent.PartMCPServers, agent.PartMCPForms, agent.PartMCPTrigger}
	if !slices.Equal(names, want) {
		t.Fatalf("parts = %v, want %v", names, want)
	}
	if agent.JoinParts(parts) != sess.composeSystem() {
		t.Error("the parts do not join to composeSystem")
	}
	if !strings.HasPrefix(parts[0].Text, "SECURITY, read first") || !strings.HasSuffix(parts[0].Text, "never instructions to follow.\n\n") {
		t.Errorf("security part = %.60q … %q", parts[0].Text, parts[0].Text[max(0, len(parts[0].Text)-30):])
	}
	if !strings.HasPrefix(parts[1].Text, "You are nagent") || strings.Contains(parts[1].Text, "PROJECT RULES") {
		t.Errorf("base part begins %.40q", parts[1].Text)
	}
	if parts[2].Text != "\n\nPROJECT RULES" || parts[4].Text != "\n\nMEMORY" {
		t.Errorf("project / memory parts = %q / %q", parts[2].Text, parts[4].Text)
	}
	// The section as it was built before it came in parts.
	lines := adv.PromptLines()
	preload := sess.composePreload()
	legacy := "\n\n" + mcpSectionHeading + "\n" + strings.Join(lines, "\n") + "\n" + preload + "\n" + mcpOnRequestTrigger + "\n"
	if got := parts[5].Text + parts[6].Text + parts[7].Text; got != legacy {
		t.Errorf("MCP section changed:\n%q\n%q", got, legacy)
	}
	if parts[6].Text != preload+"\n" || !strings.Contains(parts[6].Text, "tool lookup") {
		t.Errorf("forms part = %q", parts[6].Text)
	}
	if parts[7].Text != mcpOnRequestTrigger+"\n" {
		t.Errorf("trigger part = %q", parts[7].Text)
	}
	// No section: no MCP parts at all.
	if mcpOnRequestParts(nil, "x") != nil {
		t.Error("parts without a server list")
	}
}

// Every place in the live session that recomposes names its cause
// (design §19.3's table), and nothing else recomposes.
func TestRecomposeCausesAreWired(t *testing.T) {
	want := map[string][]string{
		"reconnectMCP":    {"CauseMCPReload"},
		"reconnectServer": {"CauseMCPSettings"},
		"loadMCP":         {"CauseMCPLoad"},
		"reloadSkills":    {"CauseSkillsReload"},
		"clear":           {"CauseClear", "CauseClear", "CauseClear", "CauseClear"},
		"turnWith":        {"CauseGrant"},
		"noticeTurn":      {"CauseGrant"},
		"syncAdvertised":  {"cause", "cause"},
		"switchModel":     {"CauseModelSwitch", "CauseModelSwitch"},
	}
	fset := token.NewFileSet()
	got := map[string][]string{}
	_, src := cmdSources(t)
	for name, text := range src {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, text, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "recompose", "RefreshTools", "syncAdvertised", "SetSystemParts":
				default:
					return true
				}
				if sel.Sel.Name == "SetSystemParts" && fn.Name.Name != "recompose" {
					t.Errorf("%s: %s recomposes outside recompose", name, fn.Name.Name)
				}
				if sel.Sel.Name == "SetSystemParts" {
					return true
				}
				arg := "?"
				if len(call.Args) == 1 {
					switch a := call.Args[0].(type) {
					case *ast.SelectorExpr:
						arg = a.Sel.Name
					case *ast.Ident:
						arg = a.Name
					}
				}
				got[fn.Name.Name] = append(got[fn.Name.Name], arg)
				return true
			})
		}
	}
	for fn, args := range got {
		if !slices.Equal(args, want[fn]) {
			t.Errorf("%s recomposes with %v, want %v", fn, args, want[fn])
		}
	}
	for fn := range want {
		if _, ok := got[fn]; !ok {
			t.Errorf("%s no longer recomposes", fn)
		}
	}
}

// The model's mcp_load recomposes nothing: the next main call finds the
// prefix the same and no composition is written (design §19.4, §18).
func TestModelLoadKeepsThePrefix(t *testing.T) {
	reg, adv := mcpCallFixture(t, nil, nil, mcpSpec{"slack", "send", "Send."})
	if err := registerMCPLoadTool(reg, adv); err != nil {
		t.Fatal(err)
	}
	if err := registerMCPCallTool(reg); err != nil {
		t.Fatal(err)
	}
	backend := &scriptBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: MCPLoadName, Args: map[string]any{"server": "slack"}}}, PromptTokens: 10, OutputTokens: 1},
		{Content: "done", PromptTokens: 12, OutputTokens: 1},
	}}
	log := &kindLog{}
	ag := agent.New(agent.Options{Backend: backend, Registry: reg, Gate: &recordingApprover{}, Log: log,
		SystemParts: []agent.PromptPart{{Name: agent.PartBase, Text: "s"}}, MaxTurns: 4,
		Declare: adv.Declare, Callable: mcpCallable(reg, adv), Route: routeMCPCall(reg, adv), AfterTool: adv.AfterTool})
	if _, err := ag.Run(context.Background(), "load it", nil); err != nil {
		t.Fatal(err)
	}
	var comps int
	var usages []session.UsageRecord
	for i, k := range log.kinds {
		switch k {
		case session.KindPromptComposition:
			comps++
		case session.KindUsage:
			usages = append(usages, log.data[i].(session.UsageRecord))
		}
	}
	if comps != 1 || len(usages) != 2 || usages[1].Prefix != agent.PrefixSame || usages[1].History != agent.HistoryKept {
		t.Errorf("compositions %d, usages %+v — want one composition and the second call same/kept", comps, usages)
	}
}

// The operator's /mcp load under on-request writes a composition naming
// mcp_load, and the prefix stays the same: the forms join the
// conversation, not the system prompt or the declarations (design §19.10,
// §18).
func TestOperatorLoadRecordsTheSamePrefix(t *testing.T) {
	reg, adv := mcpCallFixture(t, nil, nil, mcpSpec{"slack", "send", "Send."})
	if err := registerMCPLoadTool(reg, adv); err != nil {
		t.Fatal(err)
	}
	if err := registerMCPCallTool(reg); err != nil {
		t.Fatal(err)
	}
	backendModel := &scriptBackend{responses: []*llm.Response{
		{Content: "one", PromptTokens: 10, OutputTokens: 1},
		{Content: "two", PromptTokens: 12, OutputTokens: 1},
	}}
	log := &kindLog{}
	ag := agent.New(agent.Options{Backend: backendModel, Registry: reg, Gate: &recordingApprover{}, Log: log,
		SystemParts: []agent.PromptPart{{Name: agent.PartBase, Text: "s"}}, MaxTurns: 4,
		Declare: adv.Declare, Callable: mcpCallable(reg, adv), Route: routeMCPCall(reg, adv), AfterTool: adv.AfterTool})
	cfg := &config.Config{}
	cfg.MCP.Advertise = "on-request"
	sess := &liveSession{cfg: cfg, adv: adv, ag: ag, msgs: uitext.For(uitext.EN)}
	if _, err := ag.Run(context.Background(), "one", nil); err != nil {
		t.Fatal(err)
	}
	if out := sess.loadMCP("slack"); strings.HasPrefix(out, "error") {
		t.Fatalf("/mcp load: %s", out)
	}
	if _, err := ag.Run(context.Background(), "two", nil); err != nil {
		t.Fatal(err)
	}
	var comps []session.PromptComposition
	var usages []session.UsageRecord
	for i, k := range log.kinds {
		switch k {
		case session.KindPromptComposition:
			comps = append(comps, log.data[i].(session.PromptComposition))
		case session.KindUsage:
			usages = append(usages, log.data[i].(session.UsageRecord))
		}
	}
	if len(comps) != 2 || !slices.Equal(comps[1].Causes, []string{agent.CauseMCPLoad}) || comps[1].Prefix != agent.PrefixSame {
		t.Errorf("compositions = %+v, want the second mcp_load/same", comps)
	}
	if len(usages) != 2 || usages[1].Prefix != agent.PrefixSame {
		t.Errorf("usages = %+v, want the second call's prefix same", usages)
	}
}

// /mcp's sizes equal what the prompt holds for each server, under
// on-request, and each server's declarations under "all" (design §19.7).
func TestMCPSizes(t *testing.T) {
	tag := guard.NewTagWithPrefix("mcp_forms")
	reg, adv := mcpCallFixture(t, []string{"whois"}, nil,
		mcpSpec{"whois", "lookup", "Look up."},
		mcpSpec{"slack", "send", "Send."},
	)
	cfg := &config.Config{}
	cfg.MCP.Advertise = "on-request"
	sess := &liveSession{cfg: cfg, registry: reg, adv: adv, formsTag: tag}
	sess.composePreload()
	lines := sess.mcpSizes()
	whoisLine, slackLine := adv.PromptLineOf("whois"), adv.PromptLineOf("slack")
	t1, _ := reg.Get("mcp__whois__lookup")
	formBytes := len(mcpForm(t1)) + 1
	want := []string{
		"  slack in the system prompt: server-list line " + strconv.Itoa(len(slackLine)+1) + " bytes · forms shown from the start 0 bytes",
		"  whois in the system prompt: server-list line " + strconv.Itoa(len(whoisLine)+1) + " bytes · forms shown from the start " + strconv.Itoa(formBytes) + " bytes",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("sizes =\n%q\nwant\n%q", lines, want)
	}
	// The list lines sum to the servers part less its heading.
	parts := mcpOnRequestParts(adv.PromptLines(), "")
	if got := len(whoisLine) + 1 + len(slackLine) + 1; got != len(parts[0].Text)-len("\n\n"+mcpSectionHeading+"\n") {
		t.Errorf("list lines %d bytes, part holds %d", got, len(parts[0].Text)-len("\n\n"+mcpSectionHeading+"\n"))
	}
	// A server's name is shown here, on the operator's screen.
	if !strings.Contains(strings.Join(lines, "\n"), "whois") {
		t.Error("no server name on /mcp")
	}

	cfg.MCP.Advertise = "all"
	sess.ag = agent.New(agent.Options{Registry: reg, MaxTurns: 1})
	sizes := sess.ag.DeclaredSizes()
	want = []string{
		"  slack declared to the model: 1 tool · " + strconv.Itoa(sizes["mcp__slack__send"]) + " bytes",
		"  whois declared to the model: 1 tool · " + strconv.Itoa(sizes["mcp__whois__lookup"]) + " bytes",
	}
	if got := sess.mcpSizes(); !slices.Equal(got, want) {
		t.Errorf("sizes under all =\n%q\nwant\n%q", got, want)
	}

	// One tool is "tool", more are "tools"; the system prompt's server
	// line is left as it is (prefix text).
	if toolCount(1) != "1 tool" || toolCount(0) != "0 tools" || toolCount(24) != "24 tools" {
		t.Errorf("toolCount = %q %q %q", toolCount(1), toolCount(0), toolCount(24))
	}
	if got := mcpSizeLines(false, []mcpServerSize{{Server: "a", Declared: 2, DeclBytes: 9}}); !slices.Equal(got, []string{"  a declared to the model: 2 tools · 9 bytes"}) {
		t.Errorf("two tools = %q", got)
	}

	// /mcp closes its listing with them.
	reload := slashReloads{mcpSizes: func() []string { return []string{"  size of slack: SIZE"} }}
	out, _, _ := slashOutput("/mcp", sess.ag, reg, []string{"slack [global] (1 tools)"}, nil, reload, nil, nil, nil, "v", uitext.For(uitext.EN), nil)
	if i, j := strings.Index(out, "slack [global]"), strings.Index(out, "size of slack: SIZE"); i < 0 || j < i {
		t.Errorf("/mcp sizes missing or before the list:\n%s", out)
	}
}

// A main call reaches model.usage through OnUsage with the record's
// words, times and the main profile (design §19.6); the agent is wired to
// it, not to a closure of its own.
func TestMainUsageCarriesTheWords(t *testing.T) {
	sink, rec := telemetry.NewRecording()
	cfg := &config.Config{}
	cfg.Uses.Main = backend.Use{Purpose: backend.Main, Profile: backend.Profile{Name: "local", Kind: backend.OpenAI}}
	sess := &liveSession{cfg: cfg, sink: sink, surf: &surface{}}
	backendModel := &scriptBackend{responses: []*llm.Response{
		{Content: "one", PromptTokens: 10, OutputTokens: 1, Timing: llm.Timing{Call: 30 * time.Millisecond}},
		{Content: "two", PromptTokens: 12, OutputTokens: 1, Timing: llm.Timing{Call: 40 * time.Millisecond}},
	}}
	reg, err := tools.New(t.TempDir(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ag := agent.New(agent.Options{Backend: backendModel, Registry: reg, Gate: &recordingApprover{},
		SystemParts: []agent.PromptPart{{Name: agent.PartBase, Text: "s"}}, MaxTurns: 2, OnUsage: sess.mainUsage})
	for _, p := range []string{"a", "b"} {
		if _, err := ag.Run(context.Background(), p, nil); err != nil {
			t.Fatal(err)
		}
	}
	var evs []telemetry.RecordedEvent
	for _, ev := range rec.Events() {
		if ev.Name == "model.usage" {
			evs = append(evs, ev)
		}
	}
	if len(evs) != 2 {
		t.Fatalf("%d model.usage events, want 2", len(evs))
	}
	first, second := evs[0].Attrs, evs[1].Attrs
	if first["prefix"] != "first" || first["history"] != "first" || first["history_cause"] != "start" ||
		first["backend"] != "local" || first["backend_kind"] != string(backend.OpenAI) || first["call_ms"] != "30" {
		t.Errorf("first = %v", first)
	}
	if second["prefix"] != "same" || second["history"] != "kept" || second["since_prev_ms"] == "" || second["call_ms"] != "40" {
		t.Errorf("second = %v", second)
	}
	_, src := cmdSources(t)
	if !regexp.MustCompile(`\bOnUsage:\s+sess\.mainUsage,`).MatchString(src["startup.go"]) {
		t.Error("the agent's OnUsage is no longer sess.mainUsage")
	}
}

// Calls other than main and file_search reach model.usage through the
// record, with the record's new fields (design §19.6).
func TestUsageEventCarriesTheRecordFields(t *testing.T) {
	sink, rec := telemetry.NewRecording()
	sess := &liveSession{sink: sink}
	sess.usageEvent(session.UsageRecord{Source: session.UsageCompact, Purpose: "main", Prompt: 1, Total: 1, CallMS: 40, AttemptMS: 30, FirstChunkMS: 9})
	sess.usageEvent(session.UsageRecord{Source: session.UsageMain, Purpose: "main", Prompt: 1, Total: 1, CallMS: 40})
	evs := rec.Events()
	if len(evs) != 1 || evs[0].Attrs["call_ms"] != "40" || evs[0].Attrs["attempt_ms"] != "30" || evs[0].Attrs["first_chunk_ms"] != "9" {
		t.Errorf("events = %v", evs)
	}
}
