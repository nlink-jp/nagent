package cmd

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

// fireExit ends `nagent worker fire` with its exit code (design §27.7);
// a test replaces it.
var fireExit = os.Exit

func init() {
	var source string
	var wait bool
	var timeout time.Duration
	fire := &cobra.Command{
		Use:   "fire <runbook>",
		Short: "Start a runbook now, on a call from outside (it must declare [trigger].external = true)",
		Long: `Hands the running worker a call to start the runbook now. The call carries
no content: only the runbook, the time and the tag given with --source.
The worker decides whether to take it (design §27.5).

Exit codes: 0 taken (with --wait: the run is done), 1 a mistake in the
command, 3 not taken, 4 the run failed (--wait), 5 the run was stopped
or the held call dropped (--wait), 6 no answer, or --timeout reached.`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// The flags are read and reset: the command is run again in
			// one process by the tests.
			req := fireRequest{runbook: args[0], source: source, wait: wait, timeout: timeout, timeoutSet: cmd.Flags().Changed("timeout")}
			cmd.Flags().VisitAll(func(f *pflag.Flag) {
				_ = f.Value.Set(f.DefValue)
				f.Changed = false
			})
			code, err := workerFire(cmd.OutOrStdout(), req)
			if err != nil {
				return err
			}
			if code != worker.FireOK {
				fireExit(code)
			}
			return nil
		},
	}
	fire.Flags().StringVar(&source, "source", "", "a tag naming the caller, recorded in telemetry (lowercase letters, digits, '.', '_', '-'; up to 32)")
	fire.Flags().BoolVar(&wait, "wait", false, "wait until the run the call started ends, and exit with its outcome")
	fire.Flags().DurationVar(&timeout, "timeout", 0, "with --wait, stop waiting after this long (1s to 24h); the run goes on")
	workerCmd.AddCommand(fire)
}

type fireRequest struct {
	runbook, source string
	wait            bool
	timeout         time.Duration
	timeoutSet      bool
}

// workerFire is `nagent worker fire` (design §27.4): it checks the
// command, tells the caller early when the runbook cannot be called —
// the worker's judgment stays the one that counts — and hands the call
// over. It returns the exit code; an error is a mistake in the command.
func workerFire(out io.Writer, req fireRequest) (int, error) {
	switch {
	case !runbook.ValidName(req.runbook):
		return 1, fmt.Errorf("%q is not a runbook name", req.runbook)
	case req.source != "" && !worker.SourceRE.MatchString(req.source):
		return 1, fmt.Errorf("--source %q: a tag is 1 to 32 lowercase letters, digits, '.', '_' or '-', starting with a letter or digit", req.source)
	case req.timeoutSet && !req.wait:
		return 1, fmt.Errorf("--timeout goes with --wait")
	case req.timeoutSet && (req.timeout < time.Second || req.timeout > worker.MaxFireTimeout):
		return 1, fmt.Errorf("--timeout must be 1s to %s", worker.MaxFireTimeout)
	}
	set, err := loadRunbookSet()
	if err != nil {
		return 1, err
	}
	rb, ok := set.Find(req.runbook)
	switch {
	case !ok:
		fmt.Fprintf(out, "not called: the runbook set has no runbook %s (%s)\n", req.runbook, worker.CallNoRunbook)
		return worker.FireRefused, nil
	case rb.Disabled:
		fmt.Fprintf(out, "not called: the runbook %s is disabled (%s)\n", req.runbook, worker.CallDisabled)
		return worker.FireRefused, nil
	case !rb.External():
		fmt.Fprintf(out, "not called: the runbook %s does not declare [trigger].external = true (%s)\n", req.runbook, worker.CallNotExternal)
		return worker.FireRefused, nil
	}
	dir, err := workerDir()
	if err != nil {
		return 1, err
	}
	res, err := workerController(dir).Fire(worker.FireRequest{Runbook: req.runbook, Source: req.source, Wait: req.wait, Timeout: req.timeout})
	if err != nil {
		return 1, err
	}
	fmt.Fprintln(out, res.Line)
	return res.Code, nil
}
