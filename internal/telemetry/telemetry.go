// Package telemetry emits nagent's audit events as OpenTelemetry log
// records (gem-agent ADR-0035) to up to three destinations at once
// (design §6.1): a local log on this machine, an OTLP collector and Cloud
// Logging, all getting the same events. Metadata only — prompts, model
// responses, file contents, and thoughts never travel this channel; the
// transcript stays the full record. Disabled is the zero value: every
// method on a nil or no-op Sink is free, so call sites never branch.
package telemetry

import (
	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/session"

	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	otellog "go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// Config mirrors the [telemetry] tables. It lives ONLY in the operator's
// global config — a project file cannot enable telemetry or redirect it
// (gem-agent ADR-0035 §2): an exporter is an egress channel.
type Config struct {
	Local        LocalConfig
	OTLP         OTLPConfig
	CloudLogging CloudLoggingConfig
}

// OTLPConfig is [telemetry.otlp].
type OTLPConfig struct {
	Enabled  bool
	Protocol string // grpc | http
	Endpoint string
	Insecure bool
	// HeadersFile names a JSON file of OTLP auth headers
	// ({"Authorization": "Bearer …"}). A file survives launchd, cron,
	// and shells that never sourced the profile — the environment
	// variable does not (operator observation). Must be mode 0600;
	// unset falls back to the standard OTEL_EXPORTER_OTLP_HEADERS.
	HeadersFile string
}

// CloudLoggingConfig is [telemetry.cloud_logging], its project resolved.
type CloudLoggingConfig struct {
	Enabled bool
	Project string
}

// Any reports whether a destination is enabled.
func (c Config) Any() bool { return c.Local.Enabled || c.OTLP.Enabled || c.CloudLogging.Enabled }

// Resource is what every event is from: the build, the project, and main's
// profile (design §6.2).
type Resource struct {
	Version     string
	ProjectDir  string
	Profile     string
	BackendKind string
}

// Sink emits audit events. The zero/nil Sink is a no-op.
type Sink struct {
	// mu guards logger and provider on the root sink: Restart swaps
	// them when /clear starts a new session (gem-agent ADR-0071 addendum), and
	// every holder of the pointer — the agent, the riskbook runner,
	// the deferred closers — keeps working through the same Sink.
	mu        sync.RWMutex
	logger    otellog.Logger
	provider  *sdklog.LoggerProvider
	sessionID string // the id the resource carries; Restart replaces it
	// label, when set, marks every event with agent=<label>: records
	// emitted on behalf of a delegated child loop (gem-agent ADR-0037). Empty for
	// the main loop, so existing queries keep matching unchanged.
	label string
	// parent is set on a Sub sink: it reads the root's current logger
	// and provider, so a child created before a Restart follows it.
	parent *Sink
	// build rebuilds the exporter and provider for a session id — what
	// New captured — so Restart can re-resource the sink in place. nil
	// on sinks that cannot be restarted (Restart is then a no-op).
	build func(ctx context.Context, sessionID string) (otellog.Logger, *sdklog.LoggerProvider, error)
	// local is the log on this machine, shared by every provider build
	// (nil when [telemetry.local] is off); remote reports an outside
	// destination, whose flush the exit names.
	local  *localLog
	remote bool
}

// root is the sink holding the provider: s, or a Sub sink's parent.
func (s *Sink) root() *Sink {
	if s.parent != nil {
		return s.parent
	}
	return s
}

// Remote reports whether an outside destination (OTLP, Cloud Logging) is
// enabled: what the exit's flush notice is about. A local log alone
// flushes at once.
func (s *Sink) Remote() bool { return s != nil && s.root().remote }

// LocalDropped is the count of events the local log dropped in this
// process — a full queue, a full day's file, a failed write (design
// §6.2). -1 when there is no local log.
func (s *Sink) LocalDropped() int64 {
	if s == nil || s.root().local == nil {
		return -1
	}
	return s.root().local.dropped.Load()
}

// current returns the logger and provider in force, following a Sub
// sink to its root.
func (s *Sink) current() (otellog.Logger, *sdklog.LoggerProvider) {
	root := s
	if s.parent != nil {
		root = s.parent
	}
	root.mu.RLock()
	defer root.mu.RUnlock()
	return root.logger, root.provider
}

// Restart re-resources the sink for a new session id (gem-agent ADR-0071
// addendum: /clear is a new session, so its events must carry the new
// id like everything else the session exports). The old provider is
// flushed and shut down; holders of the pointer, Sub sinks included,
// continue on the new one. Nil-safe; a sink without a builder keeps
// its resource.
func (s *Sink) Restart(ctx context.Context, sessionID string) error {
	if s == nil || s.build == nil {
		return nil
	}
	logger, provider, err := s.build(ctx, sessionID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	old := s.provider
	s.logger, s.provider, s.sessionID = logger, provider, sessionID
	s.mu.Unlock()
	if old != nil {
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = old.Shutdown(sctx)
	}
	return nil
}

// Nop returns the disabled sink.
func Nop() *Sink { return nil }

// Sub returns a sink whose every event carries agent=<label> — the
// audit attribution for a delegated agent loop (gem-agent ADR-0037). It shares
// the parent's provider; call Shutdown only on the parent. Nil-safe
// like every Sink method.
func (s *Sink) Sub(label string) *Sink {
	if s == nil {
		return s
	}
	if _, provider := s.current(); provider == nil {
		return s
	}
	root := s
	if s.parent != nil {
		root = s.parent
	}
	return &Sink{parent: root, label: label}
}

// New builds the sink for the enabled destinations; nil when none is.
// Telemetry must never hurt the session (gem-agent ADR-0035 §4): export
// failures reach warn once via the global error handler and degrade
// silently after. warn is the caller's: it runs on the exporter's
// goroutine, and inside a flush the caller started, so it must not
// block; nil writes to stderr.
func New(ctx context.Context, cfg Config, res Resource, sessionID string, warn func(msg string)) (*Sink, error) {
	if !cfg.Any() {
		return nil, nil
	}
	// A destination that cannot be built is off for the session and said
	// once; the others carry on (pre-release review: a collector's bad
	// headers_file took the local log down with it, and a local log that
	// could not open took the collector).
	var said sync.Map
	off := func(dest string, err error) {
		if _, again := said.LoadOrStore(dest, true); !again {
			sayWarning(warn, fmt.Sprintf("telemetry: %s is off for this session: %v", dest, err))
		}
	}
	var local *localLog
	if cfg.Local.Enabled {
		if l, err := openLocal(cfg.Local, time.Now()); err != nil {
			off("the local log", err)
		} else {
			local = l
		}
	}
	remote := false
	build := func(ctx context.Context, sessionID string) (otellog.Logger, *sdklog.LoggerProvider, error) {
		logger, provider, r, err := newProvider(ctx, cfg, res, sessionID, local, warn, off)
		remote = remote || r
		return logger, provider, err
	}
	logger, provider, err := build(ctx, sessionID)
	if err != nil {
		if local != nil {
			local.close(context.Background())
		}
		return nil, err
	}
	return &Sink{logger: logger, provider: provider, sessionID: sessionID, build: build,
		local: local, remote: remote}, nil
}

// sayWarning hands msg to the caller's warn, or to stderr without one.
func sayWarning(warn func(string), msg string) {
	if warn == nil {
		fmt.Fprintf(os.Stderr, "warning: %s\n", msg)
		return
	}
	warn(msg)
}

// SessionID is the session the sink's resource currently names — what
// a call captures at its start, so a late return after a /clear can
// say which session it belongs to. Empty for a nil sink.
func (s *Sink) SessionID() string {
	if s == nil {
		return ""
	}
	root := s
	if s.parent != nil {
		root = s.parent
	}
	root.mu.RLock()
	defer root.mu.RUnlock()
	return root.sessionID
}

// newProvider builds the processors and the resourced provider for one
// session id — once at startup, and again on every /clear. Each enabled
// destination is one processor on the same provider, so every one gets
// every event.
//
// A destination that cannot be built goes to off and is left out; only
// when nothing at all is left is it an error. remote reports an outside
// destination built.
func newProvider(ctx context.Context, cfg Config, r Resource, sessionID string, local *localLog, warn func(msg string), off func(dest string, err error)) (otellog.Logger, *sdklog.LoggerProvider, bool, error) {
	var procs []sdklog.Processor
	remote := false
	if local != nil {
		procs = append(procs, &localProcessor{log: local, sessionID: sessionID, resource: map[string]string{
			"service.version": r.Version, "project.dir": r.ProjectDir, "profile": r.Profile, "backend_kind": r.BackendKind,
		}})
	}
	if cfg.OTLP.Enabled {
		if exp, err := newOTLPExporter(ctx, cfg.OTLP); err != nil {
			off("the OTLP collector", err)
		} else {
			procs = append(procs, sdklog.NewBatchProcessor(exp))
			remote = true
		}
	}
	if cfg.CloudLogging.Enabled {
		if exp, err := newGCPExporter(ctx, cfg.CloudLogging.Project, r.Version, sessionID, r.ProjectDir); err != nil {
			off("Cloud Logging", fmt.Errorf("telemetry exporter: %w", err))
		} else {
			procs = append(procs, sdklog.NewBatchProcessor(exp))
			remote = true
		}
	}
	if len(procs) == 0 {
		return nil, nil, false, fmt.Errorf("no telemetry destination could be built")
	}

	res, err := resource.New(ctx,
		resource.WithHost(),
		resource.WithAttributes(
			semconv.ServiceName("nagent"),
			semconv.ServiceVersion(r.Version),
			attribute.String("session.id", sessionID),
			attribute.String("project.dir", r.ProjectDir),
			attribute.String("nagent.profile", r.Profile),
			attribute.String("nagent.backend_kind", r.BackendKind),
		))
	if err != nil {
		res = resource.Default()
	}
	opts := []sdklog.LoggerProviderOption{sdklog.WithResource(res)}
	for _, p := range procs {
		opts = append(opts, sdklog.WithProcessor(p))
	}
	provider := sdklog.NewLoggerProvider(opts...)
	otel.SetErrorHandler(warnOnceHandler(warn))
	return provider.Logger("nagent"), provider, remote, nil
}

// newOTLPExporter is the collector's exporter for the protocol.
func newOTLPExporter(ctx context.Context, cfg OTLPConfig) (sdklog.Exporter, error) {
	headers, err := loadHeaders(cfg.HeadersFile)
	if err != nil {
		return nil, err
	}
	var exp sdklog.Exporter
	switch cfg.Protocol {
	case "grpc":
		opts := []otlploggrpc.Option{otlploggrpc.WithEndpoint(cfg.Endpoint)}
		if cfg.Insecure {
			opts = append(opts, otlploggrpc.WithInsecure())
		}
		if headers != nil {
			opts = append(opts, otlploggrpc.WithHeaders(headers))
		}
		exp, err = otlploggrpc.New(ctx, opts...)
	case "http":
		opts := []otlploghttp.Option{otlploghttp.WithEndpoint(cfg.Endpoint)}
		if cfg.Insecure {
			opts = append(opts, otlploghttp.WithInsecure())
		}
		if headers != nil {
			opts = append(opts, otlploghttp.WithHeaders(headers))
		}
		exp, err = otlploghttp.New(ctx, opts...)
	default:
		return nil, fmt.Errorf("[telemetry.otlp].protocol must be grpc or http (got %q)", cfg.Protocol)
	}
	if err != nil {
		return nil, fmt.Errorf("telemetry exporter: %w", err)
	}
	return exp, nil
}

// warnOnceHandler hands the first export failure to warn and swallows
// the rest — an unreachable collector must not spam a working session.
// A nil warn writes to stderr.
func warnOnceHandler(warn func(msg string)) otel.ErrorHandlerFunc {
	if warn == nil {
		warn = func(msg string) { fmt.Fprintf(os.Stderr, "warning: %s\n", msg) }
	}
	var once sync.Once
	return func(err error) {
		once.Do(func() {
			warn(fmt.Sprintf("telemetry export failing (reported once): %v", err))
		})
	}
}

// Shutdown flushes with a hard cap — exit must not hang on a dead
// collector — and closes the local log.
func (s *Sink) Shutdown() {
	if s == nil {
		return
	}
	_, provider := s.current()
	if provider == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = provider.Shutdown(ctx)
	if l := s.root().local; l != nil {
		l.close(ctx)
	}
}

// clip bounds attribute values: audit metadata, not payload transport.
func clip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func (s *Sink) emit(name string, attrs ...attribute.KeyValue) {
	if s == nil {
		return
	}
	logger, provider := s.current()
	if provider == nil {
		return
	}
	var rec otellog.Record
	rec.SetTimestamp(time.Now())
	rec.SetSeverity(otellog.SeverityInfo)
	rec.SetEventName(name)
	rec.SetBody(attribute.StringValue(name))
	if s.label != "" {
		rec.AddAttributes(attribute.String("agent", s.label))
	}
	rec.AddAttributes(attrs...)
	logger.Emit(context.Background(), rec)
}

// --- audit events (gem-agent ADR-0035 §1) ---

// Use is one use's assignment as the session's first event names it
// (design §6.3).
type Use struct {
	Purpose     string // main | risk | summary | librarian
	Backend     string // the profile's name
	BackendKind string
	Model       string
	Thinking    string
}

// SessionStart opens the session's events. model stays main's model, as
// gem-agent wrote it; each use adds <purpose>.backend, .backend_kind,
// .model and .thinking.
//
// mcpPreloadedTools is the number of MCP tools whose forms the system
// prompt shows from the start under advertise = "on-request" (nagent
// design §18.11). Negative under "all": the attribute is then not
// written, so a session that did not opt in records what it did before.
func (s *Sink) SessionStart(model string, sandbox, autoApprove bool, mcpServers, mcpPreloadedTools int, uses []Use) {
	attrs := []attribute.KeyValue{
		attribute.String("model", model),
		attribute.Bool("sandbox", sandbox),
		attribute.Bool("auto_approve", autoApprove),
		attribute.Int("mcp_servers", mcpServers),
	}
	if mcpPreloadedTools >= 0 {
		attrs = append(attrs, attribute.Int("mcp_preloaded_tools", mcpPreloadedTools))
	}
	for _, u := range uses {
		attrs = append(attrs,
			attribute.String(u.Purpose+".backend", u.Backend),
			attribute.String(u.Purpose+".backend_kind", u.BackendKind),
			attribute.String(u.Purpose+".model", u.Model),
			attribute.String(u.Purpose+".thinking", u.Thinking))
	}
	s.emit("session.start", attrs...)
}

// The outcomes of a model switch (nagent design §30.11).
const (
	SwitchSwitched = "switched"
	SwitchDeclined = "declined"
	SwitchRefused  = "refused"
)

// ModelSwitch is a move of the conversation to another model settings
// file (nagent design §30.11): cause is switch (/model) or resume, set the
// file's name, uses the new assignment in session.start's shape, and
// newDests the count of destinations asked about. The destinations
// themselves — projects, addresses — are not carried: metadata only
// (gem-agent ADR-0035).
func (s *Sink) ModelSwitch(cause, outcome, set string, newDests int, uses []Use) {
	attrs := []attribute.KeyValue{
		attribute.String("cause", cause),
		attribute.String("outcome", outcome),
		attribute.String("set", set),
		attribute.Int("new_destinations", newDests),
	}
	for _, u := range uses {
		attrs = append(attrs,
			attribute.String(u.Purpose+".backend", u.Backend),
			attribute.String(u.Purpose+".backend_kind", u.BackendKind),
			attribute.String(u.Purpose+".model", u.Model),
			attribute.String(u.Purpose+".thinking", u.Thinking))
	}
	s.emit("model.switch", attrs...)
}

// SessionEnd closes the session's events. With a local log, the count it
// dropped in this session comes first, once (design §6.3).
func (s *Sink) SessionEnd() {
	if s == nil {
		return
	}
	if l := s.root().local; l != nil {
		s.emit("telemetry.dropped", attribute.Int64("dropped", l.sinceReported()))
	}
	s.emit("session.end")
}

// ImportDone records what `nagent import` did, as counts per kind of
// item — never the items (design §6.3).
func (s *Sink) ImportDone(from string, counts map[string]int) {
	attrs := []attribute.KeyValue{attribute.String("from", from)}
	for _, k := range sortedCountKeys(counts) {
		attrs = append(attrs, attribute.Int(k, counts[k]))
	}
	s.emit("import.done", attrs...)
}

// WorkerState records a change of the Phase 3 worker's state: from and
// to (running, paused, stopped, exited), why, and the version (design
// §10.10).
func (s *Sink) WorkerState(from, to, reason, version string) {
	s.emit("worker.state", attribute.String("from", from), attribute.String("to", to),
		attribute.String("reason", reason), attribute.String("version", version))
}

// WorkerDay records that the worker wrote on a local day (design §31.9),
// with the day's limit then: a reader tells a day without events from a
// day without a record, and from one whose file filled up.
func (s *Sink) WorkerDay(date string, maxFileBytes int64) {
	s.emit("worker.day", attribute.String("date", date), attribute.Int64("max_file_bytes", maxFileBytes))
}

// TriggerFired records one fire of a trigger: its kind, the schedule,
// the runbook, for a state trigger its cause (idle or ledger), when it
// was due and when it fired, and the outcome (design §10.10, §11.13).
// Never the runbook's content.
func (s *Sink) TriggerFired(kind, schedule, runbook, cause string, scheduled, at time.Time, lateSec int64, outcome string) {
	s.TriggerFiredBy(kind, schedule, runbook, cause, "", 0, scheduled, at, lateSec, outcome)
}

// TriggerFiredBy is TriggerFired with, for a fire of calls from outside,
// the first caller's tag and how many calls it answers (design §27.8):
// never in cause, and left out for any other fire.
func (s *Sink) TriggerFiredBy(kind, schedule, runbook, cause, source string, calls int, scheduled, at time.Time, lateSec int64, outcome string) {
	attrs := []attribute.KeyValue{attribute.String("kind", kind), attribute.String("schedule", schedule),
		attribute.String("runbook", runbook), attribute.String("fired_at", at.UTC().Format(time.RFC3339)),
		attribute.Int64("late_sec", lateSec), attribute.String("outcome", outcome)}
	if !scheduled.IsZero() {
		attrs = append(attrs, attribute.String("scheduled_at", scheduled.UTC().Format(time.RFC3339)))
	}
	if cause != "" {
		attrs = append(attrs, attribute.String("cause", cause))
	}
	if source != "" {
		attrs = append(attrs, attribute.String("source", source))
	}
	if calls > 0 {
		attrs = append(attrs, attribute.Int("calls", calls))
	}
	s.emit("trigger.fired", attrs...)
}

// TriggerCall records one call from outside (design §27.8): its id, the
// runbook it named, the caller's tag, what the worker made of it, and
// why. A tag is a short closed shape, never free text. inputs is how many
// inputs the call handed over and inputBytes how large they were together,
// both left out when there were none; their names and values are never
// given (design §29.12).
func (s *Sink) TriggerCall(id, runbook, source, outcome, reason string, inputs, inputBytes int) {
	attrs := []attribute.KeyValue{attribute.String("call_id", id), attribute.String("runbook", runbook),
		attribute.String("outcome", outcome)}
	if source != "" {
		attrs = append(attrs, attribute.String("source", source))
	}
	if reason != "" {
		attrs = append(attrs, attribute.String("reason", reason))
	}
	if inputs > 0 {
		attrs = append(attrs, attribute.Int("inputs", inputs), attribute.Int("input_bytes", inputBytes))
	}
	s.emit("trigger.call", attrs...)
}

// DiscoveryResult records what one discovery run reported, as counts
// (design §11.13). runbook_disabled counts the tasks sent to a disabled
// runbook, dropped without entering the ledger (§12.6, G5).
func (s *Sink) DiscoveryResult(runbook, runID string, reported, accepted, duplicate, dropped, disabled int) {
	s.emit("discovery.result", attribute.String("runbook", runbook), attribute.String("run_id", runID),
		attribute.Int("reported", reported), attribute.Int("accepted", accepted),
		attribute.Int("duplicate", duplicate), attribute.Int("dropped", dropped),
		attribute.Int("runbook_disabled", disabled))
}

// RunbookChange records one change to the runbook set (design §12.10):
// the runbook's name ("" for a budget change), the operation, the new
// and earlier fingerprints, and whether the worker loaded the new set.
// Never a body, a description or completion criteria.
func (s *Sink) RunbookChange(runbook, op, fingerprint, previous string, loaded bool) {
	s.emit("runbook.change", attribute.String("runbook", runbook), attribute.String("op", op),
		attribute.String("fingerprint", fingerprint), attribute.String("previous", previous),
		attribute.Bool("loaded", loaded))
}

// LedgerState records one ledger entry's move (design §11.13): never its
// title or text.
func (s *Sink) LedgerState(id, runbook, from, to, reason string, attempts int) {
	s.emit("ledger.state", attribute.String("id", id), attribute.String("runbook", runbook),
		attribute.String("from", from), attribute.String("to", to), attribute.String("reason", reason),
		attribute.Int("attempts", attempts))
}

// IntakeEvaluation records one evaluator's verdict on an ingested task
// (RFP §2: the verdict code and the evaluator's name; the reason stays in
// the evaluation record): the operator, or a perspective at intake with
// its code from a fixed vocabulary, its model set and which try (design
// §15.7).
func (s *Sink) IntakeEvaluation(id, runbook, evaluator, verdict, code, modelSet string, try int) {
	s.emit("intake.evaluation", attribute.String("id", id), attribute.String("runbook", runbook),
		attribute.String("evaluator", evaluator), attribute.String("verdict", verdict),
		attribute.String("code", code), attribute.String("model_set", modelSet), attribute.Int("try", try))
}

// RunStart records a worker's child starting (design §11.13), and the
// model set it runs on (design §14.9).
func (s *Sink) RunStart(runbook, kind, runID, entryID string, attempt int, modelSet, clearedBy string) {
	s.emit("run.start", attribute.String("runbook", runbook), attribute.String("kind", kind),
		attribute.String("run_id", runID), attribute.String("entry_id", entryID), attribute.Int("attempt", attempt),
		attribute.String("model_set", modelSet), attribute.String("cleared_by", clearedBy))
}

// RunEnd records how a worker's child ended (design §11.13): the
// outcome, the reason code, the seconds awake, and how many declared
// tools were missing. Never the summary it reported.
func (s *Sink) RunEnd(runbook, kind, runID, entryID string, attempt int, outcome, reason string, awakeSec int64, missing int, tokens int64, denials int) {
	s.emit("run.end", attribute.String("runbook", runbook), attribute.String("kind", kind),
		attribute.String("run_id", runID), attribute.String("entry_id", entryID), attribute.Int("attempt", attempt),
		attribute.String("outcome", outcome), attribute.String("reason", reason),
		attribute.Int64("awake_sec", awakeSec), attribute.Int("missing_tools", missing),
		attribute.Int64("tokens", tokens), attribute.Int("denials", denials))
}

// BudgetUsage records what a worker's child spent when it ended (design
// §16.7): its tokens and calls, the calls that returned no usage, the
// grounded searches, the day's total against its limit, and why the
// child stopped at its cap ("" when it did not).
func (s *Sink) BudgetUsage(runID, kind, runbook string, tokens, calls, unmetered, webSearch, dayTotal, daily int64, stopped string) {
	s.emit("budget.usage", attribute.String("run_id", runID), attribute.String("kind", kind),
		attribute.String("runbook", runbook), attribute.Int64("tokens", tokens), attribute.Int64("calls", calls),
		attribute.Int64("unmetered", unmetered), attribute.Int64("web_search", webSearch),
		attribute.Int64("day_total", dayTotal), attribute.Int64("daily_tokens", daily), attribute.String("stopped", stopped))
}

// BudgetExhausted records one of the day's limits reached for the first
// time, or failed closed on a count it could not read (design §16.7).
func (s *Sink) BudgetExhausted(budget string, used, limit int64, unreadable bool) {
	s.emit("budget.exhausted", attribute.String("budget", budget), attribute.Int64("used", used),
		attribute.Int64("limit", limit), attribute.Bool("unreadable", unreadable))
}

// BreakerState records a runbook's count of failures in a row changing,
// a trip and a clearing (design §16.7): the reason is a code.
func (s *Sink) BreakerState(runbook string, count, limit int, reason string, tripped bool) {
	s.emit("breaker.state", attribute.String("runbook", runbook), attribute.Int("count", count),
		attribute.Int("limit", limit), attribute.String("reason", reason), attribute.Bool("tripped", tripped))
}

// NotifySent records one delivery of a notice to one destination
// (design §16.7): never its text.
func (s *Sink) NotifySent(kind, channel, outcome string, count int) {
	s.emit("notify.sent", attribute.String("kind", kind), attribute.String("channel", channel),
		attribute.String("outcome", outcome), attribute.Int("count", count))
}

// TriggerMissed records scheduled times that did not fire: how many, the
// span, and why (design §10.10).
func (s *Sink) TriggerMissed(kind, schedule string, count int, from, to time.Time, reason string) {
	s.emit("trigger.missed", attribute.String("kind", kind), attribute.String("schedule", schedule),
		attribute.Int("count", count), attribute.String("from", from.UTC().Format(time.RFC3339)),
		attribute.String("to", to.UTC().Format(time.RFC3339)), attribute.String("reason", reason))
}

func sortedCountKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (s *Sink) TurnEnd(rounds int, dur time.Duration, errClass, startedBy string) {
	s.emit("turn.end",
		attribute.Int("rounds", rounds),
		attribute.Int64("duration_ms", dur.Milliseconds()),
		attribute.String("outcome", errClass),
		attribute.String("started_by", startedBy))
}

// Who started a turn (design §20.15): the operator's input, or notices
// from behind the conversation.
const (
	StartedByOperator = "operator"
	StartedByNotice   = "notice"
)

// ToolCall is the audit core: what ran, for how long, with what
// outcome. detail is the clipped argument summary — an audit trail of
// "shell_exec ran" without the command is not an audit trail
// (gem-agent ADR-0035 §3).
// purpose is the model's own declaration of why it wanted the call
// (gem-agent ADR-0047), recorded so the log can answer "why did it try that?"
// long after the thought stream that carried the motivation is gone.
// Empty when the model omitted it — the absence is part of the record.
//
// viaMCPCall marks a call the model made through mcp_call and the
// runtime routed to name, the real tool (nagent design §18.11).
func (s *Sink) ToolCall(name string, mutating bool, detail, purpose string, dur time.Duration, outcome, lane string, viaMCPCall bool) {
	attrs := []attribute.KeyValue{
		attribute.String("tool", name),
		attribute.Bool("mutating", mutating),
		attribute.String("detail", clip(detail, 300)),
		attribute.String("purpose", clip(purpose, 300)),
		attribute.Int64("duration_ms", dur.Milliseconds()),
		attribute.String("outcome", outcome),
	}
	if lane != "" {
		// The lane the shell command ran in and whether the sandbox
		// applied it (gem-agent ADR-0073 §5: the approved lane and the applied
		// profile are recorded together — "unconfined:write" says both).
		attrs = append(attrs, attribute.String("lane", lane))
	}
	if viaMCPCall {
		attrs = append(attrs, attribute.Bool("via_mcp_call", true))
	}
	s.emit("tool.call", attrs...)
}

// ToolLateReturn closes the audit gap behind an abandoned call
// (gem-agent ADR-0065 §2): the floor reported outcome=abandoned at the grace;
// this says the call did return, when, and how. Best-effort — a
// return after Shutdown is lost, like any event after Shutdown.
//
// originSession is the session the call started in. After a /clear the
// sink's resource names the new session, so the event carries the
// origin as an attribute — without it the audit trail attributed the
// old session's effect to the new one (review after v0.68.1).
func (s *Sink) ToolLateReturn(name string, mutating bool, dur time.Duration, outcome, originSession string) {
	s.emit("tool.late_return",
		attribute.String("tool", name),
		attribute.Bool("mutating", mutating),
		attribute.Int64("duration_ms", dur.Milliseconds()),
		attribute.String("outcome", outcome),
		attribute.String("origin_session_id", originSession))
}

// Approval records who or what let a call through (or refused it):
// source is operator / allowlist / policy_never / auto_rule /
// auto_model.
func (s *Sink) Approval(tool, decision, source string, mustPrompt bool, reason, lane string) {
	attrs := []attribute.KeyValue{
		attribute.String("tool", tool),
		attribute.String("decision", decision),
		attribute.String("source", source),
		attribute.Bool("must_prompt", mustPrompt),
		attribute.String("reason", clip(reason, 200)),
	}
	if lane != "" {
		attrs = append(attrs, attribute.String("lane", lane))
	}
	s.emit("approval.decision", attrs...)
}

// ModeChange records a session setting the operator moved mid-run
// (gem-agent ADR-0080 §4). It is not an approval.decision: lifting the ceiling
// answers "may this session change things again", not "may this call
// run", and emitting it as an approval both double-counted the call —
// the ordinary gate emits its own row straight after — and claimed the
// operator had approved a call the gate might still deny (independent
// review). `by` is who moved it: the operator, or the watcher.
func (s *Sink) ModeChange(setting, to, by string) {
	s.emit("mode.change",
		attribute.String("setting", setting),
		attribute.String("to", to),
		attribute.String("by", by))
}

// Usage carries the same buckets as the transcript's accounting record
// (gem-agent ADR-0057, gem-agent ADR-0066): thoughts bill as output, cached is a discounted
// share of the prompt, and tool_prompt is built-in tool results fed
// back as input — so a fleet-wide figure computed from this stream
// uses the same arithmetic as one computed from a local transcript
// (prompt + output + thoughts + tool_prompt == total). Counts only —
// gem-agent ADR-0035's metadata-only rule is untouched.
//
// The event is the usage record itself (design §19.6): purpose is the use
// the call ran on (main, risk, summary, librarian), backend its profile
// and backend_kind the profile's kind (design §6.3). The times (§19.5)
// and, on main calls, the prefix and conversation words (§19.4) are
// added only when the record holds them.
func (s *Sink) Usage(u session.UsageRecord) {
	attrs := []attribute.KeyValue{
		attribute.String("purpose", u.Purpose),
		attribute.String("backend", u.Backend),
		attribute.String("backend_kind", u.BackendKind),
		attribute.Int("prompt_tokens", u.Prompt),
		attribute.Int("output_tokens", u.Output),
		attribute.Int("thought_tokens", u.Thoughts),
		attribute.Int("cached_tokens", u.Cached),
		// Always, zero included, like cached_tokens (design §21.4).
		attribute.Int("cache_write_tokens", u.CacheWrite),
		attribute.Int("tool_prompt_tokens", u.ToolPrompt),
		attribute.Int("total_tokens", u.Total),
	}
	for _, kv := range []struct {
		key string
		v   int
	}{{"call_ms", u.CallMS}, {"attempt_ms", u.AttemptMS}, {"first_chunk_ms", u.FirstChunkMS}, {"since_prev_ms", u.SincePrevMS}} {
		if kv.v > 0 {
			attrs = append(attrs, attribute.Int(kv.key, kv.v))
		}
	}
	for _, kv := range []struct{ key, v string }{{"prefix", u.Prefix}, {"history", u.History}, {"history_cause", u.HistoryCause}} {
		if kv.v != "" {
			attrs = append(attrs, attribute.String(kv.key, kv.v))
		}
	}
	s.emit("model.usage", attrs...)
}

// PromptComposition carries the prompt_composition record (design §19.3,
// §19.6): the causes joined by ",", one attribute per part, and the
// declarations' counts and bytes. Numbers and fixed words only.
func (s *Sink) PromptComposition(c session.PromptComposition) {
	attrs := []attribute.KeyValue{
		attribute.String("causes", strings.Join(c.Causes, ",")),
		attribute.String("prefix", c.Prefix),
		attribute.Int("system_bytes", c.SystemBytes),
	}
	names := make([]string, 0, len(c.Parts))
	for n := range c.Parts {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		attrs = append(attrs, attribute.Int("part_"+n+"_bytes", c.Parts[n]))
	}
	attrs = append(attrs,
		attribute.Int("decl_builtin", c.Decl.Builtin),
		attribute.Int("decl_builtin_bytes", c.Decl.BuiltinBytes),
		attribute.Int("decl_mcp", c.Decl.MCP),
		attribute.Int("decl_mcp_bytes", c.Decl.MCPBytes))
	s.emit("prompt.composition", attrs...)
}

// Reload records an in-session integration reload (gem-agent ADR-0039): a
// session whose tool surface changed mid-way must not look, in the
// audit log, like the session that started.
func (s *Sink) Reload(kind string, servers, tools int) {
	s.emit("integration.reload",
		attribute.String("kind", kind),
		attribute.Int("servers", servers),
		attribute.Int("tools", tools))
}

// BackgroundAlarm records what happened to an alarm (design §20.15):
// metadata only — never the memo. late is how long after its time it
// fired; origin, the session that set it when that was an earlier one.
func (s *Sink) BackgroundAlarm(op, by string, late time.Duration, origin string) {
	s.emit("background.alarm",
		attribute.String("op", op),
		attribute.String("by", by),
		attribute.Int64("late_ms", late.Milliseconds()),
		attribute.String("origin_session_id", origin))
}

// BackgroundJob records what happened to a background job (design
// §20.15): op job_started / job_ended / job_stopped / job_timed_out /
// job_failed / swept, who caused it, the lane, an ended job's exit
// status (absent when a signal ended it or it had not ended) and how
// long it ran, and the session that started it when an earlier one.
// Never the command.
func (s *Sink) BackgroundJob(op, by, lane string, exit *int, ran time.Duration, origin string) {
	attrs := []attribute.KeyValue{
		attribute.String("op", op),
		attribute.String("by", by),
		attribute.String("lane", lane),
		attribute.Int64("duration_ms", ran.Milliseconds()),
		attribute.String("origin_session_id", origin),
	}
	if exit != nil {
		attrs = append(attrs, attribute.Int("exit_status", *exit))
	}
	s.emit("background.job", attrs...)
}

// NoticeTurn records a notice turn started, or held at the bound
// (design §20.15): outcome started / held_at_bound, how many notices it
// carried, and the turns notices had started since the operator's last.
func (s *Sink) NoticeTurn(outcome string, notices, chain int) {
	s.emit("notice.turn",
		attribute.String("outcome", outcome),
		attribute.Int("notices", notices),
		attribute.Int("chain", chain))
}

func (s *Sink) Compaction(replaced, kept int) {
	s.emit("compaction",
		attribute.Int("messages_summarised", replaced),
		attribute.Int("messages_kept", kept))
}

func (s *Sink) MediaUpload(bytes int64, uri string) {
	s.emit("media.upload",
		attribute.Int64("bytes", bytes),
		attribute.String("uri", clip(uri, 200)))
}

// --- test support ---

// RecordedEvent is one captured audit event (test support).
type RecordedEvent struct {
	Name  string
	Attrs map[string]string
}

// Recording captures events in memory so other packages can assert on
// the audit stream without a collector.
type Recording struct {
	mu     sync.Mutex
	events []RecordedEvent
}

// Events returns a copy of everything captured so far.
func (r *Recording) Events() []RecordedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]RecordedEvent(nil), r.events...)
}

func (r *Recording) Export(_ context.Context, records []sdklog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range records {
		ev := RecordedEvent{Name: rec.EventName(), Attrs: map[string]string{}}
		rec.WalkAttributes(func(kv attribute.KeyValue) bool {
			ev.Attrs[string(kv.Key)] = kv.Value.String()
			return true
		})
		r.events = append(r.events, ev)
	}
	return nil
}
func (r *Recording) Shutdown(context.Context) error   { return nil }
func (r *Recording) ForceFlush(context.Context) error { return nil }

// NewRecording returns a Sink whose events land in the returned
// Recording, synchronously.
func NewRecording() (*Sink, *Recording) {
	rec := &Recording{}
	build := func(context.Context, string) (otellog.Logger, *sdklog.LoggerProvider, error) {
		provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(rec)))
		return provider.Logger("recording"), provider, nil
	}
	logger, provider, _ := build(context.Background(), "")
	return &Sink{logger: logger, provider: provider, sessionID: "recording", build: build}, rec
}

// loadHeaders reads the OTLP auth-header file: a flat JSON object of
// header name → value. nil with no error when no file is configured
// (the SDK then honors OTEL_EXPORTER_OTLP_HEADERS as usual). The file
// holds secrets, so anything but owner-only permissions is refused —
// the same discipline as an SSH key.
func loadHeaders(path string) (map[string]string, error) {
	if path == "" {
		return nil, nil
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("headers_file: %w", err)
		}
		path = home + path[1:]
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("headers_file: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("headers_file %s is mode %04o — it holds credentials; chmod 600 it", path, info.Mode().Perm())
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("headers_file: %w", err)
	}
	data, more, err := bounded.ReadAll(f, 1<<20)
	_ = f.Close()
	if err != nil {
		return nil, fmt.Errorf("headers_file: %w", err)
	}
	if more {
		return nil, fmt.Errorf("headers_file %s is larger than 1 MiB — not a header map", path)
	}
	var headers map[string]string
	if err := json.Unmarshal(data, &headers); err != nil {
		return nil, fmt.Errorf("headers_file %s: %v (expected a flat JSON object of header name → value)", path, err)
	}
	if len(headers) == 0 {
		return nil, fmt.Errorf("headers_file %s is empty", path)
	}
	return headers, nil
}
