package telemetry

import (
	"context"
	"errors"
	"github.com/nlink-jp/nagent/internal/session"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/proto"
)

// recorder is an in-memory sdklog.Exporter.
type recorder struct {
	mu   sync.Mutex
	recs []sdklog.Record
}

func (r *recorder) Export(_ context.Context, records []sdklog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range records {
		r.recs = append(r.recs, rec.Clone())
	}
	return nil
}
func (r *recorder) Shutdown(context.Context) error   { return nil }
func (r *recorder) ForceFlush(context.Context) error { return nil }

func recordingSink(t *testing.T) (*Sink, *recorder) {
	t.Helper()
	rec := &recorder{}
	provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(rec)))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	return &Sink{logger: provider.Logger("test"), provider: provider}, rec
}

func attrsOf(rec sdklog.Record) map[string]string {
	out := map[string]string{}
	rec.WalkAttributes(func(kv attribute.KeyValue) bool {
		out[string(kv.Key)] = kv.Value.String()
		return true
	})
	return out
}

// The nil sink (telemetry disabled) is free and safe on every method —
// call sites never branch (gem-agent ADR-0035 §4).
func TestNopSinkIsSafe(t *testing.T) {
	var s *Sink
	s.SessionStart("m", true, false, 0, 0, nil)
	s.SessionEnd()
	s.TurnEnd(1, time.Second, "ok", StartedByOperator)
	s.BackgroundAlarm("alarm_fired", "model", time.Second, "")
	s.BackgroundJob("job_ended", "", "read", nil, time.Second, "")
	s.NoticeTurn("started", 1, 1)
	s.ToolCall("t", true, "d", "why", time.Second, "ok", "", false)
	s.Approval("t", "approved", "gate", false, "", "")
	s.Usage(session.UsageRecord{Purpose: "main", Backend: "gemini", BackendKind: "vertex", Prompt: 1, Output: 2, Thoughts: 3, Cached: 4, ToolPrompt: 0, Total: 10})
	s.Compaction(1, 2)
	s.MediaUpload(1, "gs://x")
	s.Shutdown()
	Nop().SessionEnd()
}

// Every event lands with its name and audit attributes.
func TestEventsCarryAuditAttributes(t *testing.T) {
	s, rec := recordingSink(t)
	s.ToolCall("shell_exec", true, "command=make build", "why", 1500*time.Millisecond, "ok", "", false)
	s.Approval("write_file", "denied", "gate", true, "blocked by rule", "")
	s.TurnEnd(3, 2*time.Second, "interrupted", StartedByNotice)
	s.BackgroundAlarm("alarm_fired", "model", 72*time.Minute, "sess-1")
	s.NoticeTurn("held_at_bound", 2, 20)

	if len(rec.recs) != 5 {
		t.Fatalf("records = %d, want 5", len(rec.recs))
	}
	tool := rec.recs[0]
	if tool.EventName() != "tool.call" {
		t.Errorf("event name = %q", tool.EventName())
	}
	a := attrsOf(tool)
	if a["tool"] != "shell_exec" || a["detail"] != "command=make build" ||
		a["outcome"] != "ok" || a["duration_ms"] != "1500" || a["mutating"] != "true" {
		t.Errorf("tool.call attrs = %v", a)
	}
	appr := attrsOf(rec.recs[1])
	if appr["decision"] != "denied" || appr["source"] != "gate" || appr["must_prompt"] != "true" {
		t.Errorf("approval attrs = %v", appr)
	}
	turn := attrsOf(rec.recs[2])
	if turn["rounds"] != "3" || turn["outcome"] != "interrupted" || turn["started_by"] != "notice" {
		t.Errorf("turn.end attrs = %v", turn)
	}
	if rec.recs[3].EventName() != "background.alarm" {
		t.Errorf("event name = %q", rec.recs[3].EventName())
	}
	if al := attrsOf(rec.recs[3]); al["op"] != "alarm_fired" || al["by"] != "model" || al["late_ms"] != "4320000" || al["origin_session_id"] != "sess-1" {
		t.Errorf("background.alarm attrs = %v", al)
	}
	if rec.recs[4].EventName() != "notice.turn" {
		t.Errorf("event name = %q", rec.recs[4].EventName())
	}
	if nt := attrsOf(rec.recs[4]); nt["outcome"] != "held_at_bound" || nt["notices"] != "2" || nt["chain"] != "20" {
		t.Errorf("notice.turn attrs = %v", nt)
	}
}

// mcp_preloaded_tools is written under on-request only (nagent design
// §18.11): a session under "all" records what it did before.
func TestSessionStartPreloadedToolsOnRequestOnly(t *testing.T) {
	s, rec := recordingSink(t)
	s.SessionStart("m", true, false, 3, 0, nil)
	s.SessionStart("m", true, false, 3, -1, nil)
	if a := attrsOf(rec.recs[0]); a["mcp_preloaded_tools"] != "0" || a["mcp_servers"] != "3" {
		t.Errorf("on-request: %v", a)
	}
	if _, ok := attrsOf(rec.recs[1])["mcp_preloaded_tools"]; ok {
		t.Error("written under all")
	}
}

// Metadata, not payloads (gem-agent ADR-0035 §3): long details are clipped.
func TestDetailIsClipped(t *testing.T) {
	s, rec := recordingSink(t)
	s.ToolCall("shell_exec", true, strings.Repeat("x", 1000), "why", time.Second, "ok", "", false)
	a := attrsOf(rec.recs[0])
	if len([]rune(a["detail"])) > 301 {
		t.Errorf("detail not clipped: %d runes", len([]rune(a["detail"])))
	}
}

// The wire E2E: a real otlploghttp exporter posts protobuf the
// collector contract accepts — decoded from an actual HTTP request.
func TestOTLPHTTPWireFormat(t *testing.T) {
	got := make(chan *collogpb.ExportLogsServiceRequest, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req collogpb.ExportLogsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Errorf("unmarshal: %v", err)
		}
		select {
		case got <- &req:
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	endpoint := strings.TrimPrefix(srv.URL, "http://")
	sink, err := New(context.Background(), Config{
		OTLP: OTLPConfig{Enabled: true, Protocol: "http", Endpoint: endpoint, Insecure: true},
	}, Resource{Version: "v-test", ProjectDir: "/proj"}, "sess-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	sink.SessionStart("gemini-test", true, false, 2, 0, nil)
	sink.Shutdown()

	select {
	case req := <-got:
		if len(req.ResourceLogs) == 0 {
			t.Fatal("no resource logs")
		}
		var haveSession, haveEvent bool
		for _, attr := range req.ResourceLogs[0].Resource.Attributes {
			if attr.Key == "session.id" && attr.Value.GetStringValue() == "sess-1" {
				haveSession = true
			}
		}
		for _, sl := range req.ResourceLogs[0].ScopeLogs {
			for _, lr := range sl.LogRecords {
				if lr.EventName == "session.start" {
					haveEvent = true
				}
			}
		}
		if !haveSession || !haveEvent {
			t.Errorf("wire payload missing session resource or event: session=%v event=%v", haveSession, haveEvent)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no OTLP export arrived")
	}
}

// The gcp backend's record→entry mapping: event name plus attributes
// as a structured payload.
func TestEntryFromRecord(t *testing.T) {
	sink, capture := recordingSink(t)
	sink.ToolCall("shell_exec", true, "make build", "why", 1200*time.Millisecond, "ok", "", false)
	entries := capture.recs
	if len(entries) != 1 {
		t.Fatalf("records = %d", len(entries))
	}
	e := entryFromRecord(entries[0])
	payload, ok := e.Payload.(map[string]any)
	if !ok {
		t.Fatalf("payload type %T", e.Payload)
	}
	if payload["event"] != "tool.call" || payload["tool"] != "shell_exec" ||
		payload["duration_ms"] != int64(1200) || payload["mutating"] != true {
		t.Errorf("payload = %v", payload)
	}
}

// The auth-header file (operator report: env-var-only auth breaks
// under launchd/cron/fresh shells): 0600 required, flat JSON, and the
// headers must actually ride the wire.
func TestHeadersFile(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/auth.json"

	// Group/other-readable credentials are refused, naming the fix.
	_ = os.WriteFile(path, []byte(`{"Authorization":"Bearer tok"}`), 0o644)
	if _, err := loadHeaders(path); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("world-readable headers file accepted: %v", err)
	}
	_ = os.Chmod(path, 0o600)
	h, err := loadHeaders(path)
	if err != nil || h["Authorization"] != "Bearer tok" {
		t.Fatalf("headers = %v, %v", h, err)
	}
	// Absent config = nil, no error (env fallback path).
	if h, err := loadHeaders(""); h != nil || err != nil {
		t.Errorf("unset headers_file: %v %v", h, err)
	}
	// Garbage is named as such.
	_ = os.WriteFile(path, []byte("not json"), 0o600)
	if _, err := loadHeaders(path); err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Errorf("garbage accepted: %v", err)
	}
}

func TestHeadersRideTheWire(t *testing.T) {
	gotAuth := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case gotAuth <- r.Header.Get("Authorization"):
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dir := t.TempDir()
	path := dir + "/auth.json"
	_ = os.WriteFile(path, []byte(`{"Authorization":"Bearer file-token"}`), 0o600)

	sink, err := New(context.Background(), Config{
		OTLP: OTLPConfig{Enabled: true, Protocol: "http",
			Endpoint: strings.TrimPrefix(srv.URL, "http://"), Insecure: true,
			HeadersFile: path},
	}, Resource{Version: "v", ProjectDir: "/p"}, "s", nil)
	if err != nil {
		t.Fatal(err)
	}
	sink.SessionStart("m", true, false, 0, 0, nil)
	sink.Shutdown()
	select {
	case auth := <-gotAuth:
		if auth != "Bearer file-token" {
			t.Errorf("Authorization = %q, want the file's token", auth)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no export arrived")
	}
}

// gem-agent ADR-0066 §3: the audit stream carries the same buckets as the
// transcript record, tool_prompt included, so a fleet-wide figure from
// Cloud Logging uses the same four-term arithmetic as a local one.
func TestUsageEventCarriesEveryBucket(t *testing.T) {
	s, rec := recordingSink(t)
	s.Usage(session.UsageRecord{Purpose: "risk", Backend: "local", BackendKind: "openai", Prompt: 1200, Output: 900, Thoughts: 40, Cached: 0, ToolPrompt: 7000, Total: 9140})
	if len(rec.recs) != 1 {
		t.Fatalf("records = %d, want 1", len(rec.recs))
	}
	attrs := attrsOf(rec.recs[0])
	want := map[string]string{
		"prompt_tokens": "1200", "output_tokens": "900", "thought_tokens": "40",
		"cached_tokens": "0", "tool_prompt_tokens": "7000", "total_tokens": "9140",
		"purpose": "risk", "backend": "local", "backend_kind": "openai",
		// Attached always, zero included, like cached_tokens (design
		// §21.4): absent would read as "not measured" on a stream whose
		// every other count is there.
		"cache_write_tokens": "0",
	}
	for k, v := range want {
		if got, ok := attrs[k]; !ok || got != v {
			t.Errorf("%s = %q (present %v), want %q", k, got, ok, v)
		}
	}
	s.Usage(session.UsageRecord{Purpose: "main", Backend: "bedrock", BackendKind: "openai", Prompt: 8715, Output: 50, Cached: 8606, CacheWrite: 105, Total: 8765})
	if len(rec.recs) != 2 {
		t.Fatalf("records = %d, want 2", len(rec.recs))
	}
	if got := attrsOf(rec.recs[1])["cache_write_tokens"]; got != "105" {
		t.Errorf("cache_write_tokens = %q, want 105", got)
	}
}

// The first export failure goes to the caller's warn, once; later ones
// are swallowed. The caller decides where it shows (gem-agent ADR-0124 addendum,
// Found 6): a direct write to the terminal landed under the TUI.
func TestWarnOnceHandlerHandsTheFirstFailureToWarn(t *testing.T) {
	var got []string
	h := warnOnceHandler(func(msg string) { got = append(got, msg) })
	h(errors.New("dial tcp: connection refused"))
	h(errors.New("again"))
	if len(got) != 1 || got[0] != "telemetry export failing (reported once): dial tcp: connection refused" {
		t.Fatalf("warned %q", got)
	}
}

// session.start names each use (design §6.3) beside main's model as
// gem-agent wrote it; import.done carries counts and nothing else.
func TestSessionStartNamesEachUseAndImportDoneCounts(t *testing.T) {
	s, rec := recordingSink(t)
	s.SessionStart("m", true, false, 0, 0, []Use{
		{Purpose: "main", Backend: "gemini", BackendKind: "vertex", Model: "m", Thinking: "high"},
		{Purpose: "risk", Backend: "local", BackendKind: "openai", Model: "j", Thinking: "none"},
	})
	s.ImportDone("lagent", map[string]int{"copy": 3, "skip": 1})
	if len(rec.recs) != 2 {
		t.Fatalf("records = %d", len(rec.recs))
	}
	start := attrsOf(rec.recs[0])
	for k, v := range map[string]string{"model": "m", "main.backend": "gemini", "main.thinking": "high", "risk.backend": "local", "risk.backend_kind": "openai", "risk.model": "j", "risk.thinking": "none"} {
		if start[k] != v {
			t.Errorf("%s = %q, want %q", k, start[k], v)
		}
	}
	done := attrsOf(rec.recs[1])
	if rec.recs[1].EventName() != "import.done" || done["from"] != "lagent" || done["copy"] != "3" || done["skip"] != "1" || len(done) != 3 {
		t.Errorf("import.done = %v", done)
	}
}

// The Phase 3 step 1 events carry what design §10.10 lists and nothing
// else: no runbook content.
func TestWorkerEvents(t *testing.T) {
	s, rec := recordingSink(t)
	at := time.Date(2026, 12, 1, 10, 0, 42, 0, time.UTC)
	s.WorkerState("running", "paused", "pause", "v0.2.0")
	s.TriggerFired("time", "hourly", "", "", at.Add(-42*time.Second), at, 42, "on_time")
	s.TriggerMissed("time", "hourly", 3, at.Add(-3*time.Hour), at.Add(-time.Hour), "asleep")
	s.WorkerDay("2026-12-01", 4096)
	if len(rec.recs) != 4 {
		t.Fatalf("records = %d", len(rec.recs))
	}
	for i, want := range []struct {
		name  string
		attrs map[string]string
	}{
		{"worker.state", map[string]string{"from": "running", "to": "paused", "reason": "pause", "version": "v0.2.0"}},
		{"trigger.fired", map[string]string{"kind": "time", "schedule": "hourly", "runbook": "", "scheduled_at": "2026-12-01T10:00:00Z", "fired_at": "2026-12-01T10:00:42Z", "late_sec": "42", "outcome": "on_time"}},
		{"trigger.missed", map[string]string{"kind": "time", "schedule": "hourly", "count": "3", "from": "2026-12-01T07:00:42Z", "to": "2026-12-01T09:00:42Z", "reason": "asleep"}},
		{"worker.day", map[string]string{"date": "2026-12-01", "max_file_bytes": "4096"}},
	} {
		got := attrsOf(rec.recs[i])
		if rec.recs[i].EventName() != want.name || len(got) != len(want.attrs) {
			t.Errorf("%d: %s %v", i, rec.recs[i].EventName(), got)
			continue
		}
		for k, v := range want.attrs {
			if got[k] != v {
				t.Errorf("%s.%s = %q, want %q", want.name, k, got[k], v)
			}
		}
	}
}

// A call from outside is recorded as metadata only (design §27.8): the
// tag in its own attribute, never in cause, and the count of calls.
func TestCallEvents(t *testing.T) {
	s, rec := recordingSink(t)
	at := time.Date(2026, 12, 12, 10, 0, 5, 0, time.UTC)
	s.TriggerCall("0123456789abcdef", "find", "watcher", "held", "waking", 2, 4096)
	s.TriggerFiredBy("external", "find", "find", "", "watcher", 3, at.Add(-5*time.Second), at, 5, "on_time")
	s.TriggerCall("fedcba9876543210", "nope", "", "refused", "no_runbook", 0, 0)
	for i, want := range []struct {
		name  string
		attrs map[string]string
	}{
		{"trigger.call", map[string]string{"call_id": "0123456789abcdef", "runbook": "find", "source": "watcher", "outcome": "held", "reason": "waking", "inputs": "2", "input_bytes": "4096"}},
		{"trigger.fired", map[string]string{"kind": "external", "schedule": "find", "runbook": "find", "source": "watcher", "calls": "3",
			"scheduled_at": "2026-12-12T10:00:00Z", "fired_at": "2026-12-12T10:00:05Z", "late_sec": "5", "outcome": "on_time"}},
		{"trigger.call", map[string]string{"call_id": "fedcba9876543210", "runbook": "nope", "outcome": "refused", "reason": "no_runbook"}},
	} {
		got := attrsOf(rec.recs[i])
		if rec.recs[i].EventName() != want.name || len(got) != len(want.attrs) {
			t.Errorf("%d: %s %v", i, rec.recs[i].EventName(), got)
			continue
		}
		for k, v := range want.attrs {
			if got[k] != v {
				t.Errorf("%s.%s = %q, want %q", want.name, k, got[k], v)
			}
		}
	}
}

// The Phase 3 step 2 events carry what design §11.13 lists: counts,
// codes and names, never a runbook's body, a task's text or a summary.
func TestRunbookEvents(t *testing.T) {
	s, rec := recordingSink(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.TriggerFired("state", "ledger", "label", "ledger", time.Time{}, at, 0, "on_time")
	s.DiscoveryResult("find", "r1", 5, 1, 1, 2, 1)
	s.LedgerState("e1", "label", "queued", "running", "", 1)
	s.RunStart("label", "task", "r2", "e1", 1, "local", "ledger")
	s.RunEnd("label", "task", "r2", "e1", 1, "failed", "awake_cap", 1200, 2, 4321, 3)
	s.RunbookChange("label", "change", "fp-new", "fp-old", true)
	s.BudgetUsage("r2", "task", "label", 4321, 5, 1, 2, 9000, 100000, "token_cap")
	s.BudgetExhausted("tokens", 100000, 100000, false)
	s.BreakerState("label", 3, 3, "reported_failed", true)
	s.NotifySent("breaker", "desktop", "sent", 1)
	for i, want := range []struct {
		name  string
		attrs map[string]string
	}{
		{"trigger.fired", map[string]string{"kind": "state", "schedule": "ledger", "runbook": "label", "cause": "ledger", "fired_at": "2026-12-01T10:00:00Z", "late_sec": "0", "outcome": "on_time"}},
		{"discovery.result", map[string]string{"runbook": "find", "run_id": "r1", "reported": "5", "accepted": "1", "duplicate": "1", "dropped": "2", "runbook_disabled": "1"}},
		{"ledger.state", map[string]string{"id": "e1", "runbook": "label", "from": "queued", "to": "running", "reason": "", "attempts": "1"}},
		{"run.start", map[string]string{"runbook": "label", "kind": "task", "run_id": "r2", "entry_id": "e1", "attempt": "1", "model_set": "local", "cleared_by": "ledger"}},
		{"run.end", map[string]string{"runbook": "label", "kind": "task", "run_id": "r2", "entry_id": "e1", "attempt": "1", "outcome": "failed", "reason": "awake_cap", "awake_sec": "1200", "missing_tools": "2", "tokens": "4321", "denials": "3"}},
		{"runbook.change", map[string]string{"runbook": "label", "op": "change", "fingerprint": "fp-new", "previous": "fp-old", "loaded": "true"}},
		{"budget.usage", map[string]string{"run_id": "r2", "kind": "task", "runbook": "label", "tokens": "4321", "calls": "5", "unmetered": "1", "web_search": "2", "day_total": "9000", "daily_tokens": "100000", "stopped": "token_cap"}},
		{"budget.exhausted", map[string]string{"budget": "tokens", "used": "100000", "limit": "100000", "unreadable": "false"}},
		{"breaker.state", map[string]string{"runbook": "label", "count": "3", "limit": "3", "reason": "reported_failed", "tripped": "true"}},
		{"notify.sent", map[string]string{"kind": "breaker", "channel": "desktop", "outcome": "sent", "count": "1"}},
	} {
		got := attrsOf(rec.recs[i])
		if rec.recs[i].EventName() != want.name || len(got) != len(want.attrs) {
			t.Errorf("%d: %s %v", i, rec.recs[i].EventName(), got)
			continue
		}
		for k, v := range want.attrs {
			if got[k] != v {
				t.Errorf("%s.%s = %q, want %q", want.name, k, got[k], v)
			}
		}
	}
}

// A call routed from mcp_call says so, and session.start counts the
// tools shown from the start (nagent design §18.11). A direct call
// carries no via_mcp_call at all.
func TestMCPCallAttributes(t *testing.T) {
	s, rec := recordingSink(t)
	s.ToolCall("mcp__slack__read", true, "channel=C1", "why", time.Second, "ok", "", true)
	s.ToolCall("mcp__slack__read", true, "channel=C1", "why", time.Second, "ok", "", false)
	s.SessionStart("m", true, false, 2, 31, nil)
	if len(rec.recs) != 3 {
		t.Fatalf("records = %d", len(rec.recs))
	}
	if a := attrsOf(rec.recs[0]); a["via_mcp_call"] != "true" || a["tool"] != "mcp__slack__read" {
		t.Errorf("routed: %v", a)
	}
	if _, ok := attrsOf(rec.recs[1])["via_mcp_call"]; ok {
		t.Error("a direct call carries via_mcp_call")
	}
	if a := attrsOf(rec.recs[2]); a["mcp_preloaded_tools"] != "31" || a["mcp_servers"] != "2" {
		t.Errorf("session.start: %v", a)
	}
}

// model.usage carries the record's times and main-call words only when
// the record holds them, and prompt.composition carries one attribute
// per part (design §19.6).
func TestUsageAndCompositionAttributes(t *testing.T) {
	s, rec := NewRecording()
	s.Usage(session.UsageRecord{Purpose: "risk", Backend: "b", BackendKind: "vertex", Prompt: 1, Total: 1})
	s.Usage(session.UsageRecord{Purpose: "main", Backend: "b", BackendKind: "vertex", Prompt: 1, Total: 1,
		CallMS: 30, AttemptMS: 20, FirstChunkMS: 5, Prefix: "same", History: "rewritten", HistoryCause: "compaction", SincePrevMS: 7})
	s.PromptComposition(session.PromptComposition{Causes: []string{"clear", "mcp_reload"}, Prefix: "first", SystemBytes: 9,
		Parts: map[string]int{"base": 4, "other": 0}, Decl: session.DeclSize{Builtin: 2, BuiltinBytes: 30, MCP: 1, MCPBytes: 12}})
	evs := rec.Events()
	if len(evs) != 3 {
		t.Fatalf("%d events", len(evs))
	}
	for _, k := range []string{"call_ms", "attempt_ms", "first_chunk_ms", "prefix", "history", "history_cause", "since_prev_ms"} {
		if _, ok := evs[0].Attrs[k]; ok {
			t.Errorf("unmeasured %s written", k)
		}
	}
	want := map[string]string{"purpose": "main", "call_ms": "30", "attempt_ms": "20", "first_chunk_ms": "5",
		"prefix": "same", "history": "rewritten", "history_cause": "compaction", "since_prev_ms": "7", "total_tokens": "1"}
	for k, v := range want {
		if evs[1].Attrs[k] != v {
			t.Errorf("model.usage %s = %q, want %q", k, evs[1].Attrs[k], v)
		}
	}
	c := evs[2]
	wantC := map[string]string{"causes": "clear,mcp_reload", "prefix": "first", "system_bytes": "9", "part_base_bytes": "4",
		"part_other_bytes": "0", "decl_builtin": "2", "decl_builtin_bytes": "30", "decl_mcp": "1", "decl_mcp_bytes": "12"}
	if c.Name != "prompt.composition" {
		t.Fatalf("event = %s", c.Name)
	}
	for k, v := range wantC {
		if c.Attrs[k] != v {
			t.Errorf("prompt.composition %s = %q, want %q", k, c.Attrs[k], v)
		}
	}
}

// background.job carries metadata only, and the exit status only when
// there is one (design §20.15).
func TestBackgroundJobEvent(t *testing.T) {
	s, rec := recordingSink(t)
	three := 3
	s.BackgroundJob("job_ended", "", "write", &three, 4*time.Second, "sess-0")
	s.BackgroundJob("job_stopped", "operator", "read", nil, time.Second, "")
	if len(rec.recs) != 2 || rec.recs[0].EventName() != "background.job" {
		t.Fatalf("%d records", len(rec.recs))
	}
	a := attrsOf(rec.recs[0])
	if a["op"] != "job_ended" || a["by"] != "" || a["lane"] != "write" || a["exit_status"] != "3" || a["duration_ms"] != "4000" || a["origin_session_id"] != "sess-0" {
		t.Errorf("%v", a)
	}
	b := attrsOf(rec.recs[1])
	if _, ok := b["exit_status"]; ok || b["by"] != "operator" {
		t.Errorf("%v", b)
	}
}

// model.switch carries the cause, the outcome, the file's name, the count
// of destinations asked about and the uses — no project or address
// (nagent design §30.11).
func TestModelSwitchCarriesNoDestination(t *testing.T) {
	s, rec := recordingSink(t)
	s.ModelSwitch("switch", SwitchSwitched, "local", 1, []Use{
		{Purpose: "main", Backend: "local", BackendKind: "openai", Model: "inkling", Thinking: ""},
	})
	if len(rec.recs) != 1 || rec.recs[0].EventName() != "model.switch" {
		t.Fatalf("records = %d", len(rec.recs))
	}
	a := attrsOf(rec.recs[0])
	for k, v := range map[string]string{"cause": "switch", "outcome": "switched", "set": "local", "new_destinations": "1", "main.backend": "local", "main.model": "inkling"} {
		if a[k] != v {
			t.Errorf("%s = %q, want %q", k, a[k], v)
		}
	}
	if len(a) != 8 {
		t.Errorf("attributes = %v", a)
	}
}
