package cmd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/nlink-jp/nagent/internal/bounded"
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
	var values, files []string
	fire := &cobra.Command{
		Use:   "fire <runbook>",
		Short: "Start a runbook now, on a call from outside (it must declare [trigger].external = true)",
		Long: `Hands the running worker a call to start the runbook now. The call carries
the runbook, the time, the tag given with --source and the values of the
inputs the runbook declares ([[trigger.input]]). The child is given them as
data, never as instructions. "nagent worker runbooks" shows the line that
calls each runbook. The worker decides whether to take the call (design
§27.5, §29.6).

  nagent worker fire label-issue --input issue=123 --input-file comment=-

A text goes with --input-file only, so that it stays out of the process
list and the shell's history; every other input goes with --input.

Exit codes: 0 taken (with --wait: the run is done), 1 a mistake in the
command, 3 not taken, 4 the run failed (--wait), 5 the run was stopped
or the held call dropped (--wait), 6 no answer, or --timeout reached.`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// The flags are read and reset: the command is run again in
			// one process by the tests.
			req := fireRequest{runbook: args[0], source: source, wait: wait, timeout: timeout, timeoutSet: cmd.Flags().Changed("timeout"),
				values: slices.Clone(values), files: slices.Clone(files), stdin: cmd.InOrStdin()}
			cmd.Flags().VisitAll(func(f *pflag.Flag) {
				if list, ok := f.Value.(pflag.SliceValue); ok {
					_ = list.Replace(nil)
				} else {
					_ = f.Value.Set(f.DefValue)
				}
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
	fire.Flags().StringArrayVar(&values, "input", nil, "`name=value` of an input the runbook declares, any type but text; may be given more than once")
	fire.Flags().StringArrayVar(&files, "input-file", nil, "`name=path` of a file holding a text input, - for standard input; may be given more than once")
	fire.Flags().BoolVar(&wait, "wait", false, "wait until the run the call started ends, and exit with its outcome")
	fire.Flags().DurationVar(&timeout, "timeout", 0, "with --wait, stop waiting after this long (1s to 24h); the run goes on")
	fire.SetFlagErrorFunc(fireFlagError)
	workerCmd.AddCommand(fire)
}

// fireFlagError says what is wrong with a flag without what was typed
// after it, which the parser's own words repeat (design §29.5).
func fireFlagError(_ *cobra.Command, err error) error {
	var unknown *pflag.NotExistError
	var missing *pflag.ValueRequiredError
	var invalid *pflag.InvalidValueError
	switch {
	case errors.As(err, &unknown) && unknown.GetSpecifiedShortnames() == "":
		return fmt.Errorf("there is no flag --%s", unknown.GetSpecifiedName())
	case errors.As(err, &missing) && missing.GetSpecifiedShortnames() == "":
		return fmt.Errorf("--%s needs a value", missing.GetSpecifiedName())
	case errors.As(err, &invalid):
		return fmt.Errorf("--%s: the value given cannot be used — `nagent worker fire --help` shows what it takes", invalid.GetFlag().Name)
	}
	return errors.New("a flag cannot be read; each is written with two dashes, as in --input name=value")
}

type fireRequest struct {
	runbook, source string
	wait            bool
	timeout         time.Duration
	timeoutSet      bool
	values, files   []string // --input and --input-file, as typed
	stdin           io.Reader
}

// workerFire is `nagent worker fire` (design §27.4): it checks the
// command, tells the caller early when the runbook cannot be called —
// the worker's judgment stays the one that counts — and hands the call
// over. It returns the exit code; an error is a mistake in the command.
func workerFire(out io.Writer, req fireRequest) (int, error) {
	switch {
	case !runbook.ValidName(req.runbook):
		// Not repeated: an input typed without its flag stands here.
		return 1, errors.New("what is given is not a runbook's name; an input goes with --input name=value or --input-file name=path")
	case req.source != "" && !worker.SourceRE.MatchString(req.source):
		return 1, errors.New("--source: a tag is 1 to 32 lowercase letters, digits, '.', '_' or '-', starting with a letter or digit")
	case req.timeoutSet && !req.wait:
		return 1, fmt.Errorf("--timeout goes with --wait")
	case req.timeoutSet && (req.timeout < time.Second || req.timeout > worker.MaxFireTimeout):
		return 1, fmt.Errorf("--timeout must be 1s to %s", worker.MaxFireTimeout)
	}
	given, err := parseFireInputs(req.values, req.files)
	if err != nil {
		return 1, err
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
	inputs, refused, err := readFireInputs(rb, given, req.stdin)
	if err != nil {
		return 1, err
	}
	if refused == nil {
		inputs, refused = rb.CheckInputs(inputs)
	}
	if refused != nil {
		fmt.Fprintf(out, "not called: %s (%s); %s\n", inputRefusal(rb, refused), refused.Code, takesInputs(rb))
		return worker.FireRefused, nil
	}
	dir, err := workerDir()
	if err != nil {
		return 1, err
	}
	res, err := workerController(dir).Fire(worker.FireRequest{Runbook: req.runbook, Source: req.source, Inputs: inputs, Wait: req.wait, Timeout: req.timeout})
	if err != nil {
		return 1, err
	}
	fmt.Fprintln(out, res.Line)
	return res.Code, nil
}

// fireInput is one --input or --input-file: arg is the value, or the path.
type fireInput struct {
	name, arg string
	file      bool // --input-file
}

func (in fireInput) flag() string {
	if in.file {
		return "--input-file"
	}
	return "--input"
}

// parseFireInputs splits the flags at their first "=" and refuses what is
// a mistake whatever the runbook declares (design §29.5). No error here or
// below repeats what was typed after the "=": the line may be logged, and
// a value may stand where a path was meant.
func parseFireInputs(values, files []string) ([]fireInput, error) {
	var out []fireInput
	seen := map[string]bool{}
	stdin := false
	add := func(s string, file bool) error {
		in := fireInput{file: file}
		var ok bool
		if in.name, in.arg, ok = strings.Cut(s, "="); !ok {
			what := "name=value"
			if file {
				what = "name=path, or name=- for standard input"
			}
			return fmt.Errorf("%s takes %s: there is no =", in.flag(), what)
		}
		if !runbook.ValidInputName(in.name) {
			return fmt.Errorf("%s: what stands before the = is not an input's name (lowercase letters, digits, - and _, starting with a letter)", in.flag())
		}
		if seen[in.name] {
			return fmt.Errorf("%s: the input %s is given twice", in.flag(), in.name)
		}
		seen[in.name] = true
		if file && in.arg == "-" {
			if stdin {
				return fmt.Errorf("--input-file: standard input can be read for one input only, and %s is the second", in.name)
			}
			stdin = true
		}
		out = append(out, in)
		return nil
	}
	for _, s := range values {
		if err := add(s, false); err != nil {
			return nil, err
		}
	}
	for _, s := range files {
		if err := add(s, true); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// readFireInputs turns the flags into values: a text read from its file or
// standard input, a file's path made absolute from here. An error is a
// mistake in the command; a problem is what the worker would refuse.
func readFireInputs(rb runbook.Runbook, given []fireInput, stdin io.Reader) (map[string]string, *runbook.InputProblem, error) {
	decl := make([]runbook.Input, len(given))
	for i, in := range given {
		d, ok := rb.FindInput(in.name)
		if !ok {
			return nil, &runbook.InputProblem{Code: runbook.InputUndeclared, Name: in.name}, nil
		}
		decl[i] = d
	}
	// Every flag is judged before any text is read: a command that will be
	// typed again does not use up standard input.
	for i, in := range given {
		if isText := decl[i].Type == runbook.InputText; isText != in.file {
			why := "a text goes with --input-file, which keeps it out of the process list and the shell's history"
			if !isText {
				why = fmt.Sprintf("the input is of type %s and goes with --input", decl[i].Type)
			}
			return nil, nil, fmt.Errorf("%s %s: %s — to call it: %s", in.flag(), in.name, why, runbook.CallLine(rb.Name, rb.Head.Trigger))
		}
	}
	var out map[string]string
	for i, in := range given {
		v := in.arg
		switch decl[i].Type {
		case runbook.InputText:
			text, tooLarge, err := readTextInput(in.arg, stdin, decl[i].MaxBytes)
			if err != nil {
				return nil, nil, fmt.Errorf("--input-file %s: %w", in.name, err)
			}
			if tooLarge {
				return nil, &runbook.InputProblem{Code: runbook.InputTooLarge, Name: in.name, Want: fmt.Sprintf("at most %d bytes", decl[i].MaxBytes)}, nil
			}
			v = text
		case runbook.InputFile:
			if v != "" {
				abs, err := filepath.Abs(v)
				if err != nil {
					return nil, nil, fmt.Errorf("--input %s: this directory cannot be resolved", in.name)
				}
				v = abs
			}
		}
		if out == nil {
			out = map[string]string{}
		}
		out[in.name] = v
	}
	return out, nil, nil
}

// readTextInput reads at most limit bytes of path, or of standard input for
// "-", and reports a text past that rather than cutting it. Its errors do
// not hold the path.
func readTextInput(path string, stdin io.Reader, limit int) (text string, tooLarge bool, err error) {
	r := stdin
	if path != "-" {
		if path == "" {
			return "", false, errors.New("no path is given")
		}
		f, err := os.Open(path)
		if err != nil {
			return "", false, fileFault(err)
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	b, more, err := bounded.ReadAll(r, limit)
	if err != nil {
		return "", false, fileFault(err)
	}
	return string(b), more, nil
}

// fileFault is why a file could not be read, without its path.
func fileFault(err error) error {
	var pe *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("there is no file at the path given after the =")
	case errors.As(err, &pe):
		return fmt.Errorf("the file at the path given after the = cannot be read: %w", pe.Err)
	}
	return errors.New("it cannot be read")
}

// inputRefusal says why inputs are refused, naming the input: the caller
// typed the name, and the CLI may say it back where the worker does not.
func inputRefusal(rb runbook.Runbook, p *runbook.InputProblem) string {
	if p.Code == runbook.InputUndeclared {
		return fmt.Sprintf("the runbook %s does not declare the input %s", rb.Name, p.Name)
	}
	return p.Error()
}

// takesInputs lists the inputs a runbook declares, to go with a refusal.
func takesInputs(rb runbook.Runbook) string {
	var names []string
	for _, in := range rb.Head.Trigger.Input {
		n := in.Name
		if !in.IsRequired() {
			n += " (optional)"
		}
		names = append(names, n)
	}
	if len(names) == 0 {
		return "it takes no input"
	}
	return "it declares " + strings.Join(names, ", ")
}
