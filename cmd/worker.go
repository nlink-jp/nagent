package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/nlink-jp/nagent/internal/telemetry"
	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nagent/internal/worker"

	"github.com/spf13/cobra"
)

// The worker commands are Phase 3 step 1 (design §10): the resident
// supervisor launchd keeps running, and the controls that work from any
// state.

var workerCmd = &cobra.Command{
	Use:   "worker",
	Short: "The resident worker: install it with launchd, and control it",
	Long: `The resident worker (Phase 3). launchd keeps it running while you are
logged in; it decides its schedule itself and starts the runbooks of the
set [worker].runbooks names, one child at a time.

  nagent worker install     register it with launchd and start it
  nagent worker status      what it is doing, and what to type next
  nagent worker pause       no new fires; running work finishes
  nagent worker resume      fires again (starts it when it is not running)
  nagent worker stop        end it, and keep it ended
  nagent worker uninstall   remove it from launchd
  nagent worker preflight   list its directories so macOS's access dialogs come up now
  nagent worker runbooks    check the runbook set and list it
  nagent worker reload      have the worker read the runbook set again
  nagent worker fire        start a runbook now, on a call from outside (external = true)
  nagent worker ledger      the tasks: list, show, approve, reject, cancel, retry
  nagent worker events      what it did, from the audit log (--since 7d)`,
	SilenceUsage: true,
	// The ledger, the runs' results and the heartbeat's notices hold text
	// from outside — a discovery's task, a model's summary — so every
	// worker command writes to a terminal through the inert streams, as
	// a session does (gem-agent ADR-0093 §3).
	PersistentPreRunE: commandEntry,
}

var (
	flagPreflightDirs   []string
	flagPreflightReport string
)

func init() {
	run := &cobra.Command{Use: "run", Short: "Run the supervisor (launchd starts this)", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerRun}
	install := &cobra.Command{Use: "install", Short: "Register the worker with launchd and start it", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerInstall}
	uninstall := &cobra.Command{Use: "uninstall", Short: "Remove the worker from launchd", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerUninstall}
	status := &cobra.Command{Use: "status", Short: "Show the worker's state", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerStatus}
	addJSONFlag(status)
	pause := &cobra.Command{Use: "pause", Short: "Start no new fires; running work finishes", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerControl("pause")}
	resume := &cobra.Command{Use: "resume", Short: "Fire again, starting the worker if it is not running", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerControl("resume")}
	stop := &cobra.Command{Use: "stop", Short: "End the worker and keep it ended", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerControl("stop")}
	preflight := &cobra.Command{Use: "preflight", Short: "List the worker's directories so access dialogs come up now", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerPreflight}
	preflight.Flags().StringArrayVar(&flagPreflightDirs, "dir", nil, "a directory to list (repeatable; default: the [directories] roots, the runbook set, and each runbook's project, add_dirs and read_dirs)")
	preflight.Flags().StringVar(&flagPreflightReport, "report", "", "where launchd's one-shot job writes its results")
	_ = preflight.Flags().MarkHidden("report")
	workerCmd.AddCommand(run, install, uninstall, status, pause, resume, stop, preflight)
	rootCmd.AddCommand(workerCmd)
}

func workerDir() (string, error) {
	root, err := statedir.Root()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "worker"), nil
}

// workerLaunchd is the launchd the controls talk to; tests replace it so
// no test reaches the worker installed on the machine.
var workerLaunchd = func() worker.Launchd { return worker.Launchctl{UID: os.Getuid()} }

func workerController(dir string) *worker.Controller {
	return &worker.Controller{Dir: dir, Launchd: workerLaunchd(),
		Signal: func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }}
}

func runWorkerControl(op string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		dir, err := workerDir()
		if err != nil {
			return err
		}
		c := workerController(dir)
		var r worker.Report
		switch op {
		case "pause":
			r, err = c.Pause()
		case "resume":
			r, err = c.Resume()
		case "stop":
			r, err = c.Stop()
		}
		if len(r.Lines) > 0 {
			fmt.Fprintln(cmd.OutOrStdout(), r.String())
		}
		return err
	}
}

func runWorkerStatus(cmd *cobra.Command, _ []string) error {
	if jsonFlag(cmd) {
		return workerStatusJSON(cmd.OutOrStdout())
	}
	return workerStatus(cmd.OutOrStdout())
}

// workerStatus is `worker status`, and /worker in the plain REPL.
func workerStatus(out io.Writer) error {
	dir, err := workerDir()
	if err != nil {
		return err
	}
	writeBreakerFirst(out, dir)
	fmt.Fprintln(out, workerController(dir).Status().String())
	switch set, err := loadRunbookSet(); {
	case errors.Is(err, errNoRunbooks):
		fmt.Fprintf(out, "runbooks: none ([worker].runbooks is not set and %s does not exist); the worker starts nothing\n", config.DefaultRunbooks())
	case err != nil:
		fmt.Fprintf(out, "runbooks: the set on disk does not load — `nagent worker runbooks` says why. A running worker keeps the set it loaded; its notices above say which\n")
	default:
		fmt.Fprintf(out, "runbooks: %d in %s; %d runs a day\n", len(set.Runbooks), set.Dir, set.Decl.Budget.DailyRuns)
		writeBudgetLines(out, dir, set, time.Now())
	}
	if s, _, err := workerLedger(); err == nil {
		if all, bad, err := s.List(); err == nil {
			writeLedgerList(out, all, bad)
		}
	}
	if root, err := statedir.Root(); err == nil {
		recent := recentWorkerEvents(telemetryDir(root), 8)
		if len(recent) > 0 {
			fmt.Fprintln(out, "recent:")
			for _, l := range recent {
				fmt.Fprintln(out, "  "+l)
			}
		}
	}
	return nil
}

// recentCalls is how many of the last calls from outside status shows,
// counted apart from the fires and runs: a watcher calling every minute
// must not push them out (design §27.8).
const recentCalls = 3

// recentWorkerEvents reads the last worker and trigger events from the
// local telemetry log (design §10.3): today's file and yesterday's. The
// last n of them, and the last recentCalls calls from outside, in the
// order they came.
func recentWorkerEvents(dir string, n int) []string {
	var lines []string
	var isCall []bool
	now := time.Now()
	for _, day := range []time.Time{now.AddDate(0, 0, -1), now} {
		f, err := os.Open(filepath.Join(dir, day.Format("2006-01-02")+".jsonl"))
		if err != nil {
			continue
		}
		sc := bounded.Scanner(f, 64<<10, 1<<20)
		for sc.Scan() {
			l := sc.Text()
			if strings.Contains(l, `"event":"worker.state"`) || strings.Contains(l, `"event":"trigger.`) ||
				strings.Contains(l, `"event":"run.`) || strings.Contains(l, `"event":"discovery.result"`) {
				lines = append(lines, summarizeWorkerEvent(l))
				isCall = append(isCall, strings.Contains(l, `"event":"trigger.call"`))
			}
		}
		_ = f.Close()
	}
	keep := make([]bool, len(lines))
	others, calls := 0, 0
	for i := len(lines) - 1; i >= 0; i-- {
		switch {
		case isCall[i] && calls < recentCalls:
			keep[i], calls = true, calls+1
		case !isCall[i] && others < n:
			keep[i], others = true, others+1
		}
	}
	var out []string
	for i, l := range lines {
		if keep[i] {
			out = append(out, l)
		}
	}
	return out
}

func summarizeWorkerEvent(line string) string {
	var rec struct {
		Time       string         `json:"time"`
		Event      string         `json:"event"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		return line
	}
	a := func(k string) string { return fmt.Sprint(rec.Attributes[k]) }
	t := rec.Time
	if ts, err := time.Parse(time.RFC3339Nano, rec.Time); err == nil {
		t = ts.Local().Format("01-02 15:04:05")
	}
	switch rec.Event {
	case "worker.state":
		return fmt.Sprintf("%s  %s → %s (%s)", t, a("from"), a("to"), a("reason"))
	case "trigger.fired":
		if _, ok := rec.Attributes["calls"]; ok {
			by := "called"
			if _, ok := rec.Attributes["source"]; ok {
				by += " by " + a("source")
			}
			return fmt.Sprintf("%s  fired %s (%s), %s ×%s", t, a("schedule"), a("outcome"), by, a("calls"))
		}
		return fmt.Sprintf("%s  fired %s (%s)", t, a("schedule"), a("outcome"))
	case "trigger.call":
		from := ""
		if _, ok := rec.Attributes["source"]; ok {
			from = " from " + a("source")
		}
		reason := ""
		if _, ok := rec.Attributes["reason"]; ok {
			reason = " (" + a("reason") + ")"
		}
		if _, ok := rec.Attributes["inputs"]; ok {
			from += " with " + a("inputs") + " input(s)"
		}
		return fmt.Sprintf("%s  call %s%s: %s%s", t, a("runbook"), from, a("outcome"), reason)
	case "trigger.missed":
		return fmt.Sprintf("%s  missed %s ×%s (%s)", t, a("schedule"), a("count"), a("reason"))
	case "run.start":
		return fmt.Sprintf("%s  started %s %s", t, a("runbook"), a("entry_id"))
	case "run.end":
		return fmt.Sprintf("%s  ended %s: %s %s (%ss awake)", t, a("runbook"), a("outcome"), a("reason"), a("awake_sec"))
	case "ledger.state":
		return fmt.Sprintf("%s  %s of %s: %s → %s (%s)", t, a("id"), a("runbook"), a("from"), a("to"), a("reason"))
	case "budget.exhausted":
		return fmt.Sprintf("%s  the day's %s are used up: %s of %s", t, a("budget"), a("used"), a("limit"))
	case "breaker.state":
		if a("tripped") == "true" {
			return fmt.Sprintf("%s  the breaker tripped on %s (%s)", t, a("runbook"), a("reason"))
		}
		return fmt.Sprintf("%s  %s: failures in a row %s/%s (%s)", t, a("runbook"), a("count"), a("limit"), a("reason"))
	case "discovery.result":
		return fmt.Sprintf("%s  %s found %s: %s accepted, %s duplicate, %s dropped", t, a("runbook"), a("reported"), a("accepted"), a("duplicate"), a("dropped"))
	}
	return line
}

func runWorkerRun(cmd *cobra.Command, _ []string) error {
	dir, err := workerDir()
	if err != nil {
		return err
	}
	underLaunchd := os.Getenv("XPC_SERVICE_NAME") == worker.Label
	if !underLaunchd {
		if svc, err := (worker.Launchctl{UID: os.Getuid()}).Print(); err == nil && svc.Registered {
			fmt.Fprintln(cmd.OutOrStdout(), "the worker is registered with launchd; use `nagent worker resume` (or `nagent worker status`)")
			return nil
		}
	}
	// What telemetry says of itself — a destination that cannot be
	// built, an export that fails — has no terminal to go to here: it
	// goes to the worker's output and into the heartbeat, for `status`.
	said := &workerSaid{out: cmd.ErrOrStderr()}
	sink, cfgErr := workerSink(said.say)
	defer sink.Shutdown()
	// The sink, the notice and the notifier below are made once, here.
	notice, configLoads := configFault(cfgErr)
	if notice != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), notice)
	}
	exe, _ := os.Executable()
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGUSR1)
	defer signal.Stop(sig)
	led, err := ledger.Open(filepath.Join(dir, "ledger"))
	if err != nil {
		return err
	}
	at := &eventClock{}
	// Loaded and started by the dispatcher's Init, under the lock.
	notifier := workerNotifier(dir, runSink{s: sink})
	disp := &worker.RunbookDispatcher{
		Dir: dir, Ledger: led, Events: runSink{sink, at}, Load: loadRunbookSet,
		Launch:   worker.ExecLauncher{Binary: worker.StablePath(exe)}.Launch,
		Notifier: notifier,
	}
	r := &worker.Runner{
		Dir: dir, Version: rootCmd.Version, Loc: time.Local, Dispatch: disp,
		Events: sinkEvents{sink, at, workerDayMax()}, UnderLaunchd: underLaunchd, Binary: worker.StablePath(exe),
		Slept: sleptBetween, WokeRecently: wokeRecently, Signals: sig, Out: cmd.ErrOrStderr(), Fault: notice, EventsAt: at.last,
		ConfigLoads: configLoads, MoreNotices: said.notices,
	}
	code := r.Run(context.Background())
	// A notification in flight stops with the worker; what was not sent
	// goes on the next start (design §16.4, J13).
	notifier.Stop()
	if code != worker.ExitStopped {
		sink.Shutdown()
		os.Exit(code)
	}
	return nil
}

// sinkEvents reports the worker's events to telemetry.
type sinkEvents struct {
	s  *telemetry.Sink
	at *eventClock
	// dayMax is the local log's limit for one day's file.
	dayMax int64
}

var _ worker.DayEvents = sinkEvents{}

func (e sinkEvents) WorkerDay(date string) { e.s.WorkerDay(date, e.dayMax) }

// eventClock keeps when the worker last wrote an event that `nagent worker
// events` gives, so a reader of status knows when to read them again
// (design §31.5). It moves with the audit log turned off too.
type eventClock struct{ ns atomic.Int64 }

func (c *eventClock) tick() {
	if c != nil {
		c.ns.Store(time.Now().UnixNano())
	}
}

func (c *eventClock) last() time.Time {
	if n := c.ns.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

func (e sinkEvents) WorkerState(from, to, reason, version string) {
	e.at.tick()
	e.s.WorkerState(from, to, reason, version)
}
func (e sinkEvents) TriggerFired(f worker.Fire) {
	e.at.tick()
	e.s.TriggerFired(f.Kind, f.Schedule, "", "", f.Scheduled, f.At, int64(f.Late/time.Second), f.Outcome)
}

// runSink reports the runbook dispatcher's events to telemetry.
type runSink struct {
	s  *telemetry.Sink
	at *eventClock
}

func (e runSink) TriggerFired(f worker.Fire, runbook, cause string) {
	e.at.tick()
	e.s.TriggerFiredBy(f.Kind, f.Schedule, runbook, cause, f.Source, len(f.Calls), f.Scheduled, f.At, int64(f.Late/time.Second), f.Outcome)
}
func (e runSink) TriggerCall(id, runbook, source, outcome, reason string, inputs, inputBytes int) {
	e.at.tick()
	e.s.TriggerCall(id, runbook, source, outcome, reason, inputs, inputBytes)
}
func (e runSink) TriggerMissed(m worker.Missed) {
	e.at.tick()
	e.s.TriggerMissed(m.Kind, m.Schedule, m.Count, m.From, m.To, m.Reason)
}
func (e runSink) RunStart(r worker.RunInfo) {
	e.at.tick()
	e.s.RunStart(r.Runbook, r.Kind, r.RunID, r.EntryID, r.Attempt, r.ModelSet, r.ClearedBy)
}
func (e runSink) RunEnd(r worker.RunInfo, outcome, reason string, awake time.Duration, missing int) {
	e.at.tick()
	e.s.RunEnd(r.Runbook, r.Kind, r.RunID, r.EntryID, r.Attempt, outcome, reason, int64(awake/time.Second), missing, r.Tokens, r.Denials)
}
func (e runSink) BudgetUsage(r worker.RunInfo, u worker.Usage, dayTotal, daily int64, stopped string) {
	e.s.BudgetUsage(r.RunID, r.Kind, r.Runbook, u.Tokens, u.Calls, u.Unmetered, u.WebSearch, dayTotal, daily, stopped)
}
func (e runSink) BudgetExhausted(budget string, used, limit int64, unreadable bool) {
	e.at.tick()
	e.s.BudgetExhausted(budget, used, limit, unreadable)
}
func (e runSink) BreakerState(runbook string, count, limit int, reason string, tripped bool) {
	e.at.tick()
	e.s.BreakerState(runbook, count, limit, reason, tripped)
}
func (e runSink) NotifySent(kind, channel, outcome string, count int) {
	e.s.NotifySent(kind, channel, outcome, count)
}

// The dispatcher's events reach telemetry, every one of them: a method
// renamed on one side would leave the type assertion false in silence.
var (
	_ worker.BudgetEvents  = runSink{}
	_ worker.BreakerEvents = runSink{}
	_ worker.NotifyEvents  = runSink{}
	_ worker.CallEvents    = runSink{}
)

func (e runSink) LedgerState(id, runbook, from, to, reason string, attempts int) {
	e.at.tick()
	e.s.LedgerState(id, runbook, from, to, reason, attempts)
}
func (e runSink) DiscoveryResult(runbook, runID string, reported, accepted, duplicate, dropped, disabled int) {
	e.at.tick()
	e.s.DiscoveryResult(runbook, runID, reported, accepted, duplicate, dropped, disabled)
}
func (e runSink) IntakeEvaluation(entryID, runbook, evaluator, verdict, code, modelSet string, try int) {
	e.s.IntakeEvaluation(entryID, runbook, evaluator, verdict, code, modelSet, try)
}
func (e sinkEvents) TriggerMissed(m worker.Missed) {
	e.at.tick()
	e.s.TriggerMissed(m.Kind, m.Schedule, m.Count, m.From, m.To, m.Reason)
}

// workerTelemetryConfig is the worker's telemetry as the machine's
// configuration gives it, or why that configuration does not load.
func workerTelemetryConfig() (telemetry.Config, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return telemetry.Config{}, err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return telemetry.Config{}, err
	}
	return telemetryConfig(cfg)
}

// fallbackDayMax is the local log's limit for a day's file while the
// configuration does not load.
const fallbackDayMax = 16 << 20

// workerDayMax is the limit workerSink gave the local log.
func workerDayMax() int64 {
	if tcfg, err := workerTelemetryConfig(); err == nil {
		return tcfg.Local.MaxFileBytes
	}
	return fallbackDayMax
}

// configFault is what a worker says, and what it asks later, when its
// configuration did not load at its start (design §23.10): the notice,
// and whether the configuration loads now. The worker keeps running on
// the local log and says why its configured telemetry is not in use
// (pre-release review); when the configuration loads at a later reload
// (after `nagent migrate`, say), a worker under launchd starts again on
// it. Both are empty for a configuration that loaded: such a worker is
// never asked, and a reload does not restart it.
func configFault(cfgErr error) (notice string, loads func() bool) {
	if cfgErr == nil {
		return "", nil
	}
	return "the configuration does not load, so only the local log is written: " + cfgErr.Error(),
		func() bool { _, err := workerTelemetryConfig(); return err == nil }
}

// workerSaid keeps what the worker's telemetry said of itself. A
// session shows these on its terminal; a worker has none, and with
// nothing kept a worker whose Cloud Logging could not be built at its
// start wrote none for its whole life without a word.
type workerSaid struct {
	out io.Writer
	mu  sync.Mutex
	all []string
}

func (w *workerSaid) say(msg string) {
	// Telemetry's words are a session's ("for this session"): the
	// worker's sink lives as long as the worker does.
	msg = strings.ReplaceAll(msg, "for this session", "until the worker starts again (`nagent worker stop`, then `nagent worker resume`)")
	w.mu.Lock()
	w.all = append(w.all, msg)
	w.mu.Unlock()
	fmt.Fprintln(w.out, msg)
}

func (w *workerSaid) notices() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.all...)
}

// workerSink is the worker's telemetry, configured like a session's; a
// config that does not load still keeps the local log (as import does),
// and the reason is returned so the worker can say so. warn takes what
// telemetry says of itself, at the start and later; nil drops it, for a
// command that only records.
func workerSink(warn func(string)) (*telemetry.Sink, error) {
	if warn == nil {
		warn = func(string) {}
	}
	tcfg, cfgErr := workerTelemetryConfig()
	if cfgErr != nil {
		tcfg = telemetry.Config{}
		if root, err := statedir.Root(); err == nil {
			tcfg.Local = telemetry.LocalConfig{Enabled: true, Dir: telemetryDir(root), MaxFileBytes: fallbackDayMax, RetainDays: 30}
		}
	}
	sink, err := telemetry.New(context.Background(), tcfg, telemetry.Resource{Version: appVersion}, session.NewID(), warn)
	if err != nil {
		return nil, cfgErr
	}
	return sink, cfgErr
}

// sleptBetween reports whether the kernel's last sleep began between
// from and to (design §10.4; S2 reads kern.sleeptime).
func sleptBetween(from, to time.Time) bool {
	t, ok := kernTime("kern.sleeptime")
	return ok && !t.Before(from.Add(-time.Minute)) && !t.After(to)
}

// wokeRecently reports a wake within the last minute (kern.waketime): a
// worker started then waits the wake gate (S6).
func wokeRecently() bool {
	t, ok := kernTime("kern.waketime")
	return ok && time.Since(t) < time.Minute
}

// kernTime reads a kernel timeval such as kern.sleeptime.
func kernTime(name string) (time.Time, bool) {
	cmd := exec.Command("/usr/sbin/sysctl", "-n", name)
	cmd.Env = sandbox.ChildEnv(os.Environ())
	out, _, err := bounded.CombinedOutput(cmd, 256)
	if err != nil {
		return time.Time{}, false
	}
	return parseKernTime(string(out))
}

func parseKernTime(out string) (time.Time, bool) {
	i := strings.Index(out, "sec = ")
	if i < 0 {
		return time.Time{}, false
	}
	rest := out[i+len("sec = "):]
	if j := strings.IndexAny(rest, ", }"); j >= 0 {
		rest = rest[:j]
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
	if err != nil || sec == 0 {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), true
}

func runWorkerPreflight(cmd *cobra.Command, _ []string) error {
	dirs := flagPreflightDirs
	if len(dirs) == 0 {
		var err error
		if dirs, err = preflightDirs(); err != nil {
			return err
		}
	}
	report := flagPreflightReport
	if report == "" {
		preflightNotify(cmd.Context(), cmd.OutOrStdout(), workerNotifier("", nil))
		// Typed by hand: run the same one-shot launchd job install runs.
		// Listed from the terminal, the answer would be the terminal
		// app's, not nagent's (pre-release review).
		if len(dirs) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "preflight: no directories to list yet (no [directories] and no runbook set)")
			return nil
		}
		dir, err := workerDir()
		if err != nil {
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runPreflightJob(ctx, cmd.OutOrStdout(), worker.StablePath(exe), dir, dirs)
	}
	return worker.Preflight(dirs, report)
}

func okOr(err error) string {
	if err != nil {
		return err.Error()
	}
	return "ok"
}

// preflightDirs is what the worker and its children use: the
// [directories] roots, and the runbook set's directory with each
// runbook's project, add_dirs and read_dirs (design §11.12).
func preflightDirs() ([]string, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	return workerDirs(cfg, path), nil
}

// workerDirs is the list preflight and install both ask macOS about.
func workerDirs(cfg *config.Config, path string) []string {
	w, r := cfg.Directories.Paths()
	dirs := append(w, r...)
	if _, err := os.Lstat(cfg.Worker.RunbooksDir()); cfg.Worker.Runbooks != "" || err == nil {
		dirs = append(dirs, cfg.Worker.RunbooksDir())
		if set, err := runbook.Load(cfg.Worker.RunbooksDir(), runbookEnv(cfg, path)); err == nil {
			for _, rb := range set.Runbooks {
				dirs = append(dirs, rb.Project)
				dirs = append(dirs, rb.AddDirs...)
				dirs = append(dirs, rb.ReadDirs...)
			}
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func runWorkerInstall(cmd *cobra.Command, _ []string) error {
	out := cmd.OutOrStdout()
	dir, err := workerDir()
	if err != nil {
		return err
	}
	path, err := config.DefaultPath()
	if err != nil {
		return err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return fmt.Errorf("the worker runs on %s, which does not load: %w", path, err)
	}
	// The runbook set as the worker will load it: an invalid one would
	// start nothing, and its runbooks' directories could not be asked
	// about now (design §14.9; first pre-release pass of addendum B, M1).
	set, err := workerSet(cfg, path)
	if err != nil && !errors.Is(err, errNoRunbooks) {
		return fmt.Errorf("the runbook set does not load as the worker will load it, so the worker would start nothing: %w — `nagent worker runbooks` lists the problems; fix them, then run `nagent worker install` again", err)
	}
	if set != nil {
		writeNeverStarting(out, set)
		if n := len(set.Unconfirmed()); n > 0 {
			fmt.Fprintf(out, "note: %d runbook(s) are unconfirmed: the worker holds their runs, and their tasks cannot be approved, until each is confirmed — `nagent worker runbooks` names them, and `nagent worker runbooks confirm <name>` confirms one\n", n)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	program := worker.StablePath(exe)

	login, err := worker.CaptureLoginEnv(cmd.Context(), os.Getenv("SHELL"))
	if err != nil {
		fmt.Fprintf(out, "note: the login shell's environment could not be read (%v); only [worker].env is used\n", err)
	}
	env, err := worker.MergeEnv(login, cfg.Worker.Env)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "program: %s\n", program)
	for _, k := range worker.EnvAllowlist {
		if v, ok := env[k]; ok {
			fmt.Fprintf(out, "env: %s=%s\n", k, v)
		}
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := worker.WriteDesired(dir, worker.Running, time.Now()); err != nil {
		return err
	}
	plistPath, err := worker.PlistPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return err
	}
	spec := worker.PlistSpec{Program: program, Env: env, StdoutPath: filepath.Join(dir, "worker.out"), StderrPath: filepath.Join(dir, "worker.err")}
	// Through workerLaunchd, which tests replace: no test reaches the
	// launchd of the machine it runs on.
	l := workerLaunchd()
	svc, err := l.Print()
	if err != nil {
		return fmt.Errorf("launchd could not be asked about the worker (%w); run `nagent worker install` again", err)
	}
	if svc.Registered {
		if err := l.Bootout(); err != nil {
			return fmt.Errorf("the registered worker could not be removed first (%w); remove it with `launchctl bootout gui/%d/%s`, then run `nagent worker install` again", err, os.Getuid(), worker.Label)
		}
		if !waitUnregistered(l) {
			return fmt.Errorf("launchd is still removing the previous worker; run `nagent worker install` again in a moment")
		}
	}
	if err := os.WriteFile(plistPath, worker.RenderPlist(spec), 0o644); err != nil {
		return err
	}
	if err := l.Bootstrap(plistPath); err != nil {
		return fmt.Errorf("%w — the plist is at %s; run `nagent worker install` again, or `nagent worker uninstall` to remove it", err, plistPath)
	}
	fmt.Fprintf(out, "registered with launchd: %s\n", plistPath)

	// The same list as preflight: the [directories] roots, the runbook
	// set and each runbook's directories (design §11.12).
	if dirs := workerDirs(cfg, path); len(dirs) > 0 {
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := runPreflightJob(ctx, out, program, dir, dirs); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(out, "preflight: no directories to list yet (no [directories] and no runbook set)")
	}
	fmt.Fprintln(out, "installed — `nagent worker status` shows it")
	return nil
}

// waitUnregistered waits a few seconds for launchd to finish removing a
// job, so the next bootstrap does not fail on a half-removed one.
func waitUnregistered(l worker.Launchd) bool {
	for i := 0; i < 20; i++ {
		if svc, err := l.Print(); err == nil && !svc.Registered {
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

// runPreflightJob starts preflight as a one-shot launchd job, so the
// access dialogs name nagent and come up while the operator is here
// (design §10.7), waits up to PreflightWait, and removes the job.
func runPreflightJob(ctx context.Context, out io.Writer, program, dir string, dirs []string) error {
	report := filepath.Join(dir, "preflight.jsonl")
	plist := filepath.Join(dir, "preflight.plist")
	_ = os.Remove(report)
	if err := os.WriteFile(plist, worker.RenderPreflightPlist(program, report, dirs), 0o600); err != nil {
		return fmt.Errorf("preflight: %w", err)
	}
	l := worker.Launchctl{UID: os.Getuid(), Label: worker.PreflightLabel}
	// Whatever happens below — an interrupt included — the one-shot job
	// and its plist are removed (pre-release review).
	defer removePreflightJob(l, plist)
	_ = l.Bootout()
	fmt.Fprintf(out, "preflight: listing %d director(ies) under launchd — answer any access dialog now\n", len(dirs))
	if err := l.Bootstrap(plist); err != nil {
		return fmt.Errorf("preflight: %w — run `nagent worker preflight` to try again", err)
	}
	interrupted, endedEarly := false, ""
	deadline := time.Now().Add(worker.PreflightWait)
	for time.Now().Before(deadline) {
		if res, _ := worker.ReadPreflightReport(report); len(res) == len(dirs) {
			break
		}
		// A job that ended before writing every line will not write more:
		// say so instead of blaming an access dialog.
		if svc, err := l.Print(); err == nil && svc.Registered && svc.PID == 0 && svc.Runs > 0 {
			if res, _ := worker.ReadPreflightReport(report); len(res) < len(dirs) {
				endedEarly = orNoneStr(svc.LastExit)
				break
			}
		}
		select {
		case <-ctx.Done():
			interrupted = true
			deadline = time.Now()
		case <-time.After(500 * time.Millisecond):
		}
	}
	res, _ := worker.ReadPreflightReport(report)
	home, _ := os.UserHomeDir()
	for _, r := range res {
		fmt.Fprintf(out, "preflight: %s: %s (%s)\n", r.Dir, okOr(errOf(r.Error)), r.Took)
		if strings.Contains(r.Error, "operation not permitted") {
			fmt.Fprintln(out, "  "+worker.DeniedHint(r.Dir, home))
		}
	}
	switch {
	case len(res) == len(dirs):
	case interrupted:
		return fmt.Errorf("preflight interrupted at %s; the job was removed — run `nagent worker preflight` to try again", dirs[len(res)])
	case endedEarly != "":
		return fmt.Errorf("the preflight job ended early (last exit: %s) at %s; see %s and run `nagent worker preflight` again", endedEarly, dirs[len(res)], filepath.Join(dir, "worker.err"))
	default:
		fmt.Fprintf(out, "preflight: stopped at %s for %s, probably on an access dialog nobody answered; the job was removed — run `nagent worker preflight` to try again\n", dirs[len(res)], worker.PreflightWait)
	}
	return nil
}

func removePreflightJob(l worker.Launchctl, plist string) {
	_ = l.Bootout()
	_ = os.Remove(plist)
}

func orNoneStr(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func errOf(s string) error {
	if s == "" {
		return nil
	}
	return errors.New(s)
}

func runWorkerUninstall(cmd *cobra.Command, _ []string) error {
	var left error
	out := cmd.OutOrStdout()
	l := worker.Launchctl{UID: os.Getuid()}
	svc, err := l.Print()
	if err != nil {
		return fmt.Errorf("launchd could not be asked about the worker (%w); nothing was removed — run `nagent worker uninstall` again", err)
	}
	if svc.Registered {
		if err := l.Bootout(); err != nil {
			return fmt.Errorf("%w — remove it by hand: `launchctl bootout gui/%d/%s`, then `nagent worker uninstall`", err, os.Getuid(), worker.Label)
		}
		fmt.Fprintln(out, "removed from launchd")
	} else {
		fmt.Fprintln(out, "not registered with launchd")
	}
	if p, err := worker.PlistPath(); err == nil {
		if err := os.Remove(p); err == nil {
			fmt.Fprintf(out, "removed %s\n", p)
		}
	}
	if dir, err := workerDir(); err == nil {
		removePreflightJob(worker.Launchctl{UID: os.Getuid(), Label: worker.PreflightLabel}, filepath.Join(dir, "preflight.plist"))
		fmt.Fprintf(out, "kept the worker's state in %s\n", dir)
		// The worker launchd ran may still be ending its children.
		wait := time.Duration(0)
		if svc.Registered {
			wait = worker.StopWait
		}
		left = dropLeftCalls(out, dir, wait)
	}
	fmt.Fprintln(out, "access-dialog answers given to nagent stay with macOS; tccutil cannot remove them per program")
	return left
}

// dropLeftCalls ends the calls from outside that still wait, once no
// worker runs, so an install later does not start them (design §29.7). It
// waits up to wait for the worker that was just removed to let its lock
// go; a lock it cannot take is an error, as the calls are still there.
func dropLeftCalls(out io.Writer, dir string, wait time.Duration) error {
	if !worker.CallsLeft(dir) {
		return nil
	}
	const again = "the calls from outside that wait were not dropped, and an install later may start them — stop that worker, then run `nagent worker uninstall` again"
	deadline := time.Now().Add(wait)
	lock, holder, err := worker.AcquireLock(dir)
	for errors.Is(err, worker.ErrLocked) && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
		lock, holder, err = worker.AcquireLock(dir)
	}
	if errors.Is(err, worker.ErrLocked) {
		return fmt.Errorf("a worker still runs (pid %d): %s", holder.PID, again)
	}
	if err != nil {
		return fmt.Errorf("the calls from outside that wait were not dropped, and an install later may start them: %w", err)
	}
	defer lock.Release()
	led, err := ledger.Open(filepath.Join(dir, "ledger"))
	if err != nil {
		return fmt.Errorf("the calls from outside that wait were not dropped, and an install later may start them: %w", err)
	}
	sink, _ := workerSink(nil)
	defer sink.Shutdown()
	if n := worker.DropLeftCalls(dir, led, runSink{s: sink}, time.Now); n > 0 {
		fmt.Fprintf(out, "dropped %d call(s) from outside that waited; what is in the ledger stays\n", n)
	}
	return nil
}

// workerNotifier is the worker's notifier (design §16.4): [worker.notify]
// from the machine's configuration only, the configuration directory its
// command starts in, and the operator's language. A configuration
// that does not load leaves Notification Center on and no command.
func workerNotifier(dir string, events worker.NotifyEvents) *worker.Notifier {
	n := &worker.Notifier{Dir: dir, Desktop: true, Events: events}
	lang := uitext.Resolve("auto", os.Getenv)
	if path, err := config.DefaultPath(); err == nil {
		n.Guarded = filepath.Dir(path)
		if cfg, err := config.Load(path); err == nil {
			n.Desktop, n.Command = cfg.Worker.Notify.DesktopOn(), cfg.Worker.Notify.Command
			lang = uitext.Resolve(cfg.TUI.Language, os.Getenv)
		}
	}
	m := uitext.For(lang)
	n.Lang = string(lang)
	n.Text = func(x worker.Notice) worker.NoticeText { return noticeText(m, x) }
	return n
}

// noticeText is a notice in the operator's words: fixed text around the
// notice's closed vocabulary, and the command to type next (design
// §16.4). The overturning command is never one of them (J11).
func noticeText(m *uitext.Messages, x worker.Notice) worker.NoticeText {
	t := worker.NoticeText{Title: m.NotifyTitle}
	show := fmt.Sprintf(m.NotifyNextShowFmt, x.ID)
	switch x.Kind {
	case worker.NotifyBreaker:
		t.Text, t.Next = fmt.Sprintf(m.NotifyBreakerFmt, x.Runbook, x.Reason), m.NotifyNextBreaker
	case worker.NotifyBudget:
		t.Next = m.NotifyNextBudget
		switch x.Budget {
		case "runs":
			t.Text = m.NotifyBudgetRuns
		case "intake":
			// /runbook budget does not change daily_intake.
			t.Text, t.Next = m.NotifyBudgetIntake, m.NotifyNextBudgetIntake
		default:
			t.Text = m.NotifyBudgetTokens
		}
	case worker.NotifyIntakeRejected:
		t.Text, t.Next = fmt.Sprintf(m.NotifyIntakeRejectedFmt, x.ID, x.Runbook), show
	case worker.NotifyEvaluatorUnavailable:
		t.Text, t.Next = fmt.Sprintf(m.NotifyEvaluatorUnavailableFmt, x.ID, x.Runbook), show
	case worker.NotifyNeverStarts:
		t.Text, t.Next = fmt.Sprintf(m.NotifyNeverStartsFmt, x.ID, x.Runbook), fmt.Sprintf(m.NotifyNextNeverStartsFmt, x.ID)
	default:
		t.Text, t.Next = fmt.Sprintf(m.NotifyFailedFmt, x.ID, x.Runbook, x.Reason), show
	}
	if x.Count > 1 {
		t.Text += " " + fmt.Sprintf(m.NotifyMoreFmt, x.Count-1)
	}
	return t
}

// preflightNotify shows a test notification when Notification Center is
// in use, and says whether the notification command would be used
// (design §16.4, J21).
func preflightNotify(ctx context.Context, out io.Writer, n *worker.Notifier) {
	if ctx == nil {
		ctx = context.Background()
	}
	if n.Desktop {
		m := uitext.For(uitext.Lang(n.Lang))
		if err := n.Test(ctx, worker.NoticeText{Title: m.NotifyTitle, Text: m.NotifyTest}); err != nil {
			fmt.Fprintf(out, "notification: the test notification could not be shown: %v\n", err)
		} else {
			fmt.Fprintln(out, "notification: a test notification was shown under Script Editor's name; if no banner appeared, allow notifications for Script Editor in System Settings > Notifications")
		}
	} else {
		fmt.Fprintln(out, "notification: Notification Center is off ([worker.notify] desktop = false)")
	}
	if len(n.Command) > 0 {
		// Where it lives is the operator's, as with hooks and MCP
		// commands (design §17.2).
		fmt.Fprintf(out, "notification: the command %s is used; keep it in nagent's configuration directory, not where a model can write\n", n.Command[0])
	}
}
