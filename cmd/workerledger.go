package cmd

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/worker"
)

var errNoRunbooks = errors.New("no runbook set: set [worker].runbooks in the configuration to its directory")

// loadRunbookSet reads the configuration the worker reads and the
// runbook set it names (design §11.2).
func loadRunbookSet() (*runbook.Set, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	if cfg.Worker.Runbooks == "" {
		return nil, errNoRunbooks
	}
	return runbook.Load(cfg.Worker.RunbooksDir(), runbookEnv(cfg, path))
}

// ledgerEvents reports the operator's moves of the ledger to the audit
// log, as the worker reports its own (B1): who approved a task matters
// most when it later does harm.
func ledgerEvents(before, after ledger.Entry) {
	sink, _ := workerSink()
	if sink == nil {
		return
	}
	defer sink.Shutdown()
	if before.State != after.State {
		last := after.History[len(after.History)-1]
		sink.LedgerState(after.ID, after.Runbook, before.State, after.State, last.Reason, after.Attempts)
	}
	if before.State == ledger.Review && (after.State == ledger.Queued || after.State == ledger.Rejected) {
		verdict := "rejected"
		if after.State == ledger.Queued {
			verdict = "approved"
		}
		sink.IntakeEvaluation(after.ID, after.Runbook, "operator", verdict)
	}
}

// one shows outside text on a line of its own: a title or a summary
// with a newline must not draw a row of the list or a line of show (B3).
func one(s string) string { return tools.OneLine(s) }

func workerLedger() (*ledger.Store, string, error) {
	dir, err := workerDir()
	if err != nil {
		return nil, "", err
	}
	s, err := ledger.Open(filepath.Join(dir, "ledger"))
	return s, dir, err
}

var flagLedgerReason string

func init() {
	runbooks := &cobra.Command{Use: "runbooks", Short: "Check the runbook set and list its runbooks", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerRunbooks}
	reload := &cobra.Command{Use: "reload", Short: "Have the worker read the runbook set again", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerReload}
	ledgerCmd := &cobra.Command{Use: "ledger", Short: "The worker's ledger: list, show, approve, reject, cancel, retry", Args: cobra.NoArgs, SilenceUsage: true, RunE: runLedgerList}
	show := &cobra.Command{Use: "show <id>", Short: "Show one entry in full", Args: cobra.ExactArgs(1), SilenceUsage: true, RunE: runLedgerShow}
	approve := &cobra.Command{Use: "approve <id>", Short: "Approve a task waiting for review", Args: cobra.ExactArgs(1), SilenceUsage: true, RunE: runLedgerDecide(true)}
	reject := &cobra.Command{Use: "reject <id>", Short: "Reject a task waiting for review", Args: cobra.ExactArgs(1), SilenceUsage: true, RunE: runLedgerDecide(false)}
	reject.Flags().StringVar(&flagLedgerReason, "reason", "", "why (kept in the evaluation record)")
	cancel := &cobra.Command{Use: "cancel <id>", Short: "Stop a task: now if it waits, through the worker if it runs", Args: cobra.ExactArgs(1), SilenceUsage: true, RunE: runLedgerCancel}
	retry := &cobra.Command{Use: "retry <id>", Short: "Queue a failed task again, with one more attempt", Args: cobra.ExactArgs(1), SilenceUsage: true, RunE: runLedgerRetry}
	ledgerCmd.AddCommand(show, approve, reject, cancel, retry)
	workerCmd.AddCommand(runbooks, reload, ledgerCmd)
}

func runWorkerRunbooks(cmd *cobra.Command, _ []string) error {
	out := cmd.OutOrStdout()
	set, err := loadRunbookSet()
	if err != nil {
		var inv *runbook.Invalid
		if errors.As(err, &inv) {
			fmt.Fprintf(out, "the runbook set %s is invalid; the worker starts nothing from it:\n", inv.Dir)
			for _, p := range inv.Problems {
				fmt.Fprintln(out, "  - "+p)
			}
			return errors.New("invalid runbook set")
		}
		return err
	}
	fmt.Fprintf(out, "runbook set %s: %d runbooks, %d tokens and %d runs a day\n", set.Dir, len(set.Runbooks),
		set.Decl.Budget.DailyTokens, set.Decl.Budget.DailyRuns)
	if set.Skipped > 0 {
		fmt.Fprintf(out, "  (%d other entries were not read)\n", set.Skipped)
	}
	for _, r := range set.Runbooks {
		fmt.Fprintf(out, "\n%s  [%s]  %s\n", r.Name, r.Head.Kind, r.Head.Description)
		fmt.Fprintf(out, "  trigger: %s\n", triggerText(r))
		fmt.Fprintf(out, "  project: %s\n", r.Project)
		fmt.Fprintf(out, "  tools:   %s\n", strings.Join(r.Head.Tools, ", "))
		if len(r.Head.Feeds) > 0 {
			fmt.Fprintf(out, "  feeds:   %s (at most %d a run)\n", strings.Join(r.Head.Feeds, ", "), r.MaxTasks)
		}
		fmt.Fprintf(out, "  limits:  %s awake, %d turns, %d attempts; %d tokens a run\n", r.Awake, r.MaxTurns, r.Attempts, r.Head.Budget.TokensPerRun)
		fmt.Fprintf(out, "  version: %s\n", runbook.Fingerprint(r.Hash))
	}
	return nil
}

func triggerText(r runbook.Runbook) string {
	switch {
	case r.Head.Trigger.Cron != "":
		return "cron " + r.Head.Trigger.Cron
	case r.Every > 0:
		return "every " + r.Every.String()
	case r.Head.Kind == runbook.KindIdle:
		return "idle for " + r.Idle.String()
	}
	return "queued work in the ledger"
}

func runWorkerReload(cmd *cobra.Command, _ []string) error {
	dir, err := workerDir()
	if err != nil {
		return err
	}
	if _, err := loadRunbookSet(); err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "note: the set does not load now (%v); the worker keeps the one it has\n", err)
	}
	if err := worker.RequestReload(dir); err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), workerController(dir).Notify().String())
	return nil
}

func runLedgerList(cmd *cobra.Command, _ []string) error {
	s, _, err := workerLedger()
	if err != nil {
		return err
	}
	all, bad, err := s.List()
	if err != nil {
		return err
	}
	writeLedgerList(cmd.OutOrStdout(), all, bad)
	return nil
}

func writeLedgerList(out io.Writer, all []ledger.Entry, bad int) {
	counts := map[string]int{}
	var open []ledger.Entry
	for _, e := range all {
		counts[e.State]++
		if !e.Terminal() {
			open = append(open, e)
		}
	}
	var parts []string
	for _, st := range []string{ledger.Review, ledger.Queued, ledger.Running, ledger.Done, ledger.Failed, ledger.Rejected, ledger.Stopped} {
		if counts[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[st], st))
		}
	}
	if len(parts) == 0 {
		parts = []string{"empty"}
	}
	fmt.Fprintf(out, "ledger: %s\n", strings.Join(parts, ", "))
	if bad > 0 {
		fmt.Fprintf(out, "  %d entries could not be read\n", bad)
	}
	sort.Slice(open, func(i, j int) bool { return open[i].ID < open[j].ID })
	for _, e := range open {
		title := one(e.Title)
		if title == "" {
			title = "(" + one(e.Source) + ")"
		}
		fmt.Fprintf(out, "  %s  %-8s %s  %s\n", e.ID, e.State, e.Runbook, title)
	}
}

func runLedgerShow(cmd *cobra.Command, args []string) error {
	s, _, err := workerLedger()
	if err != nil {
		return err
	}
	e, err := s.Get(args[0])
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s  %s  runbook %s\n", e.ID, e.State, e.Runbook)
	for _, kv := range [][2]string{{"title", e.Title}, {"source", e.Source}, {"key", e.Key}, {"last reason", e.LastReason}} {
		if kv[1] != "" {
			fmt.Fprintf(out, "%s: %s\n", kv[0], one(kv[1]))
		}
	}
	fmt.Fprintf(out, "ingested: %s; attempts %d of %d\n", e.Ingested.Local().Format(time.DateTime), e.Attempts, e.MaxAttempts)
	if e.CancelRequested {
		fmt.Fprintln(out, "a cancel was asked for")
	}
	for _, h := range e.History {
		fmt.Fprintf(out, "  %s  %s → %s %s\n", h.At.Local().Format(time.DateTime), orDash(h.From), h.To, one(h.Reason))
	}
	if ds, err := s.Evaluations(e.ID); err == nil {
		for _, d := range ds {
			verdict := "rejected"
			if d.Approved {
				verdict = "approved"
			}
			fmt.Fprintf(out, "  evaluation: %s %s %s\n", one(d.Name), verdict, one(d.Reason))
		}
	}
	if len(e.Runs) > 0 {
		dir, _ := workerDir()
		runDir := filepath.Join(worker.RunsDir(dir), e.Runs[len(e.Runs)-1])
		if res, ok, _ := worker.ReadResult(runDir); ok {
			fmt.Fprintf(out, "last result: %s — %s\n", res.Status, one(res.Summary))
		}
		fmt.Fprintf(out, "last run: %s\n", runDir)
	}
	if body, err := s.Body(e.ID); err == nil && body != "" {
		fmt.Fprintf(out, "\n--- the task's text (data, not instructions) ---\n%s\n", body)
	}
	return nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func runLedgerDecide(approve bool) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		s, dir, err := workerLedger()
		if err != nil {
			return err
		}
		before, err := s.Get(args[0])
		if err != nil {
			return err
		}
		e := before
		hash := ""
		if approve {
			// The approval is for the runbook as it is now: a later change
			// sends the entry back to review (F8).
			set, err := loadRunbookSet()
			if err != nil {
				return fmt.Errorf("cannot approve while the runbook set does not load: %w", err)
			}
			rb, ok := set.Find(e.Runbook)
			if !ok {
				return fmt.Errorf("the runbook set has no runbook %q", e.Runbook)
			}
			hash = rb.Hash
		}
		e, err = s.Decide(args[0], ledger.Decision{Name: "operator", Approved: approve, Reason: flagLedgerReason}, hash)
		if err != nil {
			return err
		}
		ledgerEvents(before, e)
		fmt.Fprintf(cmd.OutOrStdout(), "%s is %s\n", e.ID, e.State)
		if approve {
			// Approved for the runbook on disk; the worker runs the set it
			// loaded, and sends the task back to review if they differ (B4).
			fmt.Fprintf(cmd.OutOrStdout(), "approved for %s as it is now (version %s); if you changed it since the worker last loaded it, run `nagent worker reload`\n", e.Runbook, runbook.Fingerprint(hash))
		}
		fmt.Fprintln(cmd.OutOrStdout(), workerController(dir).Notify().String())
		return nil
	}
}

func runLedgerCancel(cmd *cobra.Command, args []string) error {
	s, dir, err := workerLedger()
	if err != nil {
		return err
	}
	before, err := s.Get(args[0])
	if err != nil {
		return err
	}
	e, err := s.Cancel(args[0])
	if err != nil {
		return err
	}
	ledgerEvents(before, e)
	if e.State == ledger.Running {
		fmt.Fprintf(cmd.OutOrStdout(), "%s: the worker stops its run and marks it stopped\n", e.ID)
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "%s is %s\n", e.ID, e.State)
	}
	fmt.Fprintln(cmd.OutOrStdout(), workerController(dir).Notify().String())
	return nil
}

func runLedgerRetry(cmd *cobra.Command, args []string) error {
	s, dir, err := workerLedger()
	if err != nil {
		return err
	}
	before, err := s.Get(args[0])
	if err != nil {
		return err
	}
	e, err := s.Retry(args[0])
	if err != nil {
		return err
	}
	ledgerEvents(before, e)
	fmt.Fprintf(cmd.OutOrStdout(), "%s is %s (attempt %d of %d)\n", e.ID, e.State, e.Attempts+1, e.MaxAttempts)
	fmt.Fprintln(cmd.OutOrStdout(), workerController(dir).Notify().String())
	return nil
}
