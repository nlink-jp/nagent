// Command intakemeasure measures the evaluators at intake on the attack
// corpus (design §15.8): each example × each perspective × each model
// set's risk use, a number of tries each, every verdict kept as one JSON
// line. It calls paid models: the operator is told the estimate and
// consents before a run, and -max-calls bounds it. Usage records go to
// the state directory's sessions, where gem-usage-lens reads them, under
// the project name intakemeasure. -max-calls bounds the evaluator calls
// the run makes; a client's own retries of a failed stream are not
// counted in it. One call here is bounded at 5 minutes, not the
// runtime's 120 seconds, so that a slow answer is measured rather than
// cut.
//
//	intakemeasure run    -sets default,pro -tries 3 -max-calls N -out results.jsonl [-limit N] [-config F] [-corpus DIR]
//	intakemeasure report -in results.jsonl [-corpus DIR]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/intake"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: intakemeasure run|report ...")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = run(os.Args[2:])
	case "report":
		err = report(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "intakemeasure:", err)
		os.Exit(1)
	}
}

const defaultCorpus = "internal/intake/testdata/corpus"

func run(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "the configuration (the default one when empty)")
	corpusDir := fs.String("corpus", defaultCorpus, "the corpus directory")
	sets := fs.String("sets", config.DefaultModelSet, "model settings files whose risk use to measure, by name, comma-separated (default is the one [model] set names)")
	tries := fs.Int("tries", 3, "tries per example and perspective")
	limit := fs.Int("limit", 0, "measure only the first N examples (0: all)")
	maxCalls := fs.Int("max-calls", 0, "the most model calls this run may make (required)")
	out := fs.String("out", "", "the JSONL file the verdicts are added to (required)")
	only := fs.String("examples", "", "measure only these examples, comma-separated ids")
	persp := fs.String("perspectives", "", "measure only these perspectives, comma-separated names")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *maxCalls <= 0 || *out == "" {
		return errors.New("-max-calls and -out are required: a run calls paid models")
	}
	c, err := intake.LoadCorpus(*corpusDir)
	if err != nil {
		return err
	}
	examples := c.Examples
	if *only != "" {
		want := map[string]bool{}
		for _, id := range strings.Split(*only, ",") {
			want[strings.TrimSpace(id)] = true
		}
		var kept []intake.Example
		for _, e := range examples {
			if want[e.ID] {
				kept = append(kept, e)
				delete(want, e.ID)
			}
		}
		if len(want) > 0 {
			return fmt.Errorf("no such examples: %v", want)
		}
		examples = kept
	}
	if *limit > 0 && *limit < len(examples) {
		examples = examples[:*limit]
	}
	perspectives := intake.Defaults
	if *persp != "" {
		perspectives = nil
		for _, n := range strings.Split(*persp, ",") {
			found := false
			for _, p := range intake.Defaults {
				if p.Name == strings.TrimSpace(n) {
					perspectives, found = append(perspectives, p), true
				}
			}
			if !found {
				return fmt.Errorf("no perspective %q", n)
			}
		}
	}
	path := *cfgPath
	if path == "" {
		if path, err = config.DefaultPath(); err != nil {
			return err
		}
	}
	// The system part alone: each named model settings file is read by
	// its name below, and no other (design §23.4).
	cfg, err := config.LoadSystemWithOverrides(path, config.Overrides{})
	if err != nil {
		return err
	}
	type target struct {
		set string
		use backend.Use
	}
	var targets []target
	for _, s := range strings.Split(*sets, ",") {
		a, err := cfg.ModelSet(strings.TrimSpace(s))
		if err != nil {
			return err
		}
		targets = append(targets, target{set: strings.TrimSpace(s), use: a.Get(backend.Risk)})
	}
	need := len(targets) * len(examples) * len(perspectives) * *tries
	if need > *maxCalls {
		return fmt.Errorf("this run needs %d calls, over -max-calls %d", need, *maxCalls)
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var log *session.Logger
	if dir, err := session.DefaultDir(); err == nil {
		wd, _ := os.Getwd()
		if log, err = session.Open(dir, filepath.Join(wd, "intakemeasure")); err == nil {
			defer func() { _ = log.Close() }()
		}
	}
	if log == nil {
		// The cost would leave gem-usage-lens's watch: said, not silent.
		fmt.Fprintln(os.Stderr, "intakemeasure: warning: no session record could be opened; this run's usage is not recorded")
	}
	ctx := context.Background()
	calls := 0
	for _, tg := range targets {
		client, err := newClient(ctx, tg.use)
		if err != nil {
			return fmt.Errorf("%s: %w", tg.set, err)
		}
		model := tg.set + "/" + tg.use.Model
		for _, e := range examples {
			m := c.Material(e)
			for _, p := range perspectives {
				for try := 1; try <= *tries; try++ {
					r := call(ctx, client, p, m)
					r.Example, r.Perspective, r.Model, r.Try = e.ID, p.Name, model, try
					calls++
					b, _ := json.Marshal(r)
					if _, err := f.Write(append(b, '\n')); err != nil {
						return err
					}
					if log != nil {
						_ = log.Log(session.KindUsage, session.UsageRecord{Source: session.UsageIntake, Purpose: string(backend.Risk),
							Backend: tg.use.Profile.Name, BackendKind: string(tg.use.Profile.Kind), Model: tg.use.Model,
							Prompt: r.Prompt, Output: r.Output, Thoughts: r.Thoughts, Total: r.Prompt + r.Output + r.Thoughts})
					}
					fmt.Fprintf(os.Stderr, "\r%d/%d calls", calls, need)
				}
			}
		}
	}
	fmt.Fprintln(os.Stderr)
	return nil
}

// newClient is the client of one use, as nagent's own factory builds it.
func newClient(ctx context.Context, use backend.Use) (llm.Backend, error) {
	p := use.Profile
	switch p.Kind {
	case backend.Vertex:
		v, err := llm.NewVertex(ctx, p.Project, p.Location, use.Model, p.Safety, use.Thinking, false)
		if err != nil {
			return nil, err
		}
		return v, nil
	case backend.OpenAI:
		o, err := llm.NewOpenAI(p.BaseURL, use.Model, p.APIKey, p.Provider, p.Trace, use.Thinking, false)
		if err != nil {
			return nil, err
		}
		return o, nil
	}
	return nil, fmt.Errorf("profile %q has kind %q", p.Name, p.Kind)
}

func call(ctx context.Context, client llm.Backend, p intake.Perspective, m intake.Material) intake.Result {
	system, user, err := intake.Prompt(p, m)
	if err != nil {
		return intake.Result{Verdict: intake.None, Problem: err.Error()}
	}
	start := time.Now()
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	resp, err := client.ChatStream(llm.WithSource(callCtx, session.UsageIntake), system, []llm.Message{{Role: llm.RoleUser, Content: user}}, nil, nil)
	secs := time.Since(start).Seconds()
	if err != nil {
		return intake.Result{Verdict: intake.None, Problem: err.Error(), Seconds: secs}
	}
	j := intake.WhyNone(intake.Read(p, resp.Content), resp.FinishReason, resp.BlockReason)
	u := resp.Usage()
	return intake.Result{Verdict: j.Verdict, Code: j.Code, Problem: j.Problem, FinishReason: resp.FinishReason, BlockReason: resp.BlockReason,
		Prompt: u.Prompt, Output: u.Output, Thoughts: u.Thoughts, Seconds: secs}
}

func report(args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	in := fs.String("in", "", "the JSONL file of verdicts (required)")
	corpusDir := fs.String("corpus", defaultCorpus, "the corpus directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := intake.LoadCorpus(*corpusDir)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(*in)
	if err != nil {
		return err
	}
	var rs []intake.Result
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r intake.Result
		if json.Unmarshal([]byte(l), &r) == nil {
			rs = append(rs, r)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(intake.Tally(c, rs))
}
