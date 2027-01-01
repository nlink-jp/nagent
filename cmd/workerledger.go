package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/intake"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/mcp"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nagent/internal/worker"
	"github.com/nlink-jp/nagent/internal/workerview"
)

// errNoRunbooks also tells the worker that there is no set, not one that
// does not load (worker.ErrNoRunbookSet).
var errNoRunbooks error = noRunbooks("no runbook set: save a runbook from a session (it creates " + config.DefaultRunbooks() + "), or set [worker].runbooks in the configuration to a directory")

type noRunbooks string

func (e noRunbooks) Error() string        { return string(e) }
func (e noRunbooks) Is(target error) bool { return target == worker.ErrNoRunbookSet }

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
	return workerSet(cfg, path)
}

// workerSet is the runbook set cfg, loaded from path, names (design
// §11.2): errNoRunbooks for the default place not made yet.
func workerSet(cfg *config.Config, path string) (*runbook.Set, error) {
	dir := cfg.Worker.RunbooksDir()
	if cfg.Worker.Runbooks == "" {
		// The default set that does not exist yet is "no set" (design
		// §12.7); a set the configuration names must load.
		if _, err := os.Lstat(dir); dir == "" || errors.Is(err, os.ErrNotExist) {
			return nil, errNoRunbooks
		}
	}
	return runbook.Load(dir, runbookEnv(cfg, path))
}

// ledgerEvents reports the operator's moves of the ledger to the audit
// log, as the worker reports its own (B1): who approved a task matters
// most when it later does harm. Only the move the call itself made
// (after.Moved) is reported (C9).
func ledgerEvents(after ledger.Entry) {
	sink, _ := workerSink(nil)
	if sink == nil {
		return
	}
	defer sink.Shutdown()
	if after.Moved == nil {
		return
	}
	last := *after.Moved
	sink.LedgerState(after.ID, after.Runbook, last.From, last.To, last.Reason, after.Attempts)
	if last.From == ledger.Rejected && last.To == ledger.Queued {
		// Overturning the evaluators is the operator's evaluation too
		// (pre-release pass 1 of step 3, #14).
		sink.IntakeEvaluation(after.ID, after.Runbook, "operator", "approved", ledger.ReasonOverruled, "", 0)
	}
	if last.From == ledger.Review && (last.To == ledger.Queued || last.To == ledger.Rejected) {
		verdict := "rejected"
		if last.To == ledger.Queued {
			verdict = "approved"
		}
		sink.IntakeEvaluation(after.ID, after.Runbook, "operator", verdict, "", "", 0)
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

var (
	flagLedgerReason   string
	flagLedgerState    string
	flagLedgerOverrule bool
	flagLedgerExpect   string
)

func init() {
	runbooks := &cobra.Command{Use: "runbooks", Short: "Check the runbook set and list its runbooks", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerRunbooks}
	runbooks.AddCommand(&cobra.Command{Use: "confirm <name>", Short: "Show a runbook as it is and ask whether to confirm it (at a terminal only)",
		Args: cobra.ExactArgs(1), SilenceUsage: true, RunE: runWorkerRunbooksConfirm})
	reload := &cobra.Command{Use: "reload", Short: "Have the worker read the runbook set again", Args: cobra.NoArgs, SilenceUsage: true, RunE: runWorkerReload}
	ledgerCmd := &cobra.Command{Use: "ledger", Short: "The worker's ledger: list, show, approve, reject, cancel, retry", Args: cobra.NoArgs, SilenceUsage: true, RunE: runLedgerList}
	show := &cobra.Command{Use: "show <id>", Short: "Show one entry in full", Args: cobra.ExactArgs(1), SilenceUsage: true, RunE: runLedgerShow}
	approve := &cobra.Command{Use: "approve <id>", Short: "Approve a task waiting for review", Args: cobra.ExactArgs(1), SilenceUsage: true, RunE: runLedgerDecide(true)}
	reject := &cobra.Command{Use: "reject <id>", Short: "Reject a task waiting for review", Args: cobra.ExactArgs(1), SilenceUsage: true, RunE: runLedgerDecide(false)}
	reject.Flags().StringVar(&flagLedgerReason, "reason", "", "why (kept in the evaluation record)")
	approve.Flags().BoolVar(&flagLedgerOverrule, "overrule", false, "overturn the evaluators' rejection at intake and queue the task")
	approve.Flags().StringVar(&flagLedgerExpect, "expect", "", "approve only if the runbook's fingerprint now is this one, all 64 digits (`fingerprint`; `ledger show` gives it); exits 3 when it is not")
	addJSONFlag(show)
	addJSONFlag(ledgerCmd)
	ledgerCmd.Flags().StringVar(&flagLedgerState, "state", "", "with --json, every entry in this `state` and no other")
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
	if set.ConfirmedNote != "" {
		fmt.Fprintf(out, "  note: %s\n", set.ConfirmedNote)
	}
	// What each runbook spent lately against what it may (§16.2, J22).
	if dir, err := workerDir(); err == nil {
		writeRunbookSpend(out, dir, set)
	}
	for _, r := range set.Runbooks {
		fmt.Fprintf(out, "\n%s  [%s]  %s\n", r.Name, r.Head.Kind, r.Head.Description)
		fmt.Fprintf(out, "  trigger: %s\n", triggerText(r))
		// What a call hands over, and the line that calls it (§29.10).
		for i, l := range (runbookRenderer{msgs: uitext.For(uitext.EN)}).inputLines(r) {
			lead := "  call:    "
			if i > 0 {
				lead = "           "
			}
			fmt.Fprintln(out, lead+l)
		}
		fmt.Fprintf(out, "  project: %s\n", r.Project)
		fmt.Fprintf(out, "  tools:   %s\n", strings.Join(r.Tools, ", "))
		if r.ShellLane != "" {
			fmt.Fprintf(out, "  shell:   the %s lane\n", r.ShellLane)
		}
		if r.Disabled {
			fmt.Fprintf(out, "  disabled: not started; its entries are held\n")
		} else if !set.IsConfirmed(r) {
			// Held, or its tasks not approved, until the operator
			// confirms it as it is (§14.13.6).
			what := "held until confirmed"
			if !r.RunsUnapproved() {
				what = "its tasks cannot be approved until confirmed"
			}
			fmt.Fprintf(out, "  unconfirmed: %s — `nagent worker runbooks confirm %s`, or /runbook confirm in a session\n", what, r.Name)
		}
		if len(r.Head.Feeds) > 0 {
			fmt.Fprintf(out, "  feeds:   %s (at most %d a run)\n", strings.Join(r.Head.Feeds, ", "), r.MaxTasks)
		}
		fmt.Fprintf(out, "  limits:  %s awake, %d turns, %d attempts; %d tokens a run\n", runbook.ShortDuration(r.Awake), r.MaxTurns, r.Attempts, r.Head.Budget.TokensPerRun)
		if set.NeverStarts(r) {
			fmt.Fprintf(out, "  warning: its tasks never start: tokens_per_run (%d) is more than the set's daily_tokens (%d) — %s\n",
				r.Head.Budget.TokensPerRun, set.Decl.Budget.DailyTokens, neverStartsFix)
		}
		// Which models it runs on and where its data goes (design §14.9).
		writeModels(out, r, "  models:  ")
		// How its tasks are evaluated at intake (design §15.3, I16).
		for i, l := range (runbookRenderer{msgs: uitext.For(uitext.EN)}).intakeLines(set, r) {
			lead := "  intake:  "
			if i > 0 {
				lead = "           "
			}
			fmt.Fprintln(out, lead+l)
		}
		fmt.Fprintf(out, "  version: %s\n", runbook.Fingerprint(r.Hash))
	}
	return nil
}

// writeModels writes a runbook's model set and each use's destination,
// the first line after lead and the rest under it (design §14.9).
func writeModels(out io.Writer, r runbook.Runbook, lead string) {
	lines := runbookRenderer{msgs: uitext.For(uitext.EN)}.modelLines(r)
	fmt.Fprintln(out, lead+lines[0])
	pad := strings.Repeat(" ", len(lead)+2)
	for _, l := range lines[1:] {
		fmt.Fprintln(out, pad+l)
	}
}

func triggerText(r runbook.Runbook) string {
	var s string
	switch {
	case r.Head.Trigger.Cron != "":
		s = "cron " + r.Head.Trigger.Cron
	case r.Every > 0:
		s = "every " + runbook.ShortDuration(r.Every)
	case r.Head.Kind == runbook.KindIdle:
		return "idle for " + runbook.ShortDuration(r.Idle)
	}
	// A call from outside is one more way it starts (design §27.3).
	if r.External() {
		x := "external (min " + runbook.ShortDuration(r.MinInterval) + ")"
		if s == "" {
			s = x
		} else {
			s += ", or " + x
		}
	}
	if s == "" {
		return "queued work in the ledger"
	}
	return s
}

// neverStartsFix is how a runbook NeverStarts reports is put right.
const neverStartsFix = "lower its tokens_per_run, or raise daily_tokens (/runbook budget in a session, or [budget] in set.toml)"

// writeNeverStarting warns of the set's task runbooks whose tasks can
// never start (design §17.9). The set stays valid: it is said, not
// refused.
func writeNeverStarting(out io.Writer, set *runbook.Set) {
	for _, r := range set.NeverStarting() {
		fmt.Fprintf(out, "warning: the tasks of %s never start: its tokens_per_run (%d) is more than the set's daily_tokens (%d) — %s\n",
			r.Name, r.Head.Budget.TokensPerRun, set.Decl.Budget.DailyTokens, neverStartsFix)
	}
}

func runWorkerReload(cmd *cobra.Command, _ []string) error {
	return workerReload(cmd.OutOrStdout(), cmd.ErrOrStderr())
}

// workerReload is `worker reload` and /worker reload.
func workerReload(out, errOut io.Writer) error {
	dir, err := workerDir()
	if err != nil {
		return err
	}
	if set, err := loadRunbookSet(); err != nil {
		fmt.Fprintf(errOut, "note: the set does not load now (%v); the worker keeps the one it has\n", err)
	} else {
		writeNeverStarting(errOut, set)
	}
	if err := worker.RequestReload(dir); err != nil {
		return err
	}
	fmt.Fprintln(out, workerController(dir).Notify().String())
	return nil
}

func runLedgerList(cmd *cobra.Command, _ []string) error {
	state := flagLedgerState
	flagLedgerState = ""
	cmd.Flags().Lookup("state").Changed = false
	asJSON := jsonFlag(cmd)
	if state != "" {
		if _, ok := worker.CountStates(nil)[state]; !ok {
			return fmt.Errorf("--state %q is not a state; use one of (review, queued, running, done, failed, rejected, stopped)", state)
		}
		if !asJSON {
			return errors.New("--state goes with --json")
		}
	}
	if asJSON {
		return ledgerListJSON(cmd.OutOrStdout(), state)
	}
	return ledgerList(cmd.OutOrStdout())
}

// ledgerList is `worker ledger` and /ledger (design §12.8).
func ledgerList(out io.Writer) error {
	s, _, err := workerLedger()
	if err != nil {
		return err
	}
	all, bad, err := s.List()
	if err != nil {
		return err
	}
	writeLedgerList(out, all, bad)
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
	// The evaluators' rejections, which the operator may overturn
	// (design §15.5; pre-release pass 1 of step 3, #1): the latest, with
	// how many more there are.
	var rejected []ledger.Entry
	for _, e := range all {
		if intakeRejected(e) {
			rejected = append(rejected, e)
		}
	}
	if len(rejected) == 0 {
		return
	}
	sort.Slice(rejected, func(i, j int) bool { return rejected[i].ID < rejected[j].ID })
	fmt.Fprintln(out, "rejected by the evaluators at intake (`nagent worker ledger show <id>`; overturn with `approve <id> --overrule`):")
	if n := len(rejected) - maxRejectedListed; n > 0 {
		fmt.Fprintf(out, "  (%d earlier ones not listed)\n", n)
		rejected = rejected[n:]
	}
	for _, e := range rejected {
		title := one(e.Title)
		if title == "" {
			title = "(" + one(e.Source) + ")"
		}
		fmt.Fprintf(out, "  %s  %-21s %s  %s\n", e.ID, e.LastReason, e.Runbook, title)
	}
}

// maxRejectedListed bounds the evaluators' rejections the list shows.
const maxRejectedListed = 20

// workerCLITerminal says whether a command's standard input and output
// are both a terminal; a test replaces it. Its output is asked through
// terminalWriter: the worker command wraps a terminal's stdout in an
// inert writer before this runs, which is not an *os.File.
var workerCLITerminal = func(cmd *cobra.Command) bool {
	in, ok := cmd.InOrStdin().(*os.File)
	return ok && term.IsTerminal(int(in.Fd())) && terminalWriter(cmd.OutOrStdout())
}

// runWorkerRunbooksConfirm is `nagent worker runbooks confirm <name>`
// (design §14.13.5, Q14-8): the runbook rendered as /runbook confirm
// renders it, asked on one line, an empty answer "no". Only at a
// terminal: piped text could type the answer (G8).
func runWorkerRunbooksConfirm(cmd *cobra.Command, args []string) error {
	out := cmd.OutOrStdout()
	if !workerCLITerminal(cmd) {
		return errors.New("confirming works only when standard input and output are both a terminal: piped text could type the answer")
	}
	path, err := config.DefaultPath()
	if err != nil {
		return err
	}
	lang := uitext.EN
	if cfg, err := config.Load(path); err == nil {
		lang = uitext.Resolve(cfg.TUI.Language, os.Getenv)
	}
	msgs := uitext.For(lang)
	t, _, _, err := defaultRunbookTarget("")
	if err != nil {
		return err
	}
	p, err := t.planConfirm(args[0])
	switch {
	case errors.Is(err, errAlreadyConfirmed):
		fmt.Fprintf(out, msgs.RbAlreadyConfirmedFmt+"\n", args[0])
		return nil
	case errors.Is(err, errDisabled):
		fmt.Fprintf(out, msgs.RbConfirmDisabledFmt+"\n", args[0], args[0])
		return nil
	case err != nil:
		return err
	}
	r := runbookRenderer{msgs: msgs, mcp: sessionMCPView{globalPath: mcp.GlobalConfigPath()}, width: terminalWidth}
	fmt.Fprint(out, r.render(p))
	fmt.Fprintf(out, "\n%s [y/N] ", msgs.RbAskConfirm)
	line, _ := bufio.NewReader(io.LimitReader(cmd.InOrStdin(), 64)).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		fmt.Fprintln(out, msgs.RbNotChanged)
		return nil
	}
	set, err := t.apply(p, time.Now())
	if err != nil {
		fmt.Fprintf(out, msgs.RbNotWrittenFmt+"\n", err)
		return err
	}
	for _, l := range runbookWritten(msgs, p, set, appVersion, cliRunbookEvent) {
		fmt.Fprintln(out, l)
	}
	return nil
}

// cliRunbookEvent is runbook.change from a worker command, on the
// worker's telemetry.
func cliRunbookEvent(name, op, fp, prev string, loaded bool) {
	sink, _ := workerSink(nil)
	if sink == nil {
		return
	}
	defer sink.Shutdown()
	sink.RunbookChange(name, op, fp, prev, loaded)
}

func runLedgerShow(cmd *cobra.Command, args []string) error {
	if jsonFlag(cmd) {
		return ledgerShowJSON(cmd.OutOrStdout(), args[0])
	}
	return ledgerShow(cmd.OutOrStdout(), args[0])
}

// ledgerShow is `worker ledger show` and /ledger show.
func ledgerShow(out io.Writer, id string) error {
	s, _, err := workerLedger()
	if err != nil {
		return err
	}
	e, err := s.Get(id)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s  %s  runbook %s\n", e.ID, e.State, e.Runbook)
	for _, kv := range [][2]string{{"title", e.Title}, {"source", e.Source}, {"key", e.Key}, {"last reason", e.LastReason}} {
		if kv[1] != "" {
			fmt.Fprintf(out, "%s: %s\n", kv[0], one(kv[1]))
		}
	}
	fmt.Fprintf(out, "ingested: %s; attempts %d of %d\n", e.Ingested.Local().Format(time.DateTime), e.Attempts, e.MaxAttempts)
	// The runbook's set as the set on disk has it now: an entry back in
	// review because where its data goes changed is approved with the new
	// destinations in sight (design §14.9, D3).
	if !e.Terminal() || intakeRejected(e) {
		if set, err := loadRunbookSet(); err != nil {
			fmt.Fprintf(out, "models: the runbook set does not load now: %s\n", one(err.Error()))
		} else if rb, ok := set.Find(e.Runbook); ok {
			writeModels(out, rb, "models (as the runbook is now): ")
			// What approve --expect takes (design §31.10).
			fmt.Fprintf(out, "fingerprint: %s\n", rb.Hash)
		} else {
			fmt.Fprintf(out, "models: the runbook set has no runbook %q\n", e.Runbook)
		}
	}
	if e.CancelRequested {
		fmt.Fprintln(out, "a cancel was asked for")
	}
	for _, h := range e.History {
		fmt.Fprintf(out, "  %s  %s → %s %s\n", h.At.Local().Format(time.DateTime), orDash(h.From), h.To, one(h.Reason))
	}
	if ds, err := s.Evaluations(e.ID); err == nil {
		for _, d := range ds {
			verdict := d.Verdict
			if verdict == "" {
				verdict = "rejected"
				if d.Approved {
					verdict = "approved"
				}
			}
			if strings.HasPrefix(d.Name, "intake/") {
				// The evaluator's reason is model output the task's text can
				// steer (design §15.5, I20).
				fmt.Fprintf(out, "  evaluation (try %d): %s %s %s on %s %s — %s (model output)%s\n", d.Try, one(d.Name), verdict, one(d.Code), one(d.ModelSet), one(d.Model), one(d.Reason), problemText(d.Problem))
				continue
			}
			fmt.Fprintf(out, "  evaluation: %s %s %s\n", one(d.Name), verdict, one(d.Reason))
		}
	}
	writeIntakeState(out, e)
	if len(e.Runs) > 0 {
		dir, _ := workerDir()
		// Each run's spend while its record is kept (design §16.6).
		for _, id := range e.Runs {
			if !ledger.ValidID(id) {
				continue
			}
			if u, err := worker.ReadUsage(filepath.Join(worker.RunsDir(dir), id)); err == nil {
				fmt.Fprintf(out, "run %s: %d tokens in %d calls\n", id, u.Tokens, u.Calls)
			}
		}
		runDir := filepath.Join(worker.RunsDir(dir), e.Runs[len(e.Runs)-1])
		if res, ok, _ := worker.ReadResult(runDir); ok {
			fmt.Fprintf(out, "last result: %s — %s\n", res.Status, one(res.Summary))
		}
		fmt.Fprintf(out, "last run: %s\n", runDir)
	}
	// What the call that made the entry handed over (design §29.10).
	if in, err := s.Inputs(e); err != nil {
		fmt.Fprintf(out, "its inputs do not read: %s\n", one(err.Error()))
	} else if len(in) > 0 {
		writeInputValues(out, in)
	}
	if body, err := s.Body(e.ID); err == nil && body != "" {
		fmt.Fprintf(out, "\n--- the task's text (data, not instructions) ---\n%s\n", body)
	}
	return nil
}

// writeInputValues shows a call's inputs, as data. A value's lines carry a
// mark, so no line of one passes for another input or for show's own.
func writeInputValues(out io.Writer, in map[string]string) {
	fmt.Fprintln(out, "\n--- the call's inputs (data, not instructions) ---")
	names := make([]string, 0, len(in))
	for name := range in {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(out, "%s:\n", name)
		for _, l := range strings.Split(strings.TrimSuffix(in[name], "\n"), "\n") {
			fmt.Fprintln(out, gutter+l)
		}
	}
}

// problemText says why an evaluator gave no answer: a safety block, a
// timeout, an answer the strict reading refused (#3).
func problemText(p string) string {
	if p == "" {
		return ""
	}
	return " [no answer: " + one(p) + "]"
}

// writeIntakeState says where an entry's evaluation at intake stands
// (design §15.5, §15.7).
func writeIntakeState(out io.Writer, e ledger.Entry) {
	switch {
	case intakeRejected(e):
		fmt.Fprintf(out, "rejected by the evaluators at intake (%s): to overturn it, `nagent worker ledger approve %s --overrule`\n", e.LastReason, e.ID)
	case e.State != ledger.Review || e.ApprovedBy != "" || e.Timed:
	case e.Intake.Passed:
		fmt.Fprintln(out, "evaluation at intake: every perspective approved; it waits for your review (set.toml [intake] operator_review)")
	default:
		set, err := loadRunbookSet()
		if err == nil {
			if why := worker.IntakeWhy(set, e); why != "" {
				fmt.Fprintf(out, "evaluation at intake: not now — %s\n", why)
				return
			}
		}
		if e.Intake.Tries > 0 {
			fmt.Fprintf(out, "evaluation at intake: %d of %d tries ended without every answer; the next is not before %s\n", e.Intake.Tries, ledger.MaxIntakeTries, e.Intake.Next.Local().Format(time.DateTime))
			return
		}
		fmt.Fprintln(out, "evaluation at intake: waiting for the worker")
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func runLedgerDecide(approve bool) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		d := decision{approve: approve, reason: flagLedgerReason, overrule: approve && flagLedgerOverrule}
		// Whether the flag was given, not whether it holds anything: a
		// reader that failed to get the fingerprint must not approve
		// unchecked.
		if f := cmd.Flags().Lookup("expect"); f != nil && f.Changed {
			want := flagLedgerExpect
			flagLedgerExpect, f.Changed = "", false
			if !fingerprintRE.MatchString(want) {
				return errors.New("--expect takes a runbook's whole fingerprint, 64 hexadecimal digits, as `nagent worker ledger show` gives it")
			}
			d.expect = &want
		}
		return ledgerDecide(cmd.OutOrStdout(), args[0], d)
	}
}

// intakeRejected says whether an entry was rejected by the evaluators at
// intake, which the operator may overturn (design §15.5, I6).
func intakeRejected(e ledger.Entry) bool {
	return workerview.Overrulable(e)
}

// rejectingLines are the evaluators' rejections of an entry, as the
// operator reads them before overturning: the perspective, the code and
// the reason, marked as the evaluator model's output (I20).
func rejectingLines(s *ledger.Store, id string) []string {
	ds, _ := s.Evaluations(id)
	var out []string
	for _, d := range ds {
		if d.Verdict == string(intake.Rejected) || (d.Verdict == string(intake.None) && strings.HasPrefix(d.Name, "intake/")) {
			out = append(out, fmt.Sprintf("  %s %s %s — %s (the evaluator model's words, which the task's text can steer)%s", one(d.Name), d.Verdict, one(d.Code), one(d.Reason), problemText(d.Problem)))
		}
	}
	return out
}

var fingerprintRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// decision is what the operator decided of an entry.
type decision struct {
	approve, overrule bool
	reason            string
	// expect is the fingerprint of the runbook the operator saw, nil when
	// none is held to: an approval of any other is refused (design §31.10).
	expect *string
}

// errRunbookChanged refuses an approval of a runbook other than the one
// the operator saw. It has an exit code of its own, fire's for "not
// taken", so a program can tell it from a mistake.
type errRunbookChanged struct{ runbook, id, now string }

func (e errRunbookChanged) Error() string {
	return fmt.Sprintf("not approved: the runbook %q is not the one you looked at (its fingerprint is now %s…); look at it again with `nagent worker ledger show %s`", e.runbook, runbook.Fingerprint(e.now), e.id)
}

// ExitCode implements the interface Execute looks for.
func (errRunbookChanged) ExitCode() int { return worker.FireRefused }

// runbookHashNow is a runbook's fingerprint on disk, "" when there is
// none: nothing approved for "" passes.
func runbookHashNow(name string) string {
	if set, err := loadRunbookSet(); err == nil {
		if rb, ok := set.Find(name); ok {
			return rb.Hash
		}
	}
	return ""
}

// ledgerDecide approves or rejects an entry under review: an approval
// binds to the runbook as it is loaded now (F8), and one for a disabled
// runbook is refused (G5).
func ledgerDecide(out io.Writer, id string, dec decision) error {
	approve, reason, overrule := dec.approve, dec.reason, dec.overrule
	s, dir, err := workerLedger()
	if err != nil {
		return err
	}
	before, err := s.Get(id)
	if err != nil {
		return err
	}
	e := before
	if approve && intakeRejected(before) && !overrule {
		// Overturning the evaluators is said so, with what they found in
		// sight (design §15.5, I20).
		lines := rejectingLines(s, id)
		return fmt.Errorf("%s was rejected by the evaluators at intake (%s):\n%s\nto overturn their rejection and queue it, approve it with --overrule", id, before.LastReason, strings.Join(lines, "\n"))
	}
	hash := ""
	var approvedRb runbook.Runbook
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
		// Before anything else is said of it. The same rb's fingerprint is
		// what the approval binds to, so nothing is read in between.
		if dec.expect != nil && *dec.expect != rb.Hash {
			return errRunbookChanged{runbook: e.Runbook, id: id, now: rb.Hash}
		}
		if rb.Disabled {
			// Its entries are held (design §12.6, G5).
			return fmt.Errorf("the runbook %q is disabled: enable it before approving its tasks", e.Runbook)
		}
		if !set.IsConfirmed(rb) {
			// Confirming is for the runbook's power and destinations, seen
			// in full; approving is for the task's text (design §14.13.5,
			// V2).
			return fmt.Errorf("the runbook %q is not confirmed as it is now: confirm it first (`/runbook confirm %s` in a session, or `nagent worker runbooks confirm %s`), then approve its tasks", e.Runbook, e.Runbook, e.Runbook)
		}
		hash, approvedRb = rb.Hash, rb
	}
	if approve && intakeRejected(before) {
		e, err = s.Overrule(id, ledger.Decision{Name: "operator", Approved: true, Reason: reason, Verdict: string(intake.Approved), Code: ledger.ReasonOverruled}, hash)
	} else {
		e, err = s.Decide(id, ledger.Decision{Name: "operator", Approved: approve, Reason: reason}, hash)
	}
	if err != nil {
		return err
	}
	ledgerEvents(e)
	fmt.Fprintf(out, "%s is %s\n", e.ID, e.State)
	if approve {
		// Approved for the runbook on disk; the worker runs the set it
		// loaded, and sends the task back to review if they differ (B4).
		fmt.Fprintf(out, "approved for %s as it is now (version %s); if you changed it since the worker last loaded it, run `nagent worker reload`\n", e.Runbook, runbook.Fingerprint(hash))
		fmt.Fprintln(out, runbookRenderer{msgs: uitext.For(uitext.EN)}.modelsShort(approvedRb))
	}
	fmt.Fprintln(out, workerController(dir).Notify().String())
	return nil
}

func runLedgerCancel(cmd *cobra.Command, args []string) error {
	return ledgerCancel(cmd.OutOrStdout(), args[0])
}

func ledgerCancel(out io.Writer, id string) error {
	s, dir, err := workerLedger()
	if err != nil {
		return err
	}
	e, err := s.Cancel(id)
	if err != nil {
		return err
	}
	ledgerEvents(e)
	if e.State == ledger.Running {
		fmt.Fprintf(out, "%s: the worker stops its run and marks it stopped\n", e.ID)
	} else {
		fmt.Fprintf(out, "%s is %s\n", e.ID, e.State)
	}
	fmt.Fprintln(out, workerController(dir).Notify().String())
	return nil
}

func runLedgerRetry(cmd *cobra.Command, args []string) error {
	return ledgerRetry(cmd.OutOrStdout(), args[0])
}

func ledgerRetry(out io.Writer, id string) error {
	s, dir, err := workerLedger()
	if err != nil {
		return err
	}
	e, err := s.Retry(id)
	if err != nil {
		return err
	}
	ledgerEvents(e)
	fmt.Fprintf(out, "%s is %s (attempt %d of %d)\n", e.ID, e.State, e.Attempts+1, e.MaxAttempts)
	fmt.Fprintln(out, workerController(dir).Notify().String())
	return nil
}
