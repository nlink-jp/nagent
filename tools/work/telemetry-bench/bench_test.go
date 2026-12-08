package main

// The bench is tested with fakes (design §19.10): the test binary itself
// stands in for nagent — it writes a fixed transcript, a local audit log
// and a stray file into the state root it is given — and for agent-report,
// which lists the files it was handed.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/configtest"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/statedir"
)

func TestMain(m *testing.M) {
	if os.Getenv("BENCH_FAKE") == "1" {
		for _, a := range os.Args[1:] {
			switch a {
			case "-p":
				os.Exit(fakeNagent())
			case "--sessions-dir":
				os.Exit(fakeAgentReport())
			}
		}
		fmt.Fprintln(os.Stderr, "fake: called with", os.Args[1:])
		os.Exit(9)
	}
	os.Exit(m.Run())
}

func fakeLog(format string, a ...any) {
	f, err := os.OpenFile(os.Getenv("BENCH_FAKE_LOG"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		panic(err)
	}
	defer func() { _ = f.Close() }()
	fmt.Fprintf(f, format+"\n", a...)
}

func argAfter(flag string) string {
	for i, a := range os.Args {
		if a == flag && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return ""
}

// fakeNagent is nagent -p as the bench sees it: it refuses a call the
// bench must never make, then writes what a session writes.
func fakeNagent() int {
	// Ready for SIGINT before anything else, so a stop that comes early
	// is not taken for Go's default (pre-release review).
	stop := make(chan os.Signal, 1)
	if os.Getenv("BENCH_FAKE_HANG") == "1" {
		signal.Notify(stop, os.Interrupt)
	}
	label := strings.TrimPrefix(filepath.Base(os.Args[0]), "nagent-")
	state := os.Getenv(statedir.EnvRoot)
	cwd, _ := os.Getwd()
	ok := argAfter("--mcp") == "off" && argAfter("-p") != "" && state != "" && state != os.Getenv("BENCH_FAKE_REAL") &&
		filepath.IsAbs(argAfter("--config")) && strings.Contains(strings.Join(os.Args, " "), "--read-only")
	for _, f := range []string{"README.md", "pond/heron.go", "go.mod"} {
		if _, err := os.Stat(filepath.Join(cwd, f)); err != nil {
			ok = false
		}
	}
	if !ok {
		fakeLog("bad %s %v", label, os.Args[1:])
		return 3
	}
	fakeLog("run %s %s", label, state)
	fakeLog("config %s %s", label, argAfter("--config"))
	fakeLog("pgrp %s %v", label, syscall.Getpgrp() == syscall.Getpid())
	// A child that runs until it is asked to stop, then closes its
	// session as nagent does on Ctrl-C.
	if os.Getenv("BENCH_FAKE_HANG") == "1" {
		select {
		case <-stop:
			fakeLog("interrupted %s", label)
		case <-time.After(30 * time.Second):
			return 5
		}
	}
	dir := filepath.Join(state, "sessions", "projects", "-fake")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 4
	}
	var lines []string
	add := func(kind string, data any) {
		b, _ := json.Marshal(map[string]any{"ts": time.Now(), "kind": kind, "data": data})
		lines = append(lines, string(b))
	}
	add(session.KindHeader, session.Header{Schema: 2, Version: "v-" + label})
	main, _ := strconv.Atoi(os.Getenv("BENCH_FAKE_MAIN"))
	if label == "a" {
		add(session.KindPromptComposition, session.PromptComposition{Causes: []string{"start"}, Prefix: "first", SystemBytes: 100,
			Parts: map[string]int{"security": 10, "base": 90}, Decl: session.DeclSize{Builtin: 3, BuiltinBytes: 30}})
	}
	for i := 0; i < main; i++ {
		u := session.UsageRecord{Source: session.UsageMain, Model: "bench-model", Prompt: 1000, Output: 10, Total: 1010}
		if label == "a" {
			u.CallMS, u.AttemptMS, u.FirstChunkMS = 200+i, 200+i, 50
			u.Prefix, u.History = "same", "kept"
			if i == 0 {
				u.Prefix, u.History, u.HistoryCause = "first", "first", "start"
			}
		}
		add(session.KindUsage, u)
	}
	// A side call: spend to copy, not a main call to count.
	add(session.KindUsage, session.UsageRecord{Source: session.UsageRisk, Model: "bench-model", Prompt: 300, Total: 300})
	if err := os.WriteFile(filepath.Join(dir, "s-"+label+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return 4
	}
	// What else a state root holds: the local audit log, and other state.
	_ = os.MkdirAll(filepath.Join(state, "telemetry"), 0o700)
	_ = os.WriteFile(filepath.Join(state, "telemetry", "2026-12-04.jsonl"), []byte(`{"name":"model.usage"}`+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(state, "other.json"), []byte("{}"), 0o600)
	fmt.Println("an answer")
	return 0
}

func fakeAgentReport() int {
	dir := argAfter("--sessions-dir")
	fakeLog("report-args %s", strings.Join(os.Args[1:], " "))
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			fakeLog("report-file %s", rel)
		}
		return nil
	})
	fmt.Println("FAKE REPORT")
	return 0
}

type fixture struct {
	o    options
	log  string
	real string // the bench's own state root
	tmp  string // the bench's TMPDIR, where its own directory is made
}

// leftovers is what the bench left in its TMPDIR: nothing, after any
// run that got as far as making its directory.
func (f fixture) leftovers(t *testing.T) []string {
	t.Helper()
	es, err := os.ReadDir(f.tmp)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func setup(t *testing.T, mainPerRun int) fixture {
	t.Helper()
	tmp := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"nagent-a", "nagent-b", "agent-report"} {
		if err := os.Symlink(exe, filepath.Join(tmp, n)); err != nil {
			t.Fatal(err)
		}
	}
	cfg := filepath.Join(tmp, "config.toml")
	configtest.WriteAt(t, cfg, "[backend.local]\nkind = \"openai\"\nbase_url = \"http://127.0.0.1:9/v1\"\n\n[model.main]\nbackend = \"local\"\nname = \"bench-model\"\n")
	real := filepath.Join(tmp, "real-state")
	logPath := filepath.Join(tmp, "fake.log")
	// The bench's directory is made here, inside the test's own: a run
	// whose clean-up fails leaves nothing in the machine's temporary
	// directory (a mutation run that disabled it once did), and the
	// tests can see that nothing is left.
	benchTmp := filepath.Join(tmp, "tmp")
	if err := os.Mkdir(benchTmp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", benchTmp)
	t.Setenv("BENCH_FAKE", "1")
	t.Setenv("BENCH_FAKE_LOG", logPath)
	t.Setenv("BENCH_FAKE_MAIN", strconv.Itoa(mainPerRun))
	t.Setenv("BENCH_FAKE_REAL", real)
	t.Setenv(statedir.EnvRoot, real)
	args := []string{"-a", filepath.Join(tmp, "nagent-a"), "-b", filepath.Join(tmp, "nagent-b"), "-config", cfg,
		"-max-calls", "100", "-call-tokens", "20000", "-agent-report", filepath.Join(tmp, "agent-report")}
	o, err := parseFlags(args, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	return fixture{o: o, log: logPath, real: real, tmp: benchTmp}
}

func (f fixture) lines(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(f.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// The usage records copied to the bench's own state root.
func copiedUsage(t *testing.T, real string) []session.UsageRecord {
	t.Helper()
	ts, err := readTranscripts(filepath.Join(real, "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	var out []session.UsageRecord
	for _, tr := range ts {
		out = append(out, tr.usage...)
	}
	return out
}

// Without -yes nothing runs: the estimate is printed and the run stops
// there, with nothing copied and no child started.
func TestWithoutYesNothingRuns(t *testing.T) {
	f := setup(t, 2)
	var out bytes.Buffer
	if err := bench(context.Background(), f.o, &out); err != nil {
		t.Fatal(err)
	}
	if lines := f.lines(t); len(lines) != 0 {
		t.Fatalf("something ran: %v", lines)
	}
	if _, err := os.Stat(f.real); !os.IsNotExist(err) {
		t.Errorf("the state root was touched: %v", err)
	}
	s := out.String()
	for _, want := range []string{"Nothing was run", "-yes", "main: local (openai) bench-model", "3 prompts × 2 binaries × 1 runs each = 6",
		"at most 249", "100 main calls × 20000 input tokens", "at most 249 × 20000 = 4980000", "spent on top of these figures", "remote      none", "not in -max-calls"} {
		if !strings.Contains(s, want) {
			t.Errorf("the estimate lacks %q:\n%s", want, s)
		}
	}
}

func TestARunComparesCopiesAndLeavesNothing(t *testing.T) {
	f := setup(t, 2)
	f.o.yes = true
	var out bytes.Buffer
	if err := bench(context.Background(), f.o, &out); err != nil {
		t.Fatal(err)
	}
	var order, states, files []string
	var reportArgs string
	for _, l := range f.lines(t) {
		fields := strings.Fields(l)
		switch fields[0] {
		case "run":
			order, states = append(order, fields[1]), append(states, fields[2])
		case "report-file":
			files = append(files, fields[1])
		case "report-args":
			reportArgs = l
		case "pgrp":
			// Each child leads a process group of its own.
			if fields[2] != "true" {
				t.Errorf("child %s shares the bench's process group", fields[1])
			}
		case "config":
			// Both run with -config when no -config-a is given.
			if fields[2] != f.o.config {
				t.Errorf("child %s ran with %s", fields[1], fields[2])
			}
		default:
			t.Fatalf("the fake refused a call: %s", l)
		}
	}
	// A and B take turns going first.
	if got := strings.Join(order, ""); got != "abbaab" {
		t.Errorf("order = %s, want abbaab", got)
	}
	// agent-report is handed the transcripts and nothing else of a state
	// root: no local audit log, no other state.
	if reportArgs != "report-args --runtime nagent --sessions-dir "+argOf(reportArgs)+" --by-version" {
		t.Errorf("agent-report was called as %q", reportArgs)
	}
	if len(files) != 6 {
		t.Errorf("agent-report saw %d files, want the 6 transcripts: %v", len(files), files)
	}
	for _, p := range files {
		if !strings.HasSuffix(p, ".jsonl") || strings.Contains(p, "telemetry") || !strings.Contains(p, "projects") {
			t.Errorf("agent-report was handed %s", p)
		}
	}
	// The bench's directory is gone, every run's state root with it.
	for _, s := range states {
		if _, err := os.Stat(s); !os.IsNotExist(err) {
			t.Errorf("%s is left (%v)", s, err)
		}
	}
	if !strings.Contains(out.String(), "The bench directory was removed.") {
		t.Error("the removal was not said")
	}
	if left := f.leftovers(t); len(left) != 0 {
		t.Errorf("left in TMPDIR: %v", left)
	}
	// The spend is where gem-usage-lens reads it: every child's usage
	// record, in the bench's own state root, under the bench's project.
	if got := copiedUsage(t, f.real); len(got) != 18 {
		t.Errorf("%d usage records copied, want 18 (2 main and 1 risk per run)", len(got))
	}
	wd, _ := os.Getwd()
	marker := filepath.Join(f.real, "sessions", "projects", statedir.EscapeProject(filepath.Join(wd, projectName)))
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the usage records are not under the bench's project: %v", err)
	}
	s := out.String()
	for _, want := range []string{"FAKE REPORT", "A  v-a  (3 runs, 0 failed, 6 main calls)", "B  v-b  (3 runs, 0 failed, 6 main calls)",
		"prompt_composition  3 records; median bytes: system 100", "security 10, base 90", "built-in 3 (30 bytes)",
		"prefix        first 3, same 3", "history_cause start 3", "main                 call 200 / 201 (6 calls)   first chunk 50 / 50"} {
		if !strings.Contains(s, want) {
			t.Errorf("the output lacks %q:\n%s", want, s)
		}
	}
	// B is an older version: it writes none of the new records.
	b := s[strings.Index(s, "B  v-b"):]
	for _, want := range []string{"prompt_composition  no record", "prefix        no record", "times (ms)    no record"} {
		if !strings.Contains(b, want) {
			t.Errorf("B's tally lacks %q:\n%s", want, b)
		}
	}
}

func argOf(reportArgs string) string {
	fs := strings.Fields(reportArgs)
	for i, a := range fs {
		if a == "--sessions-dir" && i+1 < len(fs) {
			return fs[i+1]
		}
	}
	return ""
}

// No run starts once the runs so far have made -max-calls main calls.
func TestMaxCallsStopsTheRuns(t *testing.T) {
	f := setup(t, 2)
	f.o.yes, f.o.maxCalls = true, 3
	var out bytes.Buffer
	if err := bench(context.Background(), f.o, &out); err != nil {
		t.Fatal(err)
	}
	runs := 0
	for _, l := range f.lines(t) {
		if strings.HasPrefix(l, "run ") {
			runs++
		}
	}
	if runs != 2 {
		t.Errorf("%d runs, want 2 (2 + 2 main calls reach 3)", runs)
	}
	if !strings.Contains(out.String(), "stopped before run 3: -max-calls 3 reached") {
		t.Errorf("the stop was not said:\n%s", out.String())
	}
	if left := f.leftovers(t); len(left) != 0 {
		t.Errorf("left in TMPDIR: %v", left)
	}
}

// An interrupt stops the runs and still removes the bench's directory.
func TestAnInterruptStillCleansUp(t *testing.T) {
	f := setup(t, 2)
	f.o.yes = true
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	if err := bench(ctx, f.o, &out); err != nil {
		t.Fatal(err)
	}
	for _, l := range f.lines(t) {
		if strings.HasPrefix(l, "run ") {
			t.Errorf("a run started after the interrupt: %s", l)
		}
	}
	s := out.String()
	if !strings.Contains(s, "stopped before run 1: interrupted") || !strings.Contains(s, "The bench directory was removed.") {
		t.Errorf("output:\n%s", s)
	}
	// The report still runs, on what finished (here nothing).
	if !strings.Contains(s, "FAKE REPORT") {
		t.Errorf("agent-report did not run after the interrupt:\n%s", s)
	}
	// Nothing was spent, so no usage file was made in the real root.
	if _, err := os.Stat(filepath.Join(f.real, "sessions")); !os.IsNotExist(err) {
		t.Errorf("a usage file was made with nothing to copy: %v", err)
	}
	if left := f.leftovers(t); len(left) != 0 {
		t.Errorf("left in TMPDIR: %v", left)
	}
}

// A child over -timeout is asked to stop, not killed: it closes its
// session, and the calls it made are counted and copied.
func TestATimedOutChildIsAskedToStop(t *testing.T) {
	f := setup(t, 1)
	f.o.yes, f.o.maxCalls, f.o.timeout = true, 1, time.Second
	t.Setenv("BENCH_FAKE_HANG", "1")
	var out bytes.Buffer
	if err := bench(context.Background(), f.o, &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.Contains(s, "main calls 1 (total 1 of 1)  over -timeout 1s") {
		t.Errorf("the timed-out run was not counted:\n%s", s)
	}
	if !slices.Contains(f.lines(t), "interrupted a") {
		t.Errorf("the child was not asked to stop: %v", f.lines(t))
	}
	// It leads a process group of its own: a terminal's Ctrl-C reaches
	// the bench, not the child.
	if !slices.Contains(f.lines(t), "pgrp a true") {
		t.Errorf("the child shares the bench's process group: %v", f.lines(t))
	}
	if n := len(copiedUsage(t, f.real)); n != 2 {
		t.Errorf("%d usage records copied, want 2 (one main, one side call)", n)
	}
	if left := f.leftovers(t); len(left) != 0 {
		t.Errorf("left in TMPDIR: %v", left)
	}
}

// The estimate names a remote destination the children will send to.
func TestTheEstimateNamesARemoteDestination(t *testing.T) {
	f := setup(t, 2)
	b, err := os.ReadFile(f.o.config)
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, []byte("\n[telemetry.cloud_logging]\nenabled = true\nproject = \"placeholder-project\"\n")...)
	if err := os.WriteFile(f.o.config, b, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := bench(context.Background(), f.o, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "the children's audit events also go to: cloud_logging") {
		t.Errorf("the estimate:\n%s", out.String())
	}
}

func TestFlagsAreRequiredAndChecked(t *testing.T) {
	f := setup(t, 2)
	base := []string{"-a", f.o.a, "-b", f.o.b, "-config", f.o.config}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{base, "-max-calls and -call-tokens are required"},
		{append(base[:len(base):len(base)], "-max-calls", "5"), "-max-calls and -call-tokens are required"},
		{[]string{"-a", f.o.a, "-max-calls", "5", "-call-tokens", "5"}, "-a, -b and -config are required"},
		{append(base[:len(base):len(base)], "-max-calls", "5", "-call-tokens", "5", "-mcp", "all"), "-mcp is off or on"},
		{append(base[:len(base):len(base)], "-max-calls", "5", "-call-tokens", "5", "-runs", "0"), "must be positive"},
		{[]string{"-a", "/nonexistent/nagent", "-b", f.o.b, "-config", f.o.config, "-max-calls", "5", "-call-tokens", "5"}, "is not a file"},
	} {
		if _, err := parseFlags(tc.args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err = %v, want %q", tc.args, err, tc.want)
		}
	}
}

// A runtime variable in the bench's environment is refused before
// anything: the children would not get it, and the estimate would read
// it. The bench's own NAGENT_STATE_DIR is not one of them (setup sets it).
func TestARuntimeVariableIsRefused(t *testing.T) {
	f := setup(t, 2)
	f.o.yes = true
	t.Setenv("NAGENT_MODEL", "another-model")
	var out bytes.Buffer
	err := bench(context.Background(), f.o, &out)
	if err == nil || !strings.Contains(err.Error(), "unset NAGENT_MODEL") {
		t.Fatalf("err = %v", err)
	}
	if lines := f.lines(t); len(lines) != 0 || out.Len() != 0 {
		t.Errorf("something ran or was printed: %v %q", lines, out.String())
	}
}

// -config-a hands A a configuration of its own — a version that cannot
// read -config — and B still runs with -config; without it both run with
// -config. The estimate says which is which, and is made from -config.
func TestConfigAIsOnlyAs(t *testing.T) {
	configs := func(f fixture) map[string][]string {
		got := map[string][]string{}
		for _, l := range f.lines(t) {
			if fields := strings.Fields(l); fields[0] == "config" && !slices.Contains(got[fields[1]], fields[2]) {
				got[fields[1]] = append(got[fields[1]], fields[2])
			}
		}
		return got
	}
	f := setup(t, 1)
	f.o.yes = true
	var out bytes.Buffer
	if err := bench(context.Background(), f.o, &out); err != nil {
		t.Fatal(err)
	}
	if got := configs(f); len(got["a"]) != 1 || len(got["b"]) != 1 || got["a"][0] != f.o.config || got["b"][0] != f.o.config {
		t.Fatalf("without -config-a: %v", got)
	}
	if strings.Contains(out.String(), "config (A)") {
		t.Errorf("the estimate names a second configuration:\n%s", out.String())
	}

	f = setup(t, 1)
	old := filepath.Join(filepath.Dir(f.o.config), "old.toml")
	// The older shape, which this tree does not load: the bench must not
	// try to.
	if err := os.WriteFile(old, []byte("[backend.local]\nkind = \"openai\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.o.configA, f.o.yes = old, true
	out.Reset()
	if err := bench(context.Background(), f.o, &out); err != nil {
		t.Fatal(err)
	}
	if got := configs(f); len(got["a"]) != 1 || len(got["b"]) != 1 || got["a"][0] != old || got["b"][0] != f.o.config {
		t.Fatalf("with -config-a: %v", got)
	}
	if s := out.String(); !strings.Contains(s, "config (A)  "+old) || !strings.Contains(s, "main: local (openai) bench-model") {
		t.Errorf("the estimate:\n%s", s)
	}
}

// -config-a is checked like the other paths, and made absolute.
func TestConfigAMustBeAFile(t *testing.T) {
	f := setup(t, 1)
	args := []string{"-a", f.o.a, "-b", f.o.b, "-config", f.o.config, "-max-calls", "1", "-call-tokens", "1", "-config-a", filepath.Join(t.TempDir(), "none.toml")}
	if _, err := parseFlags(args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "is not a file") {
		t.Fatalf("err = %v", err)
	}
}

func TestCopyFixtureDropsTheSuffix(t *testing.T) {
	dst := t.TempDir()
	if err := copyFixture(dst); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"README.md", "go.mod", "pond/heron.go", "pond/pond.go", "cmd/pondctl/main.go"} {
		if _, err := os.Stat(filepath.Join(dst, p)); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "pond/heron.go.txt")); err == nil {
		t.Error("the suffix was kept")
	}
}

func TestPercentileIsNearestRank(t *testing.T) {
	for _, tc := range []struct {
		xs   []int
		q    int
		want int
	}{{nil, 50, 0}, {[]int{7}, 90, 7}, {[]int{4, 1, 3, 2}, 50, 2}, {[]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 90, 9}, {[]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 50, 5}, {[]int{1, 2, 3}, 90, 3}} {
		if got := percentile(append([]int(nil), tc.xs...), tc.q); got != tc.want {
			t.Errorf("percentile(%v, %d) = %d, want %d", tc.xs, tc.q, got, tc.want)
		}
	}
}
