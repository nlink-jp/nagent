package cmd

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

// ledgerHome points HOME at a temporary one with a config that names no
// runbook set, and returns the ledger.
func ledgerHome(t *testing.T, extra string) *ledger.Store {
	t.Helper()
	// No test talks to the launchd of the machine it runs on: the worker
	// installed there must not be signalled by a test.
	l := &noLaunchd{}
	prev := workerLaunchd
	workerLaunchd = func() worker.Launchd { return l }
	t.Cleanup(func() { workerLaunchd = prev })
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	for _, k := range []string{"NAGENT_STATE_DIR", "NAGENT_CONFIG", "XDG_STATE_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(k, "")
	}
	cfg := filepath.Join(home, ".config", "nagent", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n"+extra), 0o600); err != nil {
		t.Fatal(err)
	}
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
