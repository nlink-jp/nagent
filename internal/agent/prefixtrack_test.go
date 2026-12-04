package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/proto"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/telemetry"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nlk/guard"
)

// testParts is a system prompt in parts, with the tag placeholder in the
// security part as the real one has it.
func testParts(base string) []PromptPart {
	return []PromptPart{
		{Name: PartSecurity, Text: "SECURITY <{{DATA_TAG}}>\n\n"},
		{Name: PartBase, Text: base},
		{Name: PartProjectInstructions, Text: "\nproject rules"},
		{Name: PartSkills, Text: "\nskills"},
		{Name: PartMemory, Text: "\nmemory"},
		{Name: PartMCPServers, Text: "\n\nservers\n"},
		{Name: PartMCPForms, Text: "forms\n"},
		{Name: PartMCPTrigger, Text: "trigger\n"},
	}
}

// fakeClock advances by step on every reading.
type fakeClock struct {
	t    time.Time
	step time.Duration
}

func (c *fakeClock) now() time.Time { c.t = c.t.Add(c.step); return c.t }

// trackedAgent is an agent given its prompt as parts, with a transcript
// and a telemetry recording.
func trackedAgent(t *testing.T, mb *mockBackend) (*Agent, *capturingLog, *telemetry.Recording, *tools.Registry) {
	t.Helper()
	_, reg := newAgent(t, mb, &approveAll{}, 5)
	log := &capturingLog{}
	sink, rec := telemetry.NewRecording()
	a := New(Options{Backend: mb, Registry: reg, Gate: &approveAll{}, Log: log,
		SystemParts: testParts("base"), MaxTurns: 5, Telemetry: sink})
	return a, log, rec, reg
}

func compositions(log *capturingLog) []session.PromptComposition {
	var out []session.PromptComposition
	for i, k := range log.kinds {
		if k == session.KindPromptComposition {
			out = append(out, log.data[i].(session.PromptComposition))
		}
	}
	return out
}

func mainUsages(log *capturingLog) []session.UsageRecord {
	var out []session.UsageRecord
	for i, k := range log.kinds {
		if k == session.KindUsage {
			if u := log.data[i].(session.UsageRecord); u.Source == session.UsageMain {
				out = append(out, u)
			}
		}
	}
	return out
}

func spent() *llm.Response { return &llm.Response{Content: "ok", PromptTokens: 10, OutputTokens: 1} }

func run(t *testing.T, a *Agent, input string) {
	t.Helper()
	if _, err := a.Run(context.Background(), input, nil); err != nil {
		t.Fatal(err)
	}
}

// The parts, counted after tag expansion, sum to the system prompt as
// sent; every part word is written, and other is 0 (design §19.3).
func TestCompositionPartsSumToTheSentPrompt(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{spent()}}
	a, log, _, _ := trackedAgent(t, mb)
	run(t, a, "hi")
	comps := compositions(log)
	if len(comps) != 1 {
		t.Fatalf("%d composition records, want 1", len(comps))
	}
	c := comps[0]
	if c.SystemBytes != len(mb.systems[0]) {
		t.Errorf("system_bytes = %d, sent %d", c.SystemBytes, len(mb.systems[0]))
	}
	sum := 0
	for _, n := range PartNames {
		v, ok := c.Parts[n]
		if !ok {
			t.Errorf("part %q missing", n)
		}
		sum += v
	}
	if sum != c.SystemBytes || len(c.Parts) != len(PartNames) {
		t.Errorf("parts %v sum to %d, want %d", c.Parts, sum, c.SystemBytes)
	}
	if c.Parts[PartOther] != 0 {
		t.Errorf("other = %d, want 0", c.Parts[PartOther])
	}
	// The tag expands inside the security part: its bytes are the
	// expanded ones, not the placeholder's.
	want := len(strings.ReplaceAll("SECURITY <{{DATA_TAG}}>\n\n", "{{DATA_TAG}}", a.tag.Name()))
	if c.Parts[PartSecurity] != want {
		t.Errorf("security = %d, want %d (expanded)", c.Parts[PartSecurity], want)
	}
	for n, want := range map[string]int{PartBase: 4, PartProjectInstructions: 14, PartMCPForms: 6, PartMCPTrigger: 8} {
		if c.Parts[n] != want {
			t.Errorf("%s = %d, want %d", n, c.Parts[n], want)
		}
	}
}

// A section with no part word lands in other, so the sum still holds
// and the record shows it.
func TestCompositionUnnamedSectionIsOther(t *testing.T) {
	parts := append(testParts("base"), PromptPart{Name: "later_section", Text: "12345"})
	tag := a0Tag(t)
	c := composition(parts, tag.Expand(JoinParts(parts)), tag, nil, nil, nil)
	if c.Parts[PartOther] != 5 {
		t.Errorf("other = %d, want 5", c.Parts[PartOther])
	}
	if _, ok := c.Parts["later_section"]; ok {
		t.Error("a word outside the set was written")
	}
}

func a0Tag(t *testing.T) guard.Tag {
	t.Helper()
	return guard.NewTagWithPrefix("tool_output")
}

// Declarations split into built-in and MCP by the registry's origin.
func TestCompositionSplitsDeclarations(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{spent()}}
	a, log, _, reg := trackedAgent(t, mb)
	if err := reg.Register(&tools.Tool{Name: "mcp__srv__look", Description: "d",
		Parameters: map[string]any{"type": "object"},
		MCP:        &tools.MCPOrigin{Server: "srv", Remote: "look"},
		Run:        func(context.Context, map[string]any) (string, error) { return "", nil }}); err != nil {
		t.Fatal(err)
	}
	a.RefreshTools(CauseMCPReload)
	run(t, a, "hi")
	c := compositions(log)[0]
	var builtin, builtinBytes, mcpBytes int
	for _, d := range mb.toolDefs[0] {
		j, _ := json.Marshal(d)
		if d.Name == "mcp__srv__look" {
			mcpBytes = len(j)
			continue
		}
		builtin++
		builtinBytes += len(j)
	}
	if c.Decl.MCP != 1 || c.Decl.MCPBytes != mcpBytes || c.Decl.Builtin != builtin || c.Decl.BuiltinBytes != builtinBytes {
		t.Errorf("decl = %+v, want builtin %d/%d mcp 1/%d", c.Decl, builtin, builtinBytes, mcpBytes)
	}
}

// The first call records start; a call with nothing recomposed before it
// writes no composition and finds the prefix the same and the
// conversation kept, with the gap since the previous call (design §19.4).
func TestFirstAndFollowingMainCalls(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{spent(), spent()}}
	a, log, rec, _ := trackedAgent(t, mb)
	clk := &fakeClock{t: time.Unix(0, 0), step: 1500 * time.Millisecond}
	a.track.clock = clk.now
	run(t, a, "one")
	run(t, a, "two")
	comps := compositions(log)
	if len(comps) != 1 || !slices.Equal(comps[0].Causes, []string{CauseStart}) || comps[0].Prefix != PrefixFirst {
		t.Fatalf("compositions = %+v, want one start/first", comps)
	}
	us := mainUsages(log)
	if len(us) != 2 {
		t.Fatalf("%d main usage records", len(us))
	}
	if us[0].Prefix != PrefixFirst || us[0].History != HistoryFirst || us[0].HistoryCause != HistoryCauseStart || us[0].SincePrevMS != 0 {
		t.Errorf("first = %+v", us[0])
	}
	// One clock reading at the end of the first call, one at the
	// comparison before the second: 1.5 s apart.
	if us[1].Prefix != PrefixSame || us[1].History != HistoryKept || us[1].HistoryCause != "" || us[1].SincePrevMS != 1500 {
		t.Errorf("second = %+v", us[1])
	}
	// The agent emits the composition to telemetry itself; the main
	// call's model.usage goes through OnUsage, which the caller carries
	// (TestOnUsageCarriesTheMainCallWords, TestCompositionAndUsageCarryNoText).
	var comp int
	for _, ev := range rec.Events() {
		if ev.Name != "prompt.composition" {
			continue
		}
		comp++
		if ev.Attrs["causes"] != "start" || ev.Attrs["prefix"] != "first" || ev.Attrs["part_other_bytes"] != "0" ||
			ev.Attrs["system_bytes"] != strconv.Itoa(comps[0].SystemBytes) {
			t.Errorf("prompt.composition = %v", ev.Attrs)
		}
	}
	if comp != 1 {
		t.Errorf("%d prompt.composition events, want 1", comp)
	}
}

// OnUsage gets the main call's record with the new words (design §19.6).
func TestOnUsageCarriesTheMainCallWords(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{spent(), spent()}}
	_, reg := newAgent(t, mb, &approveAll{}, 5)
	var got []session.UsageRecord
	a := New(Options{Backend: mb, Registry: reg, Gate: &approveAll{}, SystemParts: testParts("b"), MaxTurns: 5,
		OnUsage: func(u session.UsageRecord) { got = append(got, u) }})
	run(t, a, "one")
	run(t, a, "two")
	if len(got) != 2 || got[0].Prefix != PrefixFirst || got[1].History != HistoryKept || got[1].SincePrevMS < 1 ||
		got[0].Purpose != "main" || got[0].Source != session.UsageMain {
		t.Errorf("OnUsage = %+v", got)
	}
}

// Each recomposition writes one composition before the next call, with
// its cause and how the prefix changed; two in a row make one record
// with both words, each once (design §19.3).
func TestRecompositionCausesAndPrefixWords(t *testing.T) {
	mb := &mockBackend{}
	for range 8 {
		mb.responses = append(mb.responses, spent())
	}
	a, log, _, reg := trackedAgent(t, mb)
	run(t, a, "start")

	// System only.
	a.SetSystemParts(testParts("base changed"), CauseSkillsReload)
	run(t, a, "after skills")
	// Declarations only.
	if err := reg.Register(&tools.Tool{Name: "extra", Description: "d", Parameters: map[string]any{"type": "object"},
		Run: func(context.Context, map[string]any) (string, error) { return "", nil }}); err != nil {
		t.Fatal(err)
	}
	a.RefreshTools(CauseMCPLoad)
	run(t, a, "after load")
	// Recomposed, nothing changed.
	a.SetSystemParts(testParts("base changed"), CauseGrant)
	run(t, a, "after grant")
	// Two causes, one record, a word once.
	if err := reg.Register(&tools.Tool{Name: "extra2", Description: "d", Parameters: map[string]any{"type": "object"},
		Run: func(context.Context, map[string]any) (string, error) { return "", nil }}); err != nil {
		t.Fatal(err)
	}
	a.RefreshTools(CauseMCPReload)
	a.SetSystemParts(testParts("base again"), CauseMCPReload)
	a.SetSystemParts(testParts("base again"), CauseMCPSettings)
	run(t, a, "after reload")
	run(t, a, "plain")

	comps := compositions(log)
	want := []struct {
		causes []string
		prefix string
	}{
		{[]string{CauseStart}, PrefixFirst},
		{[]string{CauseSkillsReload}, PrefixSystem},
		{[]string{CauseMCPLoad}, PrefixTools},
		{[]string{CauseGrant}, PrefixSame},
		{[]string{CauseMCPReload, CauseMCPSettings}, PrefixBoth},
	}
	if len(comps) != len(want) {
		t.Fatalf("%d compositions, want %d: %+v", len(comps), len(want), comps)
	}
	for i, w := range want {
		if !slices.Equal(comps[i].Causes, w.causes) || comps[i].Prefix != w.prefix {
			t.Errorf("composition %d = %v/%s, want %v/%s", i, comps[i].Causes, comps[i].Prefix, w.causes, w.prefix)
		}
	}
	us := mainUsages(log)
	words := []string{PrefixFirst, PrefixSystem, PrefixTools, PrefixSame, PrefixBoth, PrefixSame}
	for i, w := range words {
		if us[i].Prefix != w {
			t.Errorf("usage %d prefix = %s, want %s", i, us[i].Prefix, w)
		}
	}
}

// Clear, restart, resume and compaction say why the conversation was
// rewritten; a rewrite with no cause kept says unknown (design §19.4).
func TestHistoryCauses(t *testing.T) {
	mb := &mockBackend{}
	for range 12 {
		mb.responses = append(mb.responses, spent())
	}
	a, log, _, _ := trackedAgent(t, mb)
	run(t, a, "one")

	a.Reset()
	run(t, a, "after reset")
	a.Restart(log)
	run(t, a, "after restart")
	a.SetHistory([]llm.Message{user("old"), assistant("reply")})
	run(t, a, "after resume")

	for range 4 {
		a.history = append(a.history, user("more"), assistant("reply"))
	}
	mb.responses = append([]*llm.Response{{Content: "SUMMARY"}}, mb.responses...)
	if _, err := a.Compact(context.Background()); err != nil {
		t.Fatal(err)
	}
	run(t, a, "after compact")
	// Rewritten behind the agent's back: nothing kept a cause.
	a.history = a.history[1:]
	run(t, a, "after a silent rewrite")
	// A compaction, then a clear before anything is sent: the next
	// conversation starts from the clear (pre-release review).
	for range 4 {
		a.history = append(a.history, user("more"), assistant("reply"))
	}
	mb.responses = append([]*llm.Response{{Content: "SUMMARY"}}, mb.responses...)
	if _, err := a.Compact(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.Restart(log)
	run(t, a, "after compact then clear")

	us := mainUsages(log)
	want := []struct{ history, cause, prefix string }{
		{HistoryFirst, HistoryCauseStart, PrefixFirst},
		{HistoryFirst, HistoryCauseClear, PrefixFirst},
		{HistoryFirst, HistoryCauseClear, PrefixFirst},
		{HistoryFirst, HistoryCauseResume, PrefixFirst},
		{HistoryRewritten, HistoryCauseCompaction, PrefixSame},
		{HistoryRewritten, HistoryCauseUnknown, PrefixSame},
		{HistoryFirst, HistoryCauseClear, PrefixFirst},
	}
	if len(us) != len(want) {
		t.Fatalf("%d main usage records, want %d", len(us), len(want))
	}
	for i, w := range want {
		if us[i].History != w.history || us[i].HistoryCause != w.cause || us[i].Prefix != w.prefix {
			t.Errorf("usage %d = %s/%s/%s, want %s/%s/%s", i, us[i].History, us[i].HistoryCause, us[i].Prefix, w.history, w.cause, w.prefix)
		}
		if w.history == HistoryFirst && us[i].SincePrevMS != 0 {
			t.Errorf("usage %d: since_prev_ms on a first call", i)
		}
	}
	comps := compositions(log)
	wantCauses := [][]string{{CauseStart}, {CauseClear}, {CauseClear}, {CauseResume}, {CauseClear}}
	if len(comps) != len(wantCauses) {
		t.Fatalf("%d compositions, want %d", len(comps), len(wantCauses))
	}
	for i, w := range wantCauses {
		if !slices.Equal(comps[i].Causes, w) {
			t.Errorf("composition %d causes = %v, want %v", i, comps[i].Causes, w)
		}
	}
}

// The automatic compaction keeps its cause too: it goes through
// applyCompaction, not Compact.
func TestAutoCompactionIsAKnownRewrite(t *testing.T) {
	log := &capturingLog{}
	mb := &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c", Name: "list_files", Args: map[string]any{}}}, PromptTokens: 90_000},
		{Content: "SUMMARY"},
		{Content: "done", PromptTokens: 10},
	}}
	_, reg := newAgent(t, mb, &approveAll{}, 5)
	a := New(Options{Backend: mb, Registry: reg, Gate: &approveAll{}, Log: log,
		SystemParts: testParts("s"), MaxTurns: 5, AutoCompact: true, CompactAtPct: 80})
	a.SetContextWindow(100_000)
	a.SetHistory([]llm.Message{user("1"), assistant("2"), user("3"), assistant("4"), user("5"),
		assistant("6"), user("7"), assistant("8"), user("9"), assistant("10")})
	run(t, a, "keep going")
	us := mainUsages(log)
	if len(us) != 2 || us[1].History != HistoryRewritten || us[1].HistoryCause != HistoryCauseCompaction {
		t.Errorf("usage = %+v, want the second call rewritten by compaction", us)
	}
}

// The transient nudge is left out of the comparison: the call after a
// nudged one still finds the conversation kept.
func TestNudgeDoesNotCountAsARewrite(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{
		{FinishReason: "stop", OutputTokens: 4, ThoughtTokens: 1},
		{Content: "done", PromptTokens: 10, OutputTokens: 1},
		spent(),
	}}
	a, log, _, _ := trackedAgent(t, mb)
	a.emptyReasks = 1
	run(t, a, "fix it")
	// The call after the nudged one: the nudge was never stored, so a
	// comparison that took it in would find the conversation rewritten.
	run(t, a, "and then")
	us := mainUsages(log)
	if len(us) != 3 || us[1].History != HistoryKept || us[1].Prefix != PrefixSame || us[2].History != HistoryKept {
		t.Errorf("usage = %+v, want the re-send and the call after it kept", us)
	}
}

// An agent not given parts — the agentic_file_search child — records
// none of it.
func TestAgentWithoutPartsRecordsNoComposition(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{spent(), spent()}}
	_, reg := newAgent(t, mb, &approveAll{}, 5)
	log := &capturingLog{}
	a := New(Options{Backend: mb, Registry: reg, Gate: &approveAll{}, Log: log, System: "s", MaxTurns: 5})
	run(t, a, "one")
	run(t, a, "two")
	if len(compositions(log)) != 0 {
		t.Error("a composition was written without parts")
	}
	for _, u := range mainUsages(log) {
		if u.Prefix != "" || u.History != "" || u.HistoryCause != "" || u.SincePrevMS != 0 {
			t.Errorf("usage carries main-call words without parts: %+v", u)
		}
	}
}

// Every word written falls in its fixed set.
func TestRecordedWordsAreInTheirSets(t *testing.T) {
	mb := &mockBackend{}
	for range 10 {
		mb.responses = append(mb.responses, spent())
	}
	a, log, _, _ := trackedAgent(t, mb)
	run(t, a, "a")
	a.SetSystemParts(testParts("x"), CauseSkillsReload)
	run(t, a, "b")
	a.Reset()
	run(t, a, "c")
	a.SetHistory([]llm.Message{user("u"), assistant("r")})
	run(t, a, "d")
	prefixes := []string{PrefixFirst, PrefixSame, PrefixSystem, PrefixTools, PrefixBoth}
	histories := []string{HistoryFirst, HistoryKept, HistoryRewritten}
	causes := []string{"", HistoryCauseStart, HistoryCauseResume, HistoryCauseClear, HistoryCauseCompaction, HistoryCauseUnknown}
	for _, u := range mainUsages(log) {
		if !slices.Contains(prefixes, u.Prefix) || !slices.Contains(histories, u.History) || !slices.Contains(causes, u.HistoryCause) {
			t.Errorf("word outside its set: %+v", u)
		}
	}
	for _, c := range compositions(log) {
		if !slices.Contains(prefixes, c.Prefix) {
			t.Errorf("composition prefix %q", c.Prefix)
		}
		for _, w := range c.Causes {
			if !slices.Contains(CauseWords, w) {
				t.Errorf("cause %q outside the set", w)
			}
		}
	}
}

// No prompt text, argument, name or path reaches the new records or
// events: synthetic markers placed everywhere a session holds text are
// looked for in all of them (design §19.9).
func TestCompositionAndUsageCarryNoText(t *testing.T) {
	const marker = "ZQXMARKERQZX"
	mb := &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file", Args: map[string]any{"path": marker + "/" + marker + ".txt"}}}, PromptTokens: 10, OutputTokens: 1},
		spent(), spent(),
	}}
	_, reg := newAgent(t, mb, &approveAll{}, 5)
	if err := reg.Register(&tools.Tool{Name: "mcp__" + marker + "__t", Description: marker,
		Parameters: map[string]any{"type": "object", "properties": map[string]any{marker: map[string]any{"type": "string"}}},
		MCP:        &tools.MCPOrigin{Server: marker, Remote: marker, RawDescription: marker},
		Run:        func(context.Context, map[string]any) (string, error) { return marker, nil }}); err != nil {
		t.Fatal(err)
	}
	log := &capturingLog{}
	sink, localDir, received := leakSink(t)
	parts := []PromptPart{
		{Name: PartSecurity, Text: "S " + marker + "\n\n"},
		{Name: PartBase, Text: "project dir /" + marker + "/x"},
		{Name: PartProjectInstructions, Text: marker},
		{Name: PartSkills, Text: marker},
		{Name: PartMemory, Text: marker},
		{Name: PartMCPServers, Text: "- " + marker + " (1 tools)\n"},
		{Name: PartMCPForms, Text: marker + "\n"},
		{Name: PartMCPTrigger, Text: marker + "\n"},
	}
	// OnUsage carries the main calls to telemetry as cmd's mainUsage does.
	a := New(Options{Backend: mb, Registry: reg, Gate: &approveAll{}, Log: log, SystemParts: parts,
		MaxTurns: 5, Telemetry: sink, OnUsage: func(u session.UsageRecord) {
			u.Backend, u.BackendKind = "profile", "vertex"
			sink.Usage(u)
		}})
	run(t, a, "please read "+marker)
	a.SetSystemParts(parts, CauseMCPReload)
	run(t, a, marker+" again")
	sink.Shutdown()

	// The markers were in what the records measure: the system prompt
	// and the declarations sent.
	defs, _ := json.Marshal(mb.toolDefs[0])
	if !strings.Contains(mb.systems[0], marker) || !strings.Contains(string(defs), marker) {
		t.Fatal("the markers never reached the request: the test would prove nothing")
	}
	for i, k := range log.kinds {
		if k != session.KindPromptComposition && k != session.KindUsage {
			continue
		}
		j, _ := json.Marshal(log.data[i])
		if strings.Contains(string(j), marker) {
			t.Errorf("%s record holds text: %s", k, j)
		}
	}
	if len(compositions(log)) != 2 || len(mainUsages(log)) != 3 {
		t.Errorf("%d compositions and %d main usage records, want 2 and 3 (the leak test must see them)",
			len(compositions(log)), len(mainUsages(log)))
	}
	seen := map[string]int{}
	for _, l := range localLines(t, localDir) {
		if l.Event != "prompt.composition" && l.Event != "model.usage" {
			continue
		}
		seen["local "+l.Event]++
		if j, _ := json.Marshal(l.Attributes); strings.Contains(string(j), marker) {
			t.Errorf("local %s line holds text: %s", l.Event, j)
		}
	}
	for _, req := range received() {
		for _, rl := range req.ResourceLogs {
			for _, sl := range rl.ScopeLogs {
				for _, lr := range sl.LogRecords {
					if lr.EventName != "prompt.composition" && lr.EventName != "model.usage" {
						continue
					}
					seen["otlp "+lr.EventName]++
					for _, kv := range lr.Attributes {
						if strings.Contains(kv.Key, marker) || strings.Contains(kv.Value.String(), marker) {
							t.Errorf("OTLP %s attribute %s=%s holds text", lr.EventName, kv.Key, kv.Value.String())
						}
					}
				}
			}
		}
	}
	for _, dest := range []string{"local", "otlp"} {
		if seen[dest+" prompt.composition"] != 2 || seen[dest+" model.usage"] != 3 {
			t.Errorf("%s saw %v, want 2 prompt.composition and 3 model.usage", dest, seen)
		}
	}
}

// leakSink is a telemetry sink writing to both a local log and an OTLP
// test receiver, as a session configured for both does.
func leakSink(t *testing.T) (*telemetry.Sink, string, func() []*collogpb.ExportLogsServiceRequest) {
	t.Helper()
	var mu sync.Mutex
	var got []*collogpb.ExportLogsServiceRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req collogpb.ExportLogsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Errorf("unmarshal: %v", err)
		}
		mu.Lock()
		got = append(got, &req)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	dir := filepath.Join(t.TempDir(), "telemetry")
	sink, err := telemetry.New(context.Background(), telemetry.Config{
		Local: telemetry.LocalConfig{Enabled: true, Dir: dir, MaxFileBytes: 1 << 20, RetainDays: 1},
		OTLP:  telemetry.OTLPConfig{Enabled: true, Protocol: "http", Endpoint: strings.TrimPrefix(srv.URL, "http://"), Insecure: true},
	}, telemetry.Resource{Version: "v-test", ProjectDir: "/proj"}, "sess-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	return sink, dir, func() []*collogpb.ExportLogsServiceRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]*collogpb.ExportLogsServiceRequest(nil), got...)
	}
}

type localLine struct {
	Event      string         `json:"event"`
	Attributes map[string]any `json:"attributes"`
}

func localLines(t *testing.T, dir string) []localLine {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, time.Now().Format("2006-01-02")+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []localLine
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var l localLine
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			t.Fatalf("not a JSON line: %q", line)
		}
		out = append(out, l)
	}
	return out
}
