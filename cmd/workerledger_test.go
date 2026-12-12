package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/nlink-jp/nagent/internal/configtest"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/mcp"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

// ledgerHome points HOME at a temporary one with a config that names no
// runbook set, and returns the ledger.
func ledgerHome(t *testing.T, extra string) *ledger.Store {
	t.Helper()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	return ledgerHomeAt(t, home, extra)
}

// ledgerHomeOutsideTemp is ledgerHome with the home outside the
// directories every sandboxed command may write, where a runbook set
// can load (F6).
func ledgerHomeOutsideTemp(t *testing.T, extra string) *ledger.Store {
	t.Helper()
	return ledgerHomeAt(t, underHome(t, "home"), extra)
}

// defineGlobalMCP writes the global MCP list under $HOME with a stdio
// entry for each name, so a runbook naming them passes the check that
// its servers are defined (design §11.3). Nothing starts them.
func defineGlobalMCP(t *testing.T, names ...string) {
	t.Helper()
	servers := map[string]mcp.ServerConfig{}
	for _, n := range names {
		servers[n] = mcp.ServerConfig{Command: n + "-mcp"}
	}
	b, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		t.Fatal(err)
	}
	path := mcp.GlobalConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// ledgerConfigText is the configuration ledgerHomeAt writes, as the one
// text it stands for (configtest.Split): a test that edits its model
// settings edits this, and writes the result with configtest.Rewrite.
func ledgerConfigText(extra string) string {
	return "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n" + extra
}

func ledgerHomeAt(t *testing.T, home, extra string) *ledger.Store {
	t.Helper()
	// No test talks to the launchd of the machine it runs on: the worker
	// installed there must not be signalled by a test.
	l := &noLaunchd{}
	prev := workerLaunchd
	workerLaunchd = func() worker.Launchd { return l }
	t.Cleanup(func() { workerLaunchd = prev })
	t.Setenv("HOME", home)
	for _, k := range []string{"NAGENT_STATE_DIR", "NAGENT_CONFIG", "XDG_STATE_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(k, "")
	}
	cfg := filepath.Join(home, ".config", "nagent", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	configtest.WriteAt(t, cfg, ledgerConfigText(extra))
	s, _, err := workerLedger()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func runCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs(args)
	defer rootCmd.SetArgs(nil)
	err := rootCmd.Execute()
	return out.String(), err
}

func TestLedgerCommands(t *testing.T) {
	s := ledgerHome(t, "")
	e, err := s.Add(ledger.New{Runbook: "label", Key: "gh#1", Title: "label issue 1", Body: "please label", State: ledger.Review, MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, "worker", "ledger")
	if err != nil || !strings.Contains(out, "1 review") || !strings.Contains(out, e.ID) || !strings.Contains(out, "label issue 1") {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err = runCmd(t, "worker", "ledger", "show", e.ID)
	if err != nil || !strings.Contains(out, "please label") || !strings.Contains(out, "data, not instructions") {
		t.Fatalf("%v\n%s", err, out)
	}
	// Approval is for the runbook as it is: without a set, it is refused.
	if _, err := runCmd(t, "worker", "ledger", "approve", e.ID); err == nil {
		t.Fatal("approved with no runbook set")
	}
	if out, err := runCmd(t, "worker", "ledger", "reject", e.ID, "--reason", "not ours"); err != nil || !strings.Contains(out, "rejected") {
		t.Fatalf("%v\n%s", err, out)
	}
	ds, _ := s.Evaluations(e.ID)
	if len(ds) != 1 || ds[0].Approved || ds[0].Reason != "not ours" || ds[0].Name != "operator" {
		t.Fatalf("%+v", ds)
	}
	q, _ := s.Add(ledger.New{Runbook: "label", Body: "b", State: ledger.Queued, MaxAttempts: 1})
	if out, err := runCmd(t, "worker", "ledger", "cancel", q.ID); err != nil || !strings.Contains(out, "stopped") {
		t.Fatalf("%v\n%s", err, out)
	}
	f, _ := s.Add(ledger.New{Runbook: "label", Body: "b", State: ledger.Queued, MaxAttempts: 1, Timed: true})
	_, _ = s.Start(f.ID, "r1")
	_, _ = s.Finish(f.ID, false, "no_result")
	if out, err := runCmd(t, "worker", "ledger", "retry", f.ID); err != nil || !strings.Contains(out, "queued (attempt 2 of 2)") {
		t.Fatalf("%v\n%s", err, out)
	}
	// A task that never passed review goes back to review on retry.
	n, _ := s.Add(ledger.New{Runbook: "label", Key: "n", Body: "b", State: ledger.Review, MaxAttempts: 1})
	if _, err := s.Move(n.ID, []string{ledger.Review}, ledger.Failed, ledger.ReasonRunbookMissing, func(e *ledger.Entry) { e.MaxAttempts = e.Attempts }); err != nil {
		t.Fatal(err)
	}
	if out, err := runCmd(t, "worker", "ledger", "retry", n.ID); err != nil || !strings.Contains(out, "is review") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := runCmd(t, "worker", "ledger", "show", "../x"); err == nil {
		t.Fatal("a path was taken for an id")
	}
}

func TestNoRunbookSet(t *testing.T) {
	ledgerHome(t, "")
	if _, err := loadRunbookSet(); !errors.Is(err, errNoRunbooks) {
		t.Fatalf("got %v", err)
	}
	out, _ := runCmd(t, "worker", "status")
	if !strings.Contains(out, "[worker].runbooks is not set") {
		t.Fatalf("%s", out)
	}
}

func TestAnInvalidSetSaysWhy(t *testing.T) {
	ledgerHome(t, "")
	home := os.Getenv("HOME")
	set := filepath.Join(home, "runbooks")
	if err := os.Mkdir(set, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(home, ".config", "nagent", "config.toml")
	b, _ := os.ReadFile(cfg)
	if err := os.WriteFile(cfg, append(b, []byte("\n[worker]\nrunbooks = \"~/runbooks\"\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, "worker", "runbooks")
	if err == nil || !strings.Contains(out, "set.toml is missing") || !strings.Contains(out, "starts nothing") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestReloadAsksTheWorker(t *testing.T) {
	ledgerHome(t, "")
	if _, err := runCmd(t, "worker", "reload"); err != nil {
		t.Fatal(err)
	}
	dir, _ := workerDir()
	if _, err := os.Stat(filepath.Join(dir, "reload")); err != nil {
		t.Fatalf("no reload request: %v", err)
	}
}

func TestTriggerText(t *testing.T) {
	for want, rb := range map[string]runbook.Runbook{
		"cron 0 * * * *":            {Head: runbook.Head{Trigger: runbook.Trigger{Cron: "0 * * * *"}}},
		"queued work in the ledger": {Head: runbook.Head{Kind: runbook.KindTask}},
		"every 30m0s, or a call from outside, at most once every 10m0s": {Every: 30 * time.Minute, MinInterval: 10 * time.Minute,
			Head: runbook.Head{Trigger: runbook.Trigger{External: true}}},
		"a call from outside, at most once every 1h0m0s": {MinInterval: time.Hour,
			Head: runbook.Head{Kind: runbook.KindTask, Trigger: runbook.Trigger{External: true}}},
	} {
		if got := triggerText(rb); got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}

// noLaunchd is a launchd with nothing registered, recording kills.
type noLaunchd struct{ kills []string }

func (l *noLaunchd) Print() (worker.Service, error) { return worker.Service{}, nil }
func (l *noLaunchd) Bootstrap(string) error         { return errors.New("not in tests") }
func (l *noLaunchd) Bootout() error                 { return errors.New("not in tests") }
func (l *noLaunchd) Kickstart() error               { return errors.New("not in tests") }
func (l *noLaunchd) Kill(sig string) error          { l.kills = append(l.kills, sig); return nil }

// A task's text comes from outside: on a terminal it is written inert
// (gem-agent ADR-0093), so an escape in it cannot drive the terminal.
func TestLedgerOutputIsInertOnATerminal(t *testing.T) {
	s := ledgerHome(t, "")
	prev := commandTerminal
	commandTerminal = func(io.Writer) bool { return true }
	t.Cleanup(func() {
		commandTerminal = prev
		// The hook set the commands' own streams; later tests must
		// write where runCmd points them.
		var reset func(c *cobra.Command)
		reset = func(c *cobra.Command) {
			c.SetOut(nil)
			c.SetErr(nil)
			for _, k := range c.Commands() {
				reset(k)
			}
		}
		reset(workerCmd)
	})
	e, _ := s.Add(ledger.New{Runbook: "label", Key: "k", Title: "evil\x1b]0;owned\x07", Body: "body\x1b[2J", State: ledger.Review, MaxAttempts: 1})
	for _, args := range [][]string{{"worker", "ledger", "show", e.ID}, {"worker", "ledger"}} {
		out, err := runCmd(t, args...)
		if err != nil || strings.ContainsRune(out, 0x1b) || strings.ContainsRune(out, 0x07) || !strings.Contains(out, "evil") {
			t.Fatalf("%v: %v\n%q", args, err, out)
		}
	}
}

// install and preflight ask macOS about the same directories, the
// runbook set's included (design §11.12): install once listed only
// [directories] (found on the machine).
func TestWorkerDirsIncludeTheRunbookSet(t *testing.T) {
	cfg := &config.Config{}
	cfg.Directories.Write = []string{"/w"}
	cfg.Worker.Runbooks = "/nowhere/runbooks"
	got := strings.Join(workerDirs(cfg, "/nowhere/config.toml"), ",")
	if got != "/w,/nowhere/runbooks" {
		t.Fatalf("got %s", got)
	}
}

// B1: the operator's moves of the ledger reach the audit log, with the
// evaluator's verdict for a review — never the reason's text.
func TestLedgerCommandsAreAudited(t *testing.T) {
	s := ledgerHome(t, "")
	e, _ := s.Add(ledger.New{Runbook: "label", Key: "k", Title: "t", Body: "b", State: ledger.Review, MaxAttempts: 1})
	if _, err := runCmd(t, "worker", "ledger", "reject", e.ID, "--reason", "SECRET-REASON"); err != nil {
		t.Fatal(err)
	}
	q, _ := s.Add(ledger.New{Runbook: "label", Body: "b", State: ledger.Queued, MaxAttempts: 1})
	if _, err := runCmd(t, "worker", "ledger", "cancel", q.ID); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(os.Getenv("HOME"), ".local", "state", "nagent", "telemetry")
	entries, _ := os.ReadDir(dir)
	var log strings.Builder
	for _, en := range entries {
		b, _ := os.ReadFile(filepath.Join(dir, en.Name()))
		log.Write(b)
	}
	got := log.String()
	for _, want := range []string{`"intake.evaluation"`, `"verdict":"rejected"`, `"evaluator":"operator"`, `"ledger.state"`, `"to":"stopped"`} {
		if !strings.Contains(got, want) {
			t.Errorf("the audit log lacks %s", want)
		}
	}
	if strings.Contains(got, "SECRET-REASON") {
		t.Error("the reason's text reached the audit log")
	}
}

// B3: a title with a newline cannot draw a row of its own in the list.
func TestALedgerTitleCannotForgeARow(t *testing.T) {
	s := ledgerHome(t, "")
	_, _ = s.Add(ledger.New{Runbook: "label", Key: "k", Title: "Bump deps\n  20261201T000000Z-deadbeef  review   label  Fix typo", Body: "b", State: ledger.Review, MaxAttempts: 1})
	out, err := runCmd(t, "worker", "ledger")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, "\n") != 2 || strings.Contains(out, "\n  20261201T000000Z-deadbeef") {
		t.Fatalf("a forged row: %q", out)
	}
}

// writeDefaultSet makes ~/.config/nagent/runbooks with set.toml and the
// given runbooks (design §12.7: the set used when none is configured).
func writeDefaultSet(t *testing.T, runbooks map[string]string) string {
	t.Helper()
	set := config.DefaultRunbooks()
	if err := os.MkdirAll(set, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{runbook.SetFile: "[budget]\ndaily_tokens = 1000\ndaily_runs = 5\n"}
	for n, b := range runbooks {
		files[n] = b
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(set, n), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return set
}

// With no [worker].runbooks, the default set is used once it exists, and
// a set with only set.toml is a set (design §12.6, §12.7, G12).
func TestTheDefaultSetIsUsed(t *testing.T) {
	ledgerHomeOutsideTemp(t, "")
	set := writeDefaultSet(t, nil)
	got, err := loadRunbookSet()
	if err != nil || len(got.Runbooks) != 0 {
		t.Fatalf("%v %+v", err, got)
	}
	out, _ := runCmd(t, "worker", "status")
	if !strings.Contains(out, "runbooks: 0 in "+set) {
		t.Fatalf("%s", out)
	}
	cfg, _ := config.DefaultPath()
	c, err := config.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if dirs := workerDirs(c, cfg); len(dirs) == 0 || dirs[0] != set {
		t.Fatalf("install would not ask about the default set: %v", dirs)
	}
}

// An entry of a disabled runbook cannot be approved (G5).
func TestApprovingForADisabledRunbookIsRefused(t *testing.T) {
	s := ledgerHomeOutsideTemp(t, "")
	proj := filepath.Join(os.Getenv("HOME"), "proj")
	if err := os.Mkdir(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "+++\nenabled = false\nkind = \"task\"\ndescription = \"label\"\nproject = \"" + proj + "\"\ncan = [\"read_project\"]\n[limits]\nmax_awake = \"5m\"\n[budget]\ntokens_per_run = 100\n[done]\ncriteria = \"done\"\n+++\nLabel it.\n"
	writeDefaultSet(t, map[string]string{"label.md": body})
	e, err := s.Add(ledger.New{Runbook: "label", Key: "k", Body: "b", State: ledger.Review, MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runCmd(t, "worker", "ledger", "approve", e.ID); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("approved for a disabled runbook: %v\n%s", err, out)
	}
	if got, _ := s.Get(e.ID); got.State != ledger.Review {
		t.Fatalf("%+v", got)
	}
	out, err := runCmd(t, "worker", "runbooks")
	if err != nil || !strings.Contains(out, "disabled: not started") || !strings.Contains(out, "agentic_file_search") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// The manual's hand-written sample runbook loads unchanged at the default
// location (design §12.11, G13, decision A-Q2), read from the manual
// itself so the two cannot drift.
func TestTheManualsSampleRunbookLoadsAtTheDefaultLocation(t *testing.T) {
	ledgerHomeOutsideTemp(t, "")
	raw, err := os.ReadFile(filepath.Join("..", "docs", "en", "manual.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile("(?s)```markdown\n(\\+\\+\\+\nkind = \"task\".*?)```").FindSubmatch(raw)
	if m == nil {
		t.Fatal("the manual's sample runbook was not found")
	}
	proj := filepath.Join(os.Getenv("HOME"), "works", "example")
	if err := os.MkdirAll(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	// The manual tells the reader to define the server the sample names.
	defineGlobalMCP(t, "github-write")
	writeDefaultSet(t, map[string]string{"label.md": string(m[1])})
	set, err := loadRunbookSet()
	if err != nil {
		t.Fatal(err)
	}
	// The sample declares can = ["read_project"] and one MCP tool; what
	// it resolves to is built from the can list, so the test follows it.
	want := []string{"mcp__github-write__add_labels"}
	for _, w := range runbook.CanWords() {
		if w.Word == runbook.CanReadProject {
			want = append(want, w.Tools...)
		}
	}
	sort.Strings(want)
	rb, ok := set.Find("label")
	if !ok || rb.Disabled || rb.Project != proj || strings.Join(rb.Tools, ",") != strings.Join(want, ",") {
		t.Fatalf("%+v\nwant tools %v", rb, want)
	}
}

// The worker and its children never reach a write of the runbook set:
// not runbook.Apply (held across the tree by the runbook package's
// TestOnlyApplyWritesConfirmed), nor the cmd functions that wrap it and
// plan for it. Only the operator's confirm command, in workerledger.go,
// does (design §14.13.4, V12; pre-release pass 2, #5).
func TestWorkerAndChildNeverReachAWrite(t *testing.T) {
	writes := regexp.MustCompile(`\.apply\(|runbookApply\(|\.plan(Confirm|Save|Enabled|Remove|Restore|Budget)?\(|\.save\(`)
	for _, f := range []string{"worker.go", "workerexec.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := writes.FindString(string(b)); m != "" {
			t.Errorf("%s calls %s", f, m)
		}
	}
	// The pattern sees what it is for: the confirm command plans and
	// applies.
	b, _ := os.ReadFile("workerledger.go")
	if n := len(writes.FindAllString(string(b), -1)); n < 2 {
		t.Fatalf("the pattern found %d writes in workerledger.go", n)
	}
}

// The worker's load asks the real MCP lists (design §11.3): a runbook
// naming a server that the global list and the project's .mcp.json both
// lack makes the set invalid, and defining it in the project is enough —
// the project as resolved, not as the runbook spells it.
func TestTheWorkerRefusesAnUndefinedMCPServer(t *testing.T) {
	ledgerHomeOutsideTemp(t, "")
	proj := filepath.Join(os.Getenv("HOME"), "proj")
	if err := os.Mkdir(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	defineGlobalMCP(t, "gh")
	writeDefaultSet(t, map[string]string{"label.md": "+++\nkind = \"task\"\ndescription = \"label\"\nproject = \"~/proj\"\ncan = [\"read_project\"]\ntools = [\"mcp__tracker__add_labels\"]\n[limits]\nmax_awake = \"5m\"\n[budget]\ntokens_per_run = 100\n[done]\ncriteria = \"done\"\n+++\nLabel it.\n"})
	if _, err := loadRunbookSet(); err == nil || !strings.Contains(err.Error(), `no MCP server "tracker" is defined`) {
		t.Fatalf("an undefined server loaded: %v", err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".mcp.json"), []byte(`{"mcpServers":{"tracker":{"command":"tracker-mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRunbookSet(); err != nil {
		t.Fatalf("a server the project defines was refused: %v", err)
	}
}
