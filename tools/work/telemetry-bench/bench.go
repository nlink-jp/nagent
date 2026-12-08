package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/statedir"
)

//go:embed prompts/*.txt
var promptFS embed.FS

// The fixture's Go files carry a .txt suffix so that nagent's own module
// does not build them; the copy drops it (copyFixture).
//
//go:embed all:fixture
var fixtureFS embed.FS

// projectName is joined to the working directory to name the project the
// copied usage records are filed under (as intakemeasure does).
const projectName = "telemetry-bench"

type options struct {
	a, b, config, configA, mcp, agentReport string
	runs, maxCalls, callTokens              int
	yes                                     bool
	timeout                                 time.Duration
}

func parseFlags(args []string, errOut io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("telemetry-bench", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.StringVar(&o.a, "a", "", "the first nagent binary (required)")
	fs.StringVar(&o.b, "b", "", "the second nagent binary (required)")
	fs.StringVar(&o.config, "config", "", "the configuration both run with; it decides the models (required)")
	fs.StringVar(&o.configA, "config-a", "", "the configuration A runs with instead, for an A that cannot read -config: nagent v0.11.0 and earlier read the model settings from config.toml itself. The estimate is made from -config; keeping the two on the same models is yours to do")
	fs.StringVar(&o.mcp, "mcp", "off", "the children's MCP servers: off or on")
	fs.IntVar(&o.runs, "runs", 1, "how many times each prompt runs on each binary")
	fs.IntVar(&o.maxCalls, "max-calls", 0, "no further run starts once the runs so far made this many main calls (required)")
	fs.IntVar(&o.callTokens, "call-tokens", 0, "your estimate of one main call's input tokens, for the estimate (required)")
	fs.BoolVar(&o.yes, "yes", false, "run; without it the estimate is printed and nothing runs")
	fs.StringVar(&o.agentReport, "agent-report", "agent-report", "the agent-report binary (v0.5.0 or later)")
	fs.DurationVar(&o.timeout, "timeout", 10*time.Minute, "the most one run may take")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if o.a == "" || o.b == "" || o.config == "" {
		return o, errors.New("-a, -b and -config are required")
	}
	if o.maxCalls <= 0 || o.callTokens <= 0 {
		return o, errors.New("-max-calls and -call-tokens are required: they bound the run and make its estimate")
	}
	if o.mcp != "off" && o.mcp != "on" {
		return o, fmt.Errorf("-mcp is off or on, not %q", o.mcp)
	}
	if o.runs < 1 || o.timeout <= 0 {
		return o, errors.New("-runs and -timeout must be positive")
	}
	// The children run in the project copy: every path they are given
	// is made absolute here.
	paths := []*string{&o.a, &o.b, &o.config}
	if o.configA != "" {
		paths = append(paths, &o.configA)
	}
	for _, p := range paths {
		abs, err := filepath.Abs(*p)
		if err != nil {
			return o, err
		}
		if st, err := os.Stat(abs); err != nil || st.IsDir() {
			return o, fmt.Errorf("%s is not a file", *p)
		}
		*p = abs
	}
	return o, nil
}

// configFor is the configuration the binary labelled A or B runs with:
// -config, or -config-a for A when it is given. The two versions on
// either side of the model settings file cannot read one file (design
// §23.11), so the older one is handed its own.
func (o options) configFor(label string) string {
	if label == "A" && o.configA != "" {
		return o.configA
	}
	return o.config
}

type prompt struct{ name, text string }

func loadPrompts() ([]prompt, error) {
	names, err := fs.Glob(promptFS, "prompts/*.txt")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []prompt
	for _, n := range names {
		b, err := promptFS.ReadFile(n)
		if err != nil {
			return nil, err
		}
		out = append(out, prompt{name: strings.TrimSuffix(path.Base(n), ".txt"), text: strings.TrimSpace(string(b))})
	}
	if len(out) == 0 {
		return nil, errors.New("no prompts are built in")
	}
	return out, nil
}

// copyFixture writes the fixture project under dst, dropping the .txt
// suffix the embedded Go files carry.
func copyFixture(dst string) error {
	return fs.WalkDir(fixtureFS, "fixture", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, "fixture"), "/")
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := fixtureFS.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(strings.TrimSuffix(target, ".txt"), b, 0o644)
	})
}

// planInfo is what the configuration tells the operator before a run.
type planInfo struct {
	uses     []string // "main: local (openai) model"
	remote   []string // remote audit destinations that are on
	maxTurns int
}

func readConfig(path string) (planInfo, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return planInfo{}, err
	}
	var info planInfo
	for _, p := range []backend.Purpose{backend.Main, backend.Risk, backend.Summary, backend.Librarian} {
		u := cfg.Uses.Get(p)
		info.uses = append(info.uses, fmt.Sprintf("%s: %s (%s) %s", p, u.Profile.Name, u.Profile.Kind, u.Model))
	}
	if cfg.Telemetry.OTLP.Enabled {
		info.remote = append(info.remote, "otlp")
	}
	if cfg.Telemetry.CloudLogging.Enabled {
		info.remote = append(info.remote, "cloud_logging")
	}
	info.maxTurns = cfg.Agent.MaxTurns
	return info, nil
}

type runSpec struct {
	n      int    // 1-based, the order they run in
	label  string // "A" or "B"
	bin    string
	prompt prompt
}

// schedule lays the runs out: each prompt on both binaries, the one going
// first taking turns from prompt to prompt and from repetition to
// repetition, so that neither binary has the earlier hour of the day
// to itself.
func schedule(o options, prompts []prompt) []runSpec {
	var out []runSpec
	k := 0
	for rep := 0; rep < o.runs; rep++ {
		for _, p := range prompts {
			pair := []runSpec{{label: "A", bin: o.a, prompt: p}, {label: "B", bin: o.b, prompt: p}}
			if k%2 == 1 {
				pair[0], pair[1] = pair[1], pair[0]
			}
			out = append(out, pair...)
			k++
		}
	}
	for i := range out {
		out[i].n = i + 1
	}
	return out
}

func writePlan(w io.Writer, o options, info planInfo, prompts []prompt, runs []runSpec, records string) {
	perRun := agent.RoundCapMultiplier * info.maxTurns
	fmt.Fprintln(w, "telemetry-bench — what this run would do")
	fmt.Fprintf(w, "  A           %s\n  B           %s\n  config      %s\n", o.a, o.b, o.config)
	if o.configA != "" {
		fmt.Fprintf(w, "  config (A)  %s — A runs with this one. It is not read here: the models below are -config's, and the two are yours to keep on the same ones\n", o.configA)
	}
	fmt.Fprintf(w, "  models      %s\n", strings.Join(info.uses, "; "))
	if len(info.remote) == 0 {
		fmt.Fprintln(w, "  remote      none: the children's audit events stay on this machine")
	} else {
		fmt.Fprintf(w, "  remote      the children's audit events also go to: %s\n", strings.Join(info.remote, ", "))
	}
	if o.mcp == "on" {
		fmt.Fprintln(w, "  mcp         on — an MCP server may keep a state directory of its own; the bench did not make it and does not remove it")
	} else {
		fmt.Fprintln(w, "  mcp         off")
	}
	fmt.Fprintf(w, "  runs        %d prompts × 2 binaries × %d runs each = %d, each read-only (-p), A and B taking turns\n", len(prompts), o.runs, len(runs))
	for _, p := range prompts {
		fmt.Fprintf(w, "                %s: %s\n", p.name, p.text)
	}
	fmt.Fprintf(w, "  main calls  no run starts once %d are made; one run can make up to %d × max_turns %d = %d, so at most %d\n",
		o.maxCalls, agent.RoundCapMultiplier, info.maxTurns, perRun, o.maxCalls-1+perRun)
	fmt.Fprintln(w, "  not counted the risk evaluations, the summaries and the file-search agent's own calls are not in -max-calls")
	worst := o.maxCalls - 1 + perRun
	fmt.Fprintf(w, "  tokens      about %d main calls × %d input tokens (your -call-tokens) = %d input tokens; at most %d × %d = %d\n",
		o.maxCalls, o.callTokens, o.maxCalls*o.callTokens, worst, o.callTokens, worst*o.callTokens)
	fmt.Fprintln(w, "              the calls not counted above are spent on top of these figures")
	fmt.Fprintf(w, "  records     the children's usage records are copied to %s for gem-usage-lens\n", records)
}

// transcript is what the bench reads from one session file.
type transcript struct {
	version      string
	usage        []session.UsageRecord
	compositions []session.PromptComposition
}

// readTranscripts reads every .jsonl under dir as a session transcript.
func readTranscripts(dir string) ([]transcript, error) {
	var out []transcript
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && p == dir {
				return fs.SkipAll
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
			return nil
		}
		t, err := readTranscript(p)
		if err != nil {
			return err
		}
		out = append(out, t)
		return nil
	})
	return out, err
}

func countMain(ts []transcript) int {
	n := 0
	for _, t := range ts {
		for _, u := range t.usage {
			if u.Source == session.UsageMain {
				n++
			}
		}
	}
	return n
}

type runResult struct {
	spec  runSpec
	ts    []transcript
	main  int
	err   error
	moved bool
}

func bench(ctx context.Context, o options, out io.Writer) error {
	if names := ownEnvSet(os.Getenv); len(names) > 0 {
		return fmt.Errorf("unset %s: the children are not given the runtime's own variables (sandbox.ChildEnv), "+
			"so they run from -config alone, and the estimate would read them", strings.Join(names, ", "))
	}
	prompts, err := loadPrompts()
	if err != nil {
		return err
	}
	info, err := readConfig(o.config)
	if err != nil {
		return fmt.Errorf("the configuration: %w", err)
	}
	runs := schedule(o, prompts)
	realDir, err := session.DefaultDir()
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	records := fmt.Sprintf("%s (project %s)", realDir, filepath.Join(wd, projectName))
	writePlan(out, o, info, prompts, runs, records)
	if !o.yes {
		fmt.Fprintln(out, "\nNothing was run. Read the above; to run it, run the same command again with -yes.")
		return nil
	}

	dir, err := os.MkdirTemp("", "telemetry-bench-")
	if err != nil {
		return err
	}
	defer func() {
		// Only the directory MkdirTemp made, and everything under it.
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(out, "the bench directory could not be removed: %v\n", err)
		} else {
			fmt.Fprintln(out, "\nThe bench directory was removed.")
		}
	}()
	// The usage file is opened at the first record to copy: a bench that
	// spent nothing leaves no empty session file in the real root.
	var log *session.Logger
	logFailed := false
	copyUsage := func(u session.UsageRecord) {
		if log == nil && !logFailed {
			l, err := session.Open(realDir, filepath.Join(wd, projectName))
			if err != nil {
				// The spend would leave gem-usage-lens's watch: said, not silent.
				fmt.Fprintf(out, "warning: no usage record could be opened (%v); this run's spend is not recorded\n", err)
				logFailed = true
				return
			}
			log = l
		}
		if log != nil {
			_ = log.Log(session.KindUsage, u)
		}
	}
	defer func() {
		if log != nil {
			_ = log.Close()
		}
	}()
	reportDir := filepath.Join(dir, "report")
	if err := os.MkdirAll(reportDir, 0o700); err != nil {
		return err
	}

	fmt.Fprintln(out)
	var results []runResult
	total, stopped := 0, ""
	for _, r := range runs {
		if ctx.Err() != nil {
			stopped = "interrupted"
			break
		}
		if total >= o.maxCalls {
			stopped = fmt.Sprintf("-max-calls %d reached", o.maxCalls)
			break
		}
		res := runOne(ctx, o, dir, reportDir, r)
		for _, t := range res.ts {
			for _, u := range t.usage {
				copyUsage(u)
			}
		}
		total += res.main
		results = append(results, res)
		status := "ok"
		if res.err != nil {
			status = res.err.Error()
		}
		fmt.Fprintf(out, "run %d/%d  %s  %-10s  main calls %d (total %d of %d)  %s\n",
			r.n, len(runs), r.label, r.prompt.name, res.main, total, o.maxCalls, status)
	}
	if stopped != "" {
		fmt.Fprintf(out, "stopped before run %d: %s\n", len(results)+1, stopped)
	}

	fmt.Fprintln(out, "\n== agent-report --by-version ==")
	// After an interrupt the runs that finished are still reported: the
	// report gets a bound of its own, not the interrupted context.
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), reportTimeout)
	defer rcancel()
	cmd := exec.CommandContext(rctx, o.agentReport, "--runtime", "nagent", "--sessions-dir", reportDir, "--by-version")
	cmd.Env = sandbox.ChildEnv(os.Environ())
	cmd.Stdout = out
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(out, "agent-report failed (%v): %s\n(the report needs agent-report v0.5.0 or later; -agent-report names another binary)\n",
			err, strings.TrimSpace(stderr.String()))
	}

	fmt.Fprintln(out, "\n== the records of design §19, by binary ==")
	writeTally(out, results)
	return nil
}

// ownEnvSet names the runtime's own variables set in the bench's
// environment, NAGENT_STATE_DIR aside: that one says where the bench's
// own records go. The children are not given any of them, as the worker
// does not give them to its children (design §14.3), so a child runs
// from -config alone; with one set, the estimate, which reads the
// configuration in this environment, would not be what the children run.
// childGrace is how long a child asked to stop may take before it is
// killed; reportTimeout bounds agent-report.
const (
	childGrace    = 5 * time.Second
	reportTimeout = time.Minute
)

func ownEnvSet(getenv func(string) string) []string {
	var out []string
	for _, n := range sandbox.OwnEnvNames() {
		if n != statedir.EnvRoot && getenv(n) != "" {
			out = append(out, n)
		}
	}
	return out
}

// runOne runs one child in a directory of its own, then moves its session
// transcripts — and nothing else of its state root, the local audit log
// included — into the report tree. The child's environment is the
// bench's under the child-environment rule, with its own state root.
func runOne(ctx context.Context, o options, dir, reportDir string, r runSpec) runResult {
	res := runResult{spec: r}
	runDir := filepath.Join(dir, fmt.Sprintf("run-%d", r.n))
	state, project := filepath.Join(runDir, "state"), filepath.Join(runDir, "project")
	if err := os.MkdirAll(state, 0o700); err != nil {
		res.err = err
		return res
	}
	if err := copyFixture(project); err != nil {
		res.err = err
		return res
	}
	out, err := os.Create(filepath.Join(runDir, "output.txt"))
	if err != nil {
		res.err = err
		return res
	}
	defer func() { _ = out.Close() }()
	cctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, r.bin, "--config", o.configFor(r.label), "--read-only", "--mcp", o.mcp, "-p", r.prompt.text)
	cmd.Dir = project
	cmd.Env = append(sandbox.ChildEnv(os.Environ()), statedir.EnvRoot+"="+state)
	cmd.Stdout, cmd.Stderr = out, out
	// Over -timeout or on an interrupt the child is asked to stop as the
	// operator's Ctrl-C asks it, so it closes its session and its
	// transcript holds the calls it made; WaitDelay later it is killed.
	// It runs in a process group of its own, so the bench's SIGINT is the
	// only one it gets: a terminal's Ctrl-C also reaching it would take
	// two steps of nagent's interrupt ladder at once, and a second press
	// would end it without closing its session.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = childGrace
	if err := cmd.Run(); err != nil {
		res.err = err
		if cctx.Err() == context.DeadlineExceeded {
			res.err = fmt.Errorf("over -timeout %s", o.timeout)
		}
	}
	sessions := filepath.Join(state, "sessions")
	ts, err := readTranscripts(sessions)
	if err != nil && res.err == nil {
		res.err = err
	}
	res.ts, res.main = ts, countMain(ts)
	if _, err := os.Stat(sessions); err == nil {
		if err := os.Rename(sessions, filepath.Join(reportDir, fmt.Sprint(r.n))); err != nil && res.err == nil {
			res.err = err
		}
		res.moved = true
	}
	return res
}
