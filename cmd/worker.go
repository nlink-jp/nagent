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
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/nlink-jp/nagent/internal/telemetry"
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
logged in; it decides its schedule itself and starts runbooks on their
triggers (runbooks arrive in a later release).

  nagent worker install     register it with launchd and start it
  nagent worker status      what it is doing, and what to type next
  nagent worker pause       no new fires; running work finishes
  nagent worker resume      fires again (starts it when it is not running)
  nagent worker stop        end it, and keep it ended
  nagent worker uninstall   remove it from launchd`,
	SilenceUsage: true,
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
	pause := &cobra.Command{Use: "pause", Short: "Start no new fires; running work finishes", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerControl("pause")}
	resume := &cobra.Command{Use: "resume", Short: "Fire again, starting the worker if it is not running", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerControl("resume")}
	stop := &cobra.Command{Use: "stop", Short: "End the worker and keep it ended", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerControl("stop")}
	preflight := &cobra.Command{Use: "preflight", Short: "List the worker's directories so access dialogs come up now", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerPreflight}
	preflight.Flags().StringArrayVar(&flagPreflightDirs, "dir", nil, "a directory to list (repeatable; default: the [directories] roots)")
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

func workerController(dir string) *worker.Controller {
	return &worker.Controller{Dir: dir, Launchd: worker.Launchctl{UID: os.Getuid()},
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
	dir, err := workerDir()
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, workerController(dir).Status().String())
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

// recentWorkerEvents reads the last worker and trigger events from the
// local telemetry log (design §10.3): today's file and yesterday's.
func recentWorkerEvents(dir string, n int) []string {
	var lines []string
	now := time.Now()
	for _, day := range []time.Time{now.AddDate(0, 0, -1), now} {
		f, err := os.Open(filepath.Join(dir, day.Format("2006-01-02")+".jsonl"))
		if err != nil {
			continue
		}
		sc := bounded.Scanner(f, 64<<10, 1<<20)
		for sc.Scan() {
			l := sc.Text()
			if strings.Contains(l, `"event":"worker.state"`) || strings.Contains(l, `"event":"trigger.`) {
				lines = append(lines, summarizeWorkerEvent(l))
			}
		}
		_ = f.Close()
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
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
		return fmt.Sprintf("%s  fired %s (%s)", t, a("schedule"), a("outcome"))
	case "trigger.missed":
		return fmt.Sprintf("%s  missed %s ×%s (%s)", t, a("schedule"), a("count"), a("reason"))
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
	sink := workerSink()
	defer sink.Shutdown()
	exe, _ := os.Executable()
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGUSR1)
	defer signal.Stop(sig)
	r := &worker.Runner{
		Dir: dir, Version: rootCmd.Version, Loc: time.Local, Dispatch: worker.Recorder{},
		Events: sinkEvents{sink}, UnderLaunchd: underLaunchd, Binary: worker.StablePath(exe),
		Slept: sleptBetween, WokeRecently: wokeRecently, Signals: sig, Out: cmd.ErrOrStderr(),
	}
	code := r.Run(context.Background())
	if code != worker.ExitStopped {
		sink.Shutdown()
		os.Exit(code)
	}
	return nil
}

// sinkEvents reports the worker's events to telemetry.
type sinkEvents struct{ s *telemetry.Sink }

func (e sinkEvents) WorkerState(from, to, reason, version string) {
	e.s.WorkerState(from, to, reason, version)
}
func (e sinkEvents) TriggerFired(f worker.Fire) {
	e.s.TriggerFired(f.Kind, f.Schedule, "", f.Scheduled, f.At, int64(f.Late/time.Second), f.Outcome)
}
func (e sinkEvents) TriggerMissed(m worker.Missed) {
	e.s.TriggerMissed(m.Kind, m.Schedule, m.Count, m.From, m.To, m.Reason)
}

// workerSink is the worker's telemetry, configured like a session's; a
// config that does not load still keeps the local log (as import does).
func workerSink() *telemetry.Sink {
	tcfg, loaded := telemetry.Config{}, false
	if path, err := config.DefaultPath(); err == nil {
		if cfg, err := config.Load(path); err == nil {
			if c, err := telemetryConfig(cfg); err == nil {
				tcfg, loaded = c, true
			}
		}
	}
	if !loaded {
		if root, err := statedir.Root(); err == nil {
			tcfg.Local = telemetry.LocalConfig{Enabled: true, Dir: telemetryDir(root), MaxFileBytes: 16 << 20, RetainDays: 30}
		}
	}
	sink, err := telemetry.New(context.Background(), tcfg, telemetry.Resource{Version: rootCmd.Version}, session.NewID(), func(string) {})
	if err != nil {
		return nil
	}
	return sink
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
		// Run by hand: list here, so the dialogs name the program it runs
		// under; the attended grant for the worker is install's job.
		for _, d := range dirs {
			t0 := time.Now()
			err := worker.Preflight([]string{d}, os.DevNull)
			fmt.Fprintf(cmd.OutOrStdout(), "%s: %s (%s)\n", d, okOr(err), time.Since(t0).Round(time.Millisecond))
		}
		return nil
	}
	return worker.Preflight(dirs, report)
}

func okOr(err error) string {
	if err != nil {
		return err.Error()
	}
	return "ok"
}

// preflightDirs is what the worker will use in step 1: the [directories]
// roots. Step 2 adds the runbook set's directory and its projects.
func preflightDirs() ([]string, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	w, r := cfg.Directories.Paths()
	return append(w, r...), nil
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
	l := worker.Launchctl{UID: os.Getuid()}
	if svc, err := l.Print(); err == nil && svc.Registered {
		_ = l.Bootout()
	}
	if err := os.WriteFile(plistPath, worker.RenderPlist(spec), 0o644); err != nil {
		return err
	}
	if err := l.Bootstrap(plistPath); err != nil {
		return err
	}
	fmt.Fprintf(out, "registered with launchd: %s\n", plistPath)

	w, r := cfg.Directories.Paths()
	if dirs := append(w, r...); len(dirs) > 0 {
		runPreflightJob(cmd.Context(), out, program, dir, dirs)
	} else {
		fmt.Fprintln(out, "preflight: no directories to list yet ([directories] is empty)")
	}
	fmt.Fprintln(out, "installed — `nagent worker status` shows it")
	return nil
}

// runPreflightJob starts preflight as a one-shot launchd job, so the
// access dialogs name nagent and come up while the operator is here
// (design §10.7), waits up to PreflightWait, and removes the job.
func runPreflightJob(ctx context.Context, out io.Writer, program, dir string, dirs []string) {
	report := filepath.Join(dir, "preflight.jsonl")
	plist := filepath.Join(dir, "preflight.plist")
	_ = os.Remove(report)
	if err := os.WriteFile(plist, worker.RenderPreflightPlist(program, report, dirs), 0o600); err != nil {
		fmt.Fprintf(out, "preflight: %v\n", err)
		return
	}
	l := worker.Launchctl{UID: os.Getuid(), Label: worker.PreflightLabel}
	_ = l.Bootout()
	fmt.Fprintf(out, "preflight: listing %d director(ies) under launchd — answer any access dialog now\n", len(dirs))
	if err := l.Bootstrap(plist); err != nil {
		fmt.Fprintf(out, "preflight: %v\n", err)
		return
	}
	deadline := time.Now().Add(worker.PreflightWait)
	for time.Now().Before(deadline) {
		if res, _ := worker.ReadPreflightReport(report); len(res) == len(dirs) {
			break
		}
		select {
		case <-ctx.Done():
			deadline = time.Now()
		case <-time.After(500 * time.Millisecond):
		}
	}
	_ = l.Bootout()
	_ = os.Remove(plist)
	res, _ := worker.ReadPreflightReport(report)
	for _, r := range res {
		fmt.Fprintf(out, "preflight: %s: %s (%s)\n", r.Dir, okOr(errOf(r.Error)), r.Took)
	}
	if len(res) < len(dirs) {
		fmt.Fprintf(out, "preflight: stopped at %s, waiting for an access dialog; the job was removed — run `nagent worker install` again to retry\n", dirs[len(res)])
	}
}

func errOf(s string) error {
	if s == "" {
		return nil
	}
	return errors.New(s)
}

func runWorkerUninstall(cmd *cobra.Command, _ []string) error {
	out := cmd.OutOrStdout()
	l := worker.Launchctl{UID: os.Getuid()}
	if svc, err := l.Print(); err == nil && svc.Registered {
		if err := l.Bootout(); err != nil {
			return err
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
		fmt.Fprintf(out, "kept the worker's state in %s\n", dir)
	}
	fmt.Fprintln(out, "access-dialog answers given to nagent stay with macOS; tccutil cannot remove them per program")
	return nil
}
